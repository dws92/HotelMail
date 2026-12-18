package web

// Anmeldung über OpenID Connect – gedacht für Authelia (funktioniert auch mit
// anderen Anbietern wie Authentik oder Keycloak).
//
// Ablauf (Authorization Code Flow mit PKCE):
//  1. /api/oidc/start erzeugt state, nonce und PKCE-Schlüssel, merkt sie sich
//     serverseitig und leitet zu Authelia weiter. Der state steht zusätzlich in
//     einem kurzlebigen Cookie, damit niemand einem Mitarbeiter eine fremde
//     Anmeldung „unterschieben“ kann.
//  2. Authelia prüft Passwort und zweiten Faktor und leitet mit einem Code zurück.
//  3. /api/oidc/callback tauscht den Code (mit Client-Secret und PKCE) gegen
//     Tokens, prüft Signatur, Aussteller, Empfänger, Ablauf und nonce des
//     ID-Tokens, holt Name/E-Mail/Gruppen und startet eine normale Sitzung.
//
// Benutzer werden über ihre feste Konto-ID beim Anbieter ("sub") zugeordnet.
// Beim ersten Mal wird über den Benutzernamen verknüpft – oder, falls erlaubt,
// ein neuer Benutzer angelegt.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"hotelmail/internal/auth"
	"hotelmail/internal/store"
)

const (
	SettingOIDC       = "oidc"        // JSON: oidcConfig
	SettingOIDCSecret = "oidc_secret" // Client-Secret, verschlüsselt (Base64)

	oidcStateCookie = "hm_oidc_state"
	oidcCallback    = "/api/oidc/callback"
	oidcLoginTTL    = 10 * time.Minute
	maxPendingOIDC  = 2000
)

type oidcConfig struct {
	Enabled       bool   `json:"enabled"`
	Issuer        string `json:"issuer"`        // z. B. https://auth.hotel.de
	ClientID      string `json:"clientId"`      // wie in der Authelia-Konfiguration
	PublicURL     string `json:"publicUrl"`     // Adresse von HotelMail im Internet, z. B. https://mail.hotel.de
	Button        string `json:"button"`        // Beschriftung auf der Anmeldeseite
	AutoCreate    bool   `json:"autoCreate"`    // unbekannte Benutzer automatisch anlegen
	RequiredGroup string `json:"requiredGroup"` // nur Mitglieder dieser Gruppe dürfen hinein
	AdminGroup    string `json:"adminGroup"`    // Mitglieder werden Administratoren (bei jeder Anmeldung abgeglichen)
	PasswordLogin bool   `json:"passwordLogin"` // Anmeldung mit HotelMail-Passwort weiterhin erlauben
}

func (c oidcConfig) button() string {
	if c.Button != "" {
		return c.Button
	}
	return "Mit Authelia anmelden"
}

func (c oidcConfig) redirectURL() string {
	if c.PublicURL == "" {
		return ""
	}
	return strings.TrimSuffix(c.PublicURL, "/") + oidcCallback
}

type pendingLogin struct {
	nonce    string
	verifier string
	expires  time.Time
}

type oidcState struct {
	mu       sync.Mutex
	client   *http.Client // für Anfragen an den Anbieter (in Tests austauschbar)
	issuer   string       // für diesen Aussteller gilt provider
	provider *oidc.Provider
	pending  map[string]pendingLogin
}

func (s *Server) oidcConfig(ctx context.Context) oidcConfig {
	c := oidcConfig{PasswordLogin: true}
	if v := s.st.Setting(ctx, SettingOIDC); v != "" {
		if err := json.Unmarshal([]byte(v), &c); err != nil {
			s.log.Warn("Anmelde-Einstellungen nicht lesbar", "err", err)
			return oidcConfig{PasswordLogin: true}
		}
	}
	return c
}

func (s *Server) oidcSecret(ctx context.Context) string {
	v := s.st.Setting(ctx, SettingOIDCSecret)
	if v == "" {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return ""
	}
	sec, err := s.box.Open(raw)
	if err != nil {
		s.log.Warn("Client-Secret nicht entschlüsselbar", "err", err)
		return ""
	}
	return sec
}

