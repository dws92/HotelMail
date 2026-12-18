package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"hotelmail/internal/auth"
)

// doFrom schickt eine Anfrage, die über den Reverse-Proxy von ip kommt.
func (c *client) doFrom(ip, method, path, body string) (int, string) {
	c.t.Helper()
	req := httptest.NewRequest(method, c.base+path, strings.NewReader(body))
	req.RequestURI = ""
	req.Header.Set("X-Requested-With", "hotelmail")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Real-IP", ip)
	res, err := c.hc.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

const (
	hotelIP    = "192.168.1.40"
	internetIP = "203.0.113.7"
)

// pinEnv: HotelMail hinter dem Reverse-Proxy, PIN-Anmeldung für 192.168.1.0/24,
// Mitarbeiterin „ben“ mit PIN 583920.
func pinEnv(t *testing.T) (*testEnv, int64) {
	e := newEnv(t)
	e.srv.cfg.TrustProxy = true
	ctx := context.Background()
	hash, _ := auth.HashPassword("ben-langes-passwort")
	id, err := e.st.CreateUser(ctx, "ben", "Ben Bankett", hash, "user")
	if err != nil {
		t.Fatal(err)
	}
	pin, _ := auth.HashPIN("583920")
	if err := e.st.SetPIN(ctx, id, pin); err != nil {
		t.Fatal(err)
	}
	a := e.client(t)
	if code := a.login("richtig-langes-passwort"); code != 200 {
		t.Fatalf("Admin-Login: %d", code)
	}
	code, body := a.doFrom(hotelIP, "POST", "/api/admin/locallogin", `{"enabled":true,"networks":["192.168.1.0/24"],"idleMinutes":15}`)
	if code != 200 || !strings.Contains(body, `"isLocal":true`) || !strings.Contains(body, `"clientIp":"192.168.1.40"`) {
		t.Fatalf("Einstellungen: %d %s", code, body)
	}
	return e, id
}

func TestPINLoginOnlyInHotelNetwork(t *testing.T) {
	e, ben := pinEnv(t)
	c := e.client(t)
	login := `{"userId":` + strconv.FormatInt(ben, 10) + `,"pin":"583920"}`

	// Von außen: keine Liste, keine PIN-Anmeldung, Anmeldeseite ohne PIN
	if _, body := c.doFrom(internetIP, "GET", "/api/info", ""); !strings.Contains(body, `"pin":false`) {
		t.Fatalf("info von außen: %s", body)
	}
	if code, _ := c.doFrom(internetIP, "GET", "/api/login/users", ""); code != 403 {
		t.Fatalf("Liste von außen: %d", code)
	}
	if code, _ := c.doFrom(internetIP, "POST", "/api/login/pin", login); code != 403 {
		t.Fatalf("PIN von außen: %d", code)
	}

	// Im Hotelnetz: Liste nur mit Mitarbeitern mit PIN (keine Administratoren)
	if _, body := c.doFrom(hotelIP, "GET", "/api/info", ""); !strings.Contains(body, `"pin":true`) {
		t.Fatalf("info im Hotelnetz: %s", body)
	}
	code, body := c.doFrom(hotelIP, "GET", "/api/login/users", "")
	var list []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	_ = json.Unmarshal([]byte(body), &list)
	if code != 200 || len(list) != 1 || list[0].ID != ben || list[0].Name != "Ben Bankett" {
		t.Fatalf("Liste: %d %s", code, body)
	}
	if strings.Contains(body, "ben-") || strings.Contains(body, "argon") {
		t.Fatalf("Liste verrät zu viel: %s", body)
	}
	if code, _ := c.doFrom(hotelIP, "POST", "/api/login/pin", `{"userId":`+strconv.FormatInt(ben, 10)+`,"pin":"000001"}`); code != 401 {
		t.Fatalf("falsche PIN: %d", code)
	}
	if code, body := c.doFrom(hotelIP, "POST", "/api/login/pin", login); code != 200 {
		t.Fatalf("PIN-Anmeldung: %d %s", code, body)
	}
	code, body = c.doFrom(hotelIP, "GET", "/api/me", "")
	if code != 200 || !strings.Contains(body, `"localSession":true`) || !strings.Contains(body, `"minutes":15`) {
		t.Fatalf("me im Hotelnetz: %d %s", code, body)
	}

	// Dieselbe Sitzung von außen: sofort beendet – auch danach im Hotelnetz
	if code, _ := c.doFrom(internetIP, "GET", "/api/me", ""); code != 401 {
		t.Fatalf("PIN-Sitzung von außen: %d", code)
	}
	if code, _ := c.doFrom(hotelIP, "GET", "/api/me", ""); code != 401 {
		t.Fatalf("Sitzung nach Zugriff von außen noch gültig: %d", code)
	}

	// Normale Anmeldung (Passwort) gilt weiterhin auch von außen
	p := e.client(t)
	if code, _ := p.doFrom(hotelIP, "POST", "/api/login", `{"username":"ben","password":"ben-langes-passwort"}`); code != 200 {
		t.Fatalf("Passwort-Login: %d", code)
	}
	if code, body := p.doFrom(internetIP, "GET", "/api/me", ""); code != 200 || strings.Contains(body, `"localSession":true`) {
		t.Fatalf("Passwort-Sitzung von außen: %d %s", code, body)
	}

	// Abschalten beendet die PIN-Anmeldung sofort
	d := e.client(t)
	if code, _ := d.doFrom(hotelIP, "POST", "/api/login/pin", login); code != 200 {
		t.Fatalf("PIN-Anmeldung 2: %d", code)
	}
	_ = e.st.SetSetting(context.Background(), SettingLocalLogin, `{"enabled":false,"networks":["192.168.1.0/24"]}`)
	if code, _ := d.doFrom(hotelIP, "GET", "/api/me", ""); code != 401 {
		t.Fatalf("PIN-Sitzung nach Abschalten: %d", code)
	}
}

func TestPINLockoutAndAdmins(t *testing.T) {
	e, ben := pinEnv(t)
	c := e.client(t)
	wrong := `{"userId":` + strconv.FormatInt(ben, 10) + `,"pin":"999990"}`
	for i := 0; i < 5; i++ {
		if code, _ := c.doFrom(hotelIP, "POST", "/api/login/pin", wrong); code != 401 {
			t.Fatalf("Versuch %d: %d", i, code)
		}
	}
	// gesperrt – auch mit der richtigen PIN
	if code, body := c.doFrom(hotelIP, "POST", "/api/login/pin", `{"userId":`+strconv.FormatInt(ben, 10)+`,"pin":"583920"}`); code != 429 {
		t.Fatalf("nach 5 Fehlversuchen: %d %s", code, body)
	}
	var n int
	_ = e.st.DB.QueryRow(`SELECT count(*) FROM audit_log WHERE action='login.pin.failed'`).Scan(&n)
	if n != 5 {
		t.Fatalf("Protokoll: %d Fehlversuche", n)
	}

	// Administratorin mit PIN: nur wenn ausdrücklich erlaubt
	anna, _ := e.st.UserByName(context.Background(), "anna")
	a := e.client(t)
	_ = a.login("richtig-langes-passwort")
	if code, body := a.doFrom(hotelIP, "POST", "/api/admin/users/"+strconv.FormatInt(anna.ID, 10)+"/pin", `{"pin":"123456"}`); code != 400 {
		t.Fatalf("zu einfache PIN: %d %s", code, body)
	}
	if code, _ := a.doFrom(hotelIP, "POST", "/api/admin/users/"+strconv.FormatInt(anna.ID, 10)+"/pin", `{"pin":"740219"}`); code != 200 {
		t.Fatalf("Admin-PIN setzen: %d", code)
	}
	adminLogin := `{"userId":` + strconv.FormatInt(anna.ID, 10) + `,"pin":"740219"}`
	x := e.client(t)
	if code, _ := x.doFrom(hotelIP, "POST", "/api/login/pin", adminLogin); code != 401 {
		t.Fatalf("Admin mit PIN ohne Erlaubnis: %d", code)
	}
	if _, body := x.doFrom(hotelIP, "GET", "/api/login/users", ""); strings.Contains(body, "Anna") {
		t.Fatalf("Admin in der Liste: %s", body)
	}
	if code, _ := a.doFrom(hotelIP, "POST", "/api/admin/locallogin", `{"enabled":true,"networks":["192.168.1.0/24"],"admins":true}`); code != 200 {
		t.Fatalf("Admins erlauben: %d", code)
	}
	if code, _ := x.doFrom(hotelIP, "POST", "/api/login/pin", adminLogin); code != 200 {
		t.Fatalf("Admin mit PIN: %d", code)
	}
	// Erlaubnis wieder entzogen: laufende Admin-PIN-Sitzung endet
	_, _ = a.doFrom(hotelIP, "POST", "/api/admin/locallogin", `{"enabled":true,"networks":["192.168.1.0/24"],"admins":false}`)
	if code, _ := x.doFrom(hotelIP, "GET", "/api/me", ""); code != 401 {
		t.Fatalf("Admin-PIN-Sitzung nach Entzug: %d", code)
	}
}

func TestOwnPINAndSettingsValidation(t *testing.T) {
	e, ben := pinEnv(t)
	c := e.client(t)
	if code, _ := c.doFrom(hotelIP, "POST", "/api/login/pin", `{"userId":`+strconv.FormatInt(ben, 10)+`,"pin":"583920"}`); code != 200 {
		t.Fatal("PIN-Anmeldung")
	}
	if code, _ := c.doFrom(hotelIP, "POST", "/api/pin", `{"old":"111222","new":"804615"}`); code != 403 {
		t.Fatalf("Ändern mit falscher alter PIN: %d", code)
	}
	if code, body := c.doFrom(hotelIP, "POST", "/api/pin", `{"old":"583920","new":"804615"}`); code != 200 {
		t.Fatalf("PIN ändern: %d %s", code, body)
	}
	// eigene Sitzung bleibt bestehen, alte PIN gilt nicht mehr
	if code, _ := c.doFrom(hotelIP, "GET", "/api/me", ""); code != 200 {
		t.Fatalf("Sitzung nach PIN-Änderung: %d", code)
	}
	d := e.client(t)
	if code, _ := d.doFrom(hotelIP, "POST", "/api/login/pin", `{"userId":`+strconv.FormatInt(ben, 10)+`,"pin":"583920"}`); code != 401 {
		t.Fatalf("alte PIN: %d", code)
	}
	if code, _ := d.doFrom(hotelIP, "POST", "/api/login/pin", `{"userId":`+strconv.FormatInt(ben, 10)+`,"pin":"804615"}`); code != 200 {
		t.Fatalf("neue PIN: %d", code)
	}

	a := e.client(t)
	_ = a.login("richtig-langes-passwort")
	for _, bad := range []string{`["0.0.0.0/0"]`, `["8.8.8.0/24"]`, `["192.168.1.0/33"]`, `["10.0.0.0/4"]`, `["quatsch"]`} {
		if code, _ := a.doFrom(hotelIP, "POST", "/api/admin/locallogin", `{"enabled":true,"networks":`+bad+`}`); code != 400 {
			t.Errorf("Netz %s angenommen: %d", bad, code)
		}
	}
	if code, body := a.doFrom(hotelIP, "POST", "/api/admin/locallogin", `{"enabled":true,"networks":["192.168.1.17","10.0.5.9/16"]}`); code != 200 ||
		!strings.Contains(body, `"192.168.1.17/32"`) || !strings.Contains(body, `"10.0.0.0/16"`) {
		t.Fatalf("Netze: %d %s", code, body)
	}
}

// Ohne Reverse-Proxy-Vertrauen zählt nur die echte Verbindung; X-Real-IP von
// einer öffentlichen Gegenstelle wird ignoriert.
func TestTrustedClientAddr(t *testing.T) {
	e := newEnv(t)
	c := localConfig{Enabled: true}
	p, _ := parseNetwork("192.168.1.0/24")
	c.prefixes = append(c.prefixes, p)

	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "203.0.113.9:5555"
	req.Header.Set("X-Real-IP", "192.168.1.40")
	e.srv.cfg.TrustProxy = true
	if e.srv.isLocal(req, c) {
		t.Fatal("X-Real-IP von öffentlicher Gegenstelle übernommen")
	}
	req.RemoteAddr = "172.22.0.5:5555" // Reverse-Proxy im Docker-Netz
	if !e.srv.isLocal(req, c) {
		t.Fatal("Angabe des Proxys nicht übernommen")
	}
	e.srv.cfg.TrustProxy = false
	if e.srv.isLocal(req, c) {
		t.Fatal("ohne HM_TRUST_PROXY darf X-Real-IP nichts bewirken")
	}
	req.RemoteAddr = "192.168.1.50:5555"
	if !e.srv.isLocal(req, c) {
		t.Fatal("direkte Verbindung aus dem Hotelnetz nicht erkannt")
	}
}

// Neue Mitarbeiter direkt mit PIN anlegen: ohne Passwort nur im Hotelnetz, sofort in der Namensliste.
func TestCreateUserWithPIN(t *testing.T) {
	e, _ := pinEnv(t)
	a := e.client(t)
	a.loginAs("anna")
	if code, _ := a.doFrom(hotelIP, "POST", "/api/admin/users", `{"username":"lena","displayName":"Lena Küche","role":"user"}`); code != 400 {
		t.Fatalf("ohne Passwort und PIN angelegt: %d", code)
	}
	if code, _ := a.doFrom(hotelIP, "POST", "/api/admin/users", `{"username":"lena","displayName":"Lena Küche","role":"user","pin":"123456"}`); code != 400 {
		t.Fatalf("schwache PIN angenommen: %d", code)
	}
	code, body := a.doFrom(hotelIP, "POST", "/api/admin/users", `{"username":"lena","displayName":"Lena Küche","role":"user","pin":"739104"}`)
	if code != 200 {
		t.Fatalf("Anlegen mit PIN: %d %s", code, body)
	}
	var created struct{ ID int64 }
	json.Unmarshal([]byte(body), &created)

	// sofort in der Liste im Hotelnetz
	c := e.client(t)
	if _, body := c.doFrom(hotelIP, "GET", "/api/login/users", ""); !strings.Contains(body, "Lena Küche") {
		t.Fatalf("nicht in der Namensliste: %s", body)
	}
	// Passwort-Anmeldung geht nicht (auch nicht mit leerem Passwort)
	for _, pw := range []string{"", "irgendwas-langes"} {
		if code, _ := c.doFrom(internetIP, "POST", "/api/login", `{"username":"lena","password":"`+pw+`"}`); code != 401 {
			t.Fatalf("Passwort-Anmeldung ohne Passwort: %d", code)
		}
	}
	// PIN im Hotelnetz geht
	login := `{"userId":` + strconv.FormatInt(created.ID, 10) + `,"pin":"739104"}`
	if code, _ := c.doFrom(hotelIP, "POST", "/api/login/pin", login); code != 200 {
		t.Fatalf("PIN-Anmeldung: %d", code)
	}
	if _, body := c.doFrom(hotelIP, "GET", "/api/me", ""); !strings.Contains(body, `"hasPassword":false`) {
		t.Fatalf("me: %s", body)
	}
	// eigenes Passwort festlegen ohne bisheriges
	if code, body := c.doFrom(hotelIP, "POST", "/api/password", `{"old":"","new":"lena-neues-passwort"}`); code != 200 {
		t.Fatalf("Passwort festlegen: %d %s", code, body)
	}
	c2 := e.client(t)
	if code, _ := c2.doFrom(internetIP, "POST", "/api/login", `{"username":"lena","password":"lena-neues-passwort"}`); code != 200 {
		t.Fatalf("Anmeldung mit neuem Passwort: %d", code)
	}
	// jetzt ist das bisherige Passwort Pflicht
	if code, _ := c2.doFrom(internetIP, "POST", "/api/password", `{"old":"","new":"noch-ein-passwort"}`); code != 403 {
		t.Fatalf("Passwort ohne altes geändert: %d", code)
	}
	if _, body := a.doFrom(hotelIP, "GET", "/api/admin/users", ""); !strings.Contains(body, `"password":true`) {
		t.Fatalf("Verwaltung: %s", body)
	}
}
