package web

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// fakeAuthelia spielt den Anmeldedienst: Discovery, Anmeldeseite, Token, UserInfo.
type fakeAuthelia struct {
	t      *testing.T
	srv    *httptest.Server
	key    *rsa.PrivateKey
	secret string

	mu        sync.Mutex
	user      map[string]any // wer sich bei der nächsten Anmeldung „einloggt“
	codes     map[string]fakeCode
	badNonce  bool
	userinfos map[string]map[string]any
}

type fakeCode struct {
	nonce, challenge, redirect string
	user                       map[string]any
}

func newFakeAuthelia(t *testing.T) *fakeAuthelia {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	f := &fakeAuthelia{t: t, key: key, secret: "sehr-geheimes-client-secret", codes: map[string]fakeCode{}, userinfos: map[string]map[string]any{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		u := f.srv.URL
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": u, "authorization_endpoint": u + "/api/oidc/authorization", "token_endpoint": u + "/api/oidc/token",
			"jwks_uri": u + "/jwks.json", "userinfo_endpoint": u + "/api/oidc/userinfo",
			"id_token_signing_alg_values_supported": []string{"RS256"}, "scopes_supported": []string{"openid", "profile", "email", "groups"},
		})
	})
	mux.HandleFunc("GET /jwks.json", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	// „Anmeldeseite“: Benutzer gilt als angemeldet, sofort zurück mit Code
	mux.HandleFunc("GET /api/oidc/authorization", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("client_id") != "hotelmail" || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
			q.Get("code_challenge") == "" || q.Get("nonce") == "" || !strings.Contains(q.Get("scope"), "groups") {
			http.Error(w, "bad request "+r.URL.RawQuery, 400)
			return
		}
		f.mu.Lock()
		code := randomToken()
		f.codes[code] = fakeCode{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), user: f.user}
		f.mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?code="+code+"&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("POST /api/oidc/token", func(w http.ResponseWriter, r *http.Request) {
		id, sec, ok := r.BasicAuth()
		if !ok || id != "hotelmail" || sec != f.secret {
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client"})
			return
		}
		r.ParseForm()
		f.mu.Lock()
		c, found := f.codes[r.Form.Get("code")]
		delete(f.codes, r.Form.Get("code"))
		f.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !found || base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge || r.Form.Get("redirect_uri") != c.redirect {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		nonce := c.nonce
		if f.badNonce {
			nonce = "falsch"
		}
		now := time.Now().Unix()
		claims, _ := json.Marshal(map[string]any{"iss": f.srv.URL, "aud": "hotelmail", "sub": c.user["sub"], "iat": now, "exp": now + 300, "nonce": nonce})
		signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "k1"}}, nil)
		jws, _ := signer.Sign(claims)
		idt, _ := jws.CompactSerialize()
		at := randomToken()
		f.mu.Lock()
		f.userinfos[at] = c.user
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": at, "token_type": "Bearer", "expires_in": 300, "id_token": idt})
	})
	mux.HandleFunc("GET /api/oidc/userinfo", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		u := f.userinfos[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		f.mu.Unlock()
		if u == nil {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(u)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAuthelia) as(sub, username, name string, groups ...string) {
	f.mu.Lock()
	f.user = map[string]any{"sub": sub, "preferred_username": username, "name": name, "email": username + "@hotel.test", "groups": groups}
	f.mu.Unlock()
}

// browser folgt Weiterleitungen selbst, damit der Test jeden Schritt sieht.
type browser struct {
	t  *testing.T
	hc *http.Client
}

func newBrowser(t *testing.T) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, hc: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (b *browser) get(u string) string {
	b.t.Helper()
	res, err := b.hc.Get(u)
	if err != nil {
		b.t.Fatal(err)
	}
	res.Body.Close()
	return res.Header.Get("Location")
}

// loginFlow: HotelMail → Authelia → HotelMail. Ergebnis: Ziel der letzten Weiterleitung.
func (b *browser) loginFlow(base string) string {
	b.t.Helper()
	toAuth := b.get(base + "/api/oidc/start")
	if !strings.Contains(toAuth, "/api/oidc/authorization") {
		return toAuth
	}
	callback := b.get(toAuth)
	return b.get(callback)
}

func (b *browser) me(base string) (int, string) {
	req, _ := http.NewRequest("GET", base+"/api/me", nil)
	res, err := b.hc.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct {
		User struct{ Username, DisplayName, Role, Email string }
	}
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out.User.Username + "/" + out.User.Role
}

func TestOIDCLogin(t *testing.T) {
	e := newEnv(t)
	fa := newFakeAuthelia(t)
	admin := e.client(t)
	admin.loginAs("anna")

	// Ohne Einrichtung: Weiterleitung mit Hinweis
	if got := newBrowser(t).get(e.ts.URL + "/api/oidc/start"); got != "/#anmeldung=aus" {
		t.Fatalf("ohne Einrichtung: %q", got)
	}
	// Prüfungen beim Speichern
	for _, bad := range []string{
		`{"enabled":true,"issuer":"http://auth.example.com","clientId":"hotelmail","secret":"x","publicUrl":"https://mail.example.com","passwordLogin":true}`, // kein https
		`{"enabled":true,"issuer":"` + fa.srv.URL + `","clientId":"","secret":"x","publicUrl":"` + e.ts.URL + `","passwordLogin":true}`,
		`{"enabled":true,"issuer":"` + fa.srv.URL + `","clientId":"hotelmail","publicUrl":"` + e.ts.URL + `","passwordLogin":true}`, // kein Secret
		`{"enabled":true,"issuer":"` + fa.srv.URL + `","clientId":"hotelmail","secret":"x","publicUrl":"` + e.ts.URL + `","passwordLogin":false}`,
	} {
		if code := admin.json("POST", "/api/admin/oidc", bad, nil); code != 400 {
			t.Fatalf("ungültige Einstellung angenommen (%d): %s", code, bad)
		}
	}
	cfg := func(extra string) string {
		return `{"enabled":true,"issuer":"` + fa.srv.URL + `/","clientId":"hotelmail","publicUrl":"` + e.ts.URL + `","passwordLogin":true` + extra + `}`
	}
	var view struct {
		HasSecret   bool
		RedirectURI string
	}
	if code := admin.json("POST", "/api/admin/oidc", strings.Replace(cfg(""), `"enabled"`, `"secret":"`+fa.secret+`","enabled"`, 1), &view); code != 200 ||
		!view.HasSecret || view.RedirectURI != e.ts.URL+"/api/oidc/callback" {
		t.Fatalf("speichern: %d %+v", code, view)
	}
	if v := e.st.Setting(context.Background(), SettingOIDCSecret); v == "" || strings.Contains(v, fa.secret) {
		t.Fatal("Client-Secret nicht verschlüsselt gespeichert")
	}
	var test struct{ OK bool }
	if code := admin.json("POST", "/api/admin/oidc/test", `{"issuer":"`+fa.srv.URL+`"}`, &test); code != 200 || !test.OK {
		t.Fatalf("Verbindungstest: %d", code)
	}
	var info struct{ Login struct{ OIDC, Password bool } }
	admin.json("GET", "/api/info", "", &info)
	if !info.Login.OIDC || !info.Login.Password {
		t.Fatalf("info: %+v", info)
	}

	// 1. Bestehender Benutzer wird über den Benutzernamen verknüpft
	fa.as("sub-anna", "Anna", "Anna aus Authelia")
	b := newBrowser(t)
	if got := b.loginFlow(e.ts.URL); got != "/" {
		t.Fatalf("Anmeldung anna: %q", got)
	}
	if code, who := b.me(e.ts.URL); code != 200 || who != "anna/admin" {
		t.Fatalf("me: %d %s", code, who)
	}
	// 2. Unbekannter Benutzer ohne automatisches Anlegen
	fa.as("sub-fritz", "fritz", "Fritz Koch", "hotel")
	if got := newBrowser(t).loginFlow(e.ts.URL); got != "/#anmeldung=unbekannt" {
		t.Fatalf("unbekannt: %q", got)
	}
	// 3. Fremdes Authelia-Konto mit gleichem Namen wie ein verknüpfter Benutzer
	fa.as("sub-boese", "anna", "Falsche Anna")
	if got := newBrowser(t).loginFlow(e.ts.URL); got != "/#anmeldung=konflikt" {
		t.Fatalf("Konflikt nicht erkannt: %q", got)
	}

	// 4. Automatisch anlegen, nur Gruppe „hotel“, Admins aus „hotel-admins“
	if code := admin.json("POST", "/api/admin/oidc", cfg(`,"autoCreate":true,"requiredGroup":"hotel","adminGroup":"hotel-admins"`), nil); code != 200 {
		t.Fatalf("speichern 2: %d", code)
	}
	fa.as("sub-gast", "gast", "Gast", "andere")
	if got := newBrowser(t).loginFlow(e.ts.URL); got != "/#anmeldung=gruppe" {
		t.Fatalf("Gruppe nicht geprüft: %q", got)
	}
	fa.as("sub-fritz", "fritz", "Fritz Koch", "hotel")
	fb := newBrowser(t)
	if got := fb.loginFlow(e.ts.URL); got != "/" {
		t.Fatalf("anlegen: %q", got)
	}
	if code, who := fb.me(e.ts.URL); code != 200 || who != "fritz/user" {
		t.Fatalf("fritz: %d %s", code, who)
	}
	// automatisch angelegt = noch kein Zugriff auf Postfächer
	fc := &client{t: t, hc: fb.hc, base: e.ts.URL}
	var fm meResp
	fc.json("GET", "/api/me", "", &fm)
	if len(fm.Accounts) != 0 {
		t.Fatalf("neuer Authelia-Benutzer sieht Postfächer: %+v", fm.Accounts)
	}
	fa.as("sub-fritz", "fritz-umbenannt", "Fritz Koch", "hotel", "hotel-admins") // Name egal, sub zählt
	if fb.loginFlow(e.ts.URL); true {
		if _, who := fb.me(e.ts.URL); who != "fritz/admin" {
			t.Fatalf("Admin-Gruppe nicht übernommen: %s", who)
		}
	}
	// Anna ist nicht in der Admin-Gruppe → verliert die Rechte (Fritz ist ja Admin)
	fa.as("sub-anna", "anna", "Anna", "hotel")
	b.loginFlow(e.ts.URL)
	if _, who := b.me(e.ts.URL); who != "anna/user" {
		t.Fatalf("Admin-Recht nicht entzogen: %s", who)
	}
	// Fritz verliert die Gruppe, ist aber letzter Admin → bleibt Admin
	fa.as("sub-fritz", "fritz", "Fritz Koch", "hotel")
	fb.loginFlow(e.ts.URL)
	if _, who := fb.me(e.ts.URL); who != "fritz/admin" {
		t.Fatalf("letzter Admin herabgestuft: %s", who)
	}

	// 5. Angriffe auf den Ablauf
	fa.as("sub-fritz", "fritz", "Fritz Koch", "hotel", "hotel-admins")
	x := newBrowser(t)
	toAuth := x.get(e.ts.URL + "/api/oidc/start")
	callback := x.get(toAuth)
	// a) Rücksprung in einem anderen Browser (ohne state-Cookie)
	if got := newBrowser(t).get(callback); got != "/#anmeldung=abgelaufen" {
		t.Fatalf("fremder Browser: %q", got)
	}
	// b) manipulierter state
	if got := x.get(strings.Replace(callback, "state=", "state=x", 1)); got != "/#anmeldung=abgelaufen" {
		t.Fatalf("falscher state: %q", got)
	}
	// c) state nur einmal gültig (auch der echte, nachdem er verworfen wurde)
	if got := x.get(callback); got != "/#anmeldung=abgelaufen" {
		t.Fatalf("Wiederholung: %q", got)
	}
	// d) falsche nonce im ID-Token
	fa.badNonce = true
	if got := newBrowser(t).loginFlow(e.ts.URL); got != "/#anmeldung=fehler" {
		t.Fatalf("nonce: %q", got)
	}
	fa.badNonce = false
	// e) Benutzer bricht bei Authelia ab
	y := newBrowser(t)
	toAuth = y.get(e.ts.URL + "/api/oidc/start")
	st, _ := url.Parse(toAuth)
	if got := y.get(e.ts.URL + "/api/oidc/callback?error=access_denied&state=" + url.QueryEscape(st.Query().Get("state"))); got != "/#anmeldung=abgelehnt" {
		t.Fatalf("abgebrochen: %q", got)
	}
	// f) falsches Client-Secret
	fa.secret = "anderes"
	if got := newBrowser(t).loginFlow(e.ts.URL); got != "/#anmeldung=fehler" {
		t.Fatalf("Secret: %q", got)
	}
	fa.secret = "sehr-geheimes-client-secret"
	// g) gesperrter Benutzer
	fritz, _ := e.st.UserByName(context.Background(), "fritz")
	e.st.UpdateUser(context.Background(), fritz.ID, "Fritz", "admin", false, "", "", "")
	anna, _ := e.st.UserByName(context.Background(), "anna")
	e.st.UpdateUser(context.Background(), anna.ID, "Anna", "user", true, "", "", "")
	fa.as("sub-anna", "anna", "Anna", "hotel")
	if got := newBrowser(t).loginFlow(e.ts.URL); got != "/#anmeldung=gesperrt" {
		t.Fatalf("gesperrt: %q", got)
	}
}

func TestOIDCPasswordLoginOff(t *testing.T) {
	e := newEnv(t)
	fa := newFakeAuthelia(t)
	admin := e.client(t)
	admin.loginAs("anna")
	on := `{"enabled":true,"issuer":"` + fa.srv.URL + `","clientId":"hotelmail","secret":"` + fa.secret + `","publicUrl":"` + e.ts.URL + `","passwordLogin":%v}`
	if code := admin.json("POST", "/api/admin/oidc", fmt.Sprintf(on, true), nil); code != 200 {
		t.Fatalf("speichern: %d", code)
	}
	// Erst nach eigener Anmeldung über Authelia darf die Passwort-Anmeldung aus
	if code := admin.json("POST", "/api/admin/oidc", fmt.Sprintf(on, false), nil); code != 400 {
		t.Fatalf("Aussperren nicht verhindert: %d", code)
	}
	fa.as("sub-anna", "anna", "Anna")
	b := newBrowser(t)
	if got := b.loginFlow(e.ts.URL); got != "/" {
		t.Fatalf("Anmeldung: %q", got)
	}
	// mit der Authelia-Sitzung speichern
	ac := &client{t: t, hc: b.hc, base: e.ts.URL}
	if code := ac.json("POST", "/api/admin/oidc", fmt.Sprintf(on, false), nil); code != 200 {
		t.Fatalf("abschalten: %d", code)
	}
	if code := e.client(t).login("richtig-langes-passwort"); code != 403 {
		t.Fatalf("Passwort-Anmeldung noch möglich: %d", code)
	}
	var info struct{ Login struct{ OIDC, Password bool } }
	ac.json("GET", "/api/info", "", &info)
	if !info.Login.OIDC || info.Login.Password {
		t.Fatalf("info: %+v", info)
	}
	// Notzugang über HM_PASSWORD_LOGIN=1
	e.srv.cfg.ForcePasswordLogin = true
	if code := e.client(t).login("richtig-langes-passwort"); code != 200 {
		t.Fatalf("Notzugang: %d", code)
	}
}