// passwordLoginAllowed: Passwort-Anmeldung ist erlaubt, solange Authelia nicht
// aktiv ist oder ausdrücklich beides erlaubt wurde. HM_PASSWORD_LOGIN=1 erzwingt
// sie (Notzugang, falls Authelia nicht erreichbar ist).
func (s *Server) passwordLoginAllowed(ctx context.Context) bool {
	if s.cfg.ForcePasswordLogin {
		return true
	}
	c := s.oidcConfig(ctx)
	return !c.Enabled || c.PasswordLogin
}

func (s *Server) oidcHTTP() *http.Client {
	if s.oidc.client != nil {
		return s.oidc.client
	}
	return &http.Client{Timeout: 15 * time.Second}
}

// provider lädt die Anbieter-Beschreibung (.well-known/openid-configuration)
// einmal und merkt sie sich, bis sich der Aussteller ändert.
func (s *Server) provider(ctx context.Context, issuer string) (*oidc.Provider, error) {
	s.oidc.mu.Lock()
	if s.oidc.provider != nil && s.oidc.issuer == issuer {
		p := s.oidc.provider
		s.oidc.mu.Unlock()
		return p, nil
	}
	s.oidc.mu.Unlock()
	cctx, cancel := context.WithTimeout(oidc.ClientContext(ctx, s.oidcHTTP()), 15*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(cctx, issuer)
	if err != nil {
		return nil, err
	}
	s.oidc.mu.Lock()
	s.oidc.issuer, s.oidc.provider = issuer, p
	s.oidc.mu.Unlock()
	return p, nil
}

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// loginFailed leitet zur Anmeldeseite zurück. Nur feste Kürzel, keine Texte
// aus der Anfrage – die Seite übersetzt sie selbst.
func (s *Server) loginFailed(w http.ResponseWriter, r *http.Request, code, detail string) {
	s.st.Audit(r.Context(), 0, "login.oidc.failed", code+" "+detail, s.clientIP(r))
	if detail != "" {
		s.log.Warn("Anmeldung über Authelia fehlgeschlagen", "grund", code, "detail", detail)
	}
	http.Redirect(w, r, "/#anmeldung="+code, http.StatusSeeOther)
}

func (s *Server) stateCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: oidcStateCookie, Value: value, Path: "/api/oidc/", MaxAge: maxAge,
		// Lax: das Cookie muss beim Rücksprung von Authelia (fremde Seite) mitkommen
		HttpOnly: true, Secure: s.cfg.SecureCookies, SameSite: http.SameSiteLaxMode,
	}
}

func (s *Server) oauthConfig(c oidcConfig, p *oidc.Provider, secret string) *oauth2.Config {
	ep := p.Endpoint()
	ep.AuthStyle = oauth2.AuthStyleInHeader // client_secret_basic (Authelia-Standard)
	return &oauth2.Config{
		ClientID: c.ClientID, ClientSecret: secret, Endpoint: ep, RedirectURL: c.redirectURL(),
		Scopes: []string{oidc.ScopeOpenID, "profile", "email", "groups"},
	}
}

func (s *Server) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c := s.oidcConfig(ctx)
	secret := s.oidcSecret(ctx)
	if !c.Enabled || secret == "" {
		s.loginFailed(w, r, "aus", "")
		return
	}
	p, err := s.provider(ctx, c.Issuer)
	if err != nil {
		s.loginFailed(w, r, "nicht-erreichbar", err.Error())
		return
	}
	state, nonce, verifier := randomToken(), randomToken(), oauth2.GenerateVerifier()
	now := time.Now()
	s.oidc.mu.Lock()
	for k, v := range s.oidc.pending {
		if now.After(v.expires) {
			delete(s.oidc.pending, k)
		}
	}
	if len(s.oidc.pending) >= maxPendingOIDC {
		s.oidc.mu.Unlock()
		httpError(w, http.StatusTooManyRequests, "Zu viele gleichzeitige Anmeldungen – bitte gleich noch einmal versuchen.")
		return
	}
	s.oidc.pending[state] = pendingLogin{nonce: nonce, verifier: verifier, expires: now.Add(oidcLoginTTL)}
	s.oidc.mu.Unlock()

	http.SetCookie(w, s.stateCookie(state, int(oidcLoginTTL.Seconds())))
	target := s.oauthConfig(c, p, secret).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	http.Redirect(w, r, target, http.StatusFound)
}

type oidcClaims struct {
	Sub, PreferredUsername, Name, Email string
	Groups                              []string
}

// merge übernimmt die Angaben aus ID-Token bzw. UserInfo. "groups" kann je
// nach Anbieter eine Liste oder ein einzelner Text sein.
func (c *oidcClaims) merge(raw map[string]any) {
	str := func(k string) string {
		if v, ok := raw[k].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	if v := str("sub"); v != "" {
		c.Sub = v
	}
	if v := str("preferred_username"); v != "" {
		c.PreferredUsername = v
	}
	if v := str("name"); v != "" {
		c.Name = v
	}
	if v := str("email"); v != "" {
		c.Email = v
	}
	switch g := raw["groups"].(type) {
	case []any:
		c.Groups = c.Groups[:0]
		for _, x := range g {
			if s, ok := x.(string); ok {
				c.Groups = append(c.Groups, s)
			}
		}
	case string:
		c.Groups = []string{g}
	}
}

func (c *oidcClaims) inGroup(g string) bool {
	for _, x := range c.Groups {
		if strings.EqualFold(x, g) {
			return true
		}
	}
	return false
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	http.SetCookie(w, s.stateCookie("", -1))

	// 1. state: muss zum Cookie dieses Browsers passen und noch offen sein
	ck, err := r.Cookie(oidcStateCookie)
	state := q.Get("state")
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(ck.Value), []byte(state)) != 1 {
		s.loginFailed(w, r, "abgelaufen", "state fehlt oder passt nicht")
		return
	}
	s.oidc.mu.Lock()
	pl, ok := s.oidc.pending[state]
	delete(s.oidc.pending, state) // nur einmal verwendbar
	s.oidc.mu.Unlock()
	if !ok || time.Now().After(pl.expires) {
		s.loginFailed(w, r, "abgelaufen", "state unbekannt")
		return
	}
	if e := q.Get("error"); e != "" {
		code := "abgelehnt"
		if e != "access_denied" {
			code = "fehler"
		}
		s.loginFailed(w, r, code, e)
		return
	}

	c := s.oidcConfig(ctx)
	secret := s.oidcSecret(ctx)
	if !c.Enabled || secret == "" {
		s.loginFailed(w, r, "aus", "")
		return
	}
	p, err := s.provider(ctx, c.Issuer)
	if err != nil {
		s.loginFailed(w, r, "nicht-erreichbar", err.Error())
		return
	}

	// 2. Code gegen Tokens tauschen (Client-Secret + PKCE)
	cctx, cancel := context.WithTimeout(oidc.ClientContext(ctx, s.oidcHTTP()), 20*time.Second)
	defer cancel()
	oc := s.oauthConfig(c, p, secret)
	tok, err := oc.Exchange(cctx, q.Get("code"), oauth2.VerifierOption(pl.verifier))
	if err != nil {
		s.loginFailed(w, r, "fehler", "Code-Tausch: "+err.Error())
		return
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		s.loginFailed(w, r, "fehler", "kein ID-Token")
		return
	}
	// 3. ID-Token prüfen: Signatur, Aussteller, Empfänger (Client-ID), Ablauf, nonce
	idt, err := p.Verifier(&oidc.Config{ClientID: c.ClientID}).Verify(cctx, rawID)
	if err != nil {
		s.loginFailed(w, r, "fehler", "ID-Token: "+err.Error())
		return
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(pl.nonce)) != 1 {
		s.loginFailed(w, r, "fehler", "nonce passt nicht")
		return
	}
	var cl oidcClaims
	var raw map[string]any
	if err := idt.Claims(&raw); err == nil {
		cl.merge(raw)
	}
	cl.Sub = idt.Subject
	// Authelia liefert Name, E-Mail und Gruppen standardmäßig nur über UserInfo.
	if ui, err := p.UserInfo(cctx, oauth2.StaticTokenSource(tok)); err == nil {
		if ui.Subject != idt.Subject {
			s.loginFailed(w, r, "fehler", "UserInfo gehört zu anderem Konto")
			return
		}
		var uraw map[string]any
		if err := ui.Claims(&uraw); err == nil {
			cl.merge(uraw)
		}
		cl.Sub = idt.Subject
	} else {
		s.log.Debug("UserInfo nicht abrufbar", "err", err)
	}

	u, code, detail := s.oidcUser(ctx, c, &cl)
	if u == nil {
		s.loginFailed(w, r, code, detail)
		return
	}
	if err := s.startSession(w, r, u.ID, false); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, u.ID, "login.oidc", cl.PreferredUsername, s.clientIP(r))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// oidcUser ordnet das Authelia-Konto einem HotelMail-Benutzer zu.
func (s *Server) oidcUser(ctx context.Context, c oidcConfig, cl *oidcClaims) (*store.User, string, string) {
	if cl.Sub == "" {
		return nil, "fehler", "kein sub"
	}
	if c.RequiredGroup != "" && !cl.inGroup(c.RequiredGroup) {
		return nil, "gruppe", cl.PreferredUsername
	}
	u, err := s.st.UserByOIDC(ctx, cl.Sub)
	if errors.Is(err, store.ErrNotFound) {
		username := strings.ToLower(cl.PreferredUsername)
		if username == "" {
			return nil, "unbekannt", "kein preferred_username"
		}
		u, err = s.st.UserByName(ctx, username)
		switch {
		case err == nil:
			if u.OIDCSub != "" {
				// gleicher Name, aber ein anderes Konto beim Anbieter: nicht übernehmen
				return nil, "konflikt", username
			}
			if err := s.st.LinkOIDC(ctx, u.ID, cl.Sub); err != nil {
				return nil, "konflikt", username
			}
			s.st.Audit(ctx, u.ID, "user.oidc.link", username, "")
		case errors.Is(err, store.ErrNotFound) && c.AutoCreate:
			if !usernameRe.MatchString(username) {
				return nil, "unbekannt", "Benutzername ungeeignet: " + username
			}
			display := cl.Name
			if display == "" || utf8.RuneCountInString(display) > 80 {
				display = username
			}
			role := "user"
			if c.AdminGroup != "" && cl.inGroup(c.AdminGroup) {
				role = "admin"
			}
			// zufälliges, nirgends gespeichertes Passwort: Anmeldung nur über Authelia
			hash, err := auth.HashPassword(randomToken())
			if err != nil {
				return nil, "fehler", err.Error()
			}
			id, err := s.st.CreateUser(ctx, username, display, hash, role)
			if err != nil {
				return nil, "konflikt", err.Error()
			}
			if err := s.st.LinkOIDC(ctx, id, cl.Sub); err != nil {
				return nil, "fehler", err.Error()
			}
			if cl.Email != "" && len(cl.Email) <= 200 {
				_ = s.st.UpdateProfile(ctx, id, display, "", "", cl.Email)
			}
			s.st.Audit(ctx, id, "user.oidc.create", username+" role="+role, "")
			if u, err = s.st.UserByID(ctx, id); err != nil {
				return nil, "fehler", err.Error()
			}
		case errors.Is(err, store.ErrNotFound):
			return nil, "unbekannt", username
		default:
			return nil, "fehler", err.Error()
		}
	} else if err != nil {
		return nil, "fehler", err.Error()
	}
	if u.Disabled {
		return nil, "gesperrt", u.Username
	}
	// Admin-Rechte aus der Gruppe übernehmen (falls eine Admin-Gruppe eingestellt ist)
	if c.AdminGroup != "" {
		want := "user"
		if cl.inGroup(c.AdminGroup) {
			want = "admin"
		}
		if want != u.Role {
			if err := s.st.SetRole(ctx, u.ID, want); err == nil {
				s.st.Audit(ctx, u.ID, "user.oidc.role", want, "")
				u.Role = want
			} else if !errors.Is(err, store.ErrLastAdmin) {
				return nil, "fehler", err.Error()
			}
		}
	}
	return u, "", ""
}

// --- Einstellungen (nur Administratoren) -----------------------------------

func (s *Server) oidcView(ctx context.Context) map[string]any {
	c := s.oidcConfig(ctx)
	return map[string]any{
		"config": c, "hasSecret": s.oidcSecret(ctx) != "", "redirectUri": c.redirectURL(),
		"forcedPasswordLogin": s.cfg.ForcePasswordLogin,
	}
}

func (s *Server) handleOIDCSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.oidcView(r.Context()))
}

// checkURL: nur https – außer für Tests auf dem eigenen Rechner (localhost).
func (s *Server) checkURL(raw, what string) (string, error) {
	raw = strings.TrimSuffix(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%s: bitte eine vollständige Adresse wie https://auth.hotel.de angeben.", what)
	}
	host := u.Hostname()
	local := host == "localhost" || (net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback())
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return "", fmt.Errorf("%s: muss mit https:// beginnen.", what)
	}
	return raw, nil
}

func (s *Server) handleSaveOIDC(w http.ResponseWriter, r *http.Request) {
	var in struct {
		oidcConfig
		Secret string `json:"secret"` // leer = bisheriges behalten
	}
	if err := readJSON(w, r, &in, 8192); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	ctx := r.Context()
	c := in.oidcConfig
	bad := func(msg string) { httpError(w, http.StatusBadRequest, msg) }
	for _, f := range []*string{&c.ClientID, &c.Button, &c.RequiredGroup, &c.AdminGroup} {
		*f = strings.TrimSpace(*f)
		if utf8.RuneCountInString(*f) > 100 || hasCtl(*f) {
			bad("Eingaben dürfen höchstens 100 Zeichen lang sein.")
			return
		}
	}
	var err error
	if c.Issuer != "" {
		if c.Issuer, err = s.checkURL(c.Issuer, "Adresse von Authelia"); err != nil {
			bad(err.Error())
			return
		}
	}
	if c.PublicURL != "" {
		if c.PublicURL, err = s.checkURL(c.PublicURL, "Adresse von HotelMail"); err != nil {
			bad(err.Error())
			return
		}
	}
	secret := strings.TrimSpace(in.Secret)
	if len(secret) > 500 {
		bad("Das Client-Secret ist zu lang.")
		return
	}
	hasSecret := secret != "" || s.oidcSecret(ctx) != ""
	if c.Enabled {
		switch {
		case c.Issuer == "":
			bad("Bitte die Adresse von Authelia angeben.")
			return
		case c.ClientID == "":
			bad("Bitte die Client-ID angeben.")
			return
		case !hasSecret:
			bad("Bitte das Client-Secret angeben.")
			return
		case c.PublicURL == "":
			bad("Bitte die Adresse angeben, unter der HotelMail erreichbar ist.")
			return
		}
	}
	me := userFrom(r)
	// Aussperren verhindern: Passwort-Anmeldung erst abschaltbar, wenn der
	// Administrator selbst schon einmal über Authelia hereingekommen ist.
	if c.Enabled && !c.PasswordLogin && me.OIDCSub == "" {
		bad("Bitte melden Sie sich zuerst einmal selbst über Authelia an. Erst danach lässt sich die Anmeldung mit Passwort abschalten – sonst könnten Sie sich aussperren.")
		return
	}
	raw, _ := json.Marshal(c)
	if err := s.st.SetSetting(ctx, SettingOIDC, string(raw)); err != nil {
		s.internalError(w, r, err)
		return
	}
	if secret != "" {
		if err := s.st.SetSetting(ctx, SettingOIDCSecret, base64.StdEncoding.EncodeToString(s.box.Seal(secret))); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	s.oidc.mu.Lock()
	s.oidc.provider = nil // neu laden, falls sich die Adresse geändert hat
	s.oidc.mu.Unlock()
	s.st.Audit(ctx, me.ID, "settings.oidc", fmt.Sprintf("enabled=%v issuer=%s client=%s password=%v", c.Enabled, c.Issuer, c.ClientID, c.PasswordLogin), s.clientIP(r))
	writeJSON(w, s.oidcView(ctx))
}

func hasCtl(v string) bool {
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// handleTestOIDC lädt die Anbieter-Beschreibung, ohne etwas zu speichern.
func (s *Server) handleTestOIDC(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Issuer string `json:"issuer"`
	}
	if err := readJSON(w, r, &in, 2048); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	issuer, err := s.checkURL(in.Issuer, "Adresse von Authelia")
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(oidc.ClientContext(r.Context(), s.oidcHTTP()), 15*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		msg := err.Error()
		if len(msg) > 300 {
			msg = msg[:300]
		}
		httpError(w, http.StatusBadGateway, "Authelia ist unter dieser Adresse nicht erreichbar oder antwortet unerwartet: "+msg)
		return
	}
	var meta struct {
		Scopes []string `json:"scopes_supported"`
	}
	_ = p.Claims(&meta)
	writeJSON(w, map[string]any{"ok": true, "authorization": p.Endpoint().AuthURL, "token": p.Endpoint().TokenURL, "scopes": meta.Scopes})
}

func (s *Server) handleUnlinkOIDC(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	if err := s.st.UnlinkOIDC(r.Context(), id); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "user.oidc.unlink", fmt.Sprintf("#%d", id), s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}
