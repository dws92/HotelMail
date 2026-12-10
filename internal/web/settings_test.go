package web

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAdminUserManagement(t *testing.T) {
	e := newEnv(t)
	maxID := e.addUser(t, "max", "Max Bankett", "user")
	admin := e.client(t)
	admin.loginAs("anna")
	user := e.client(t)
	user.loginAs("max")

	// normale Benutzer kommen nicht an die Verwaltung
	if code := user.json("GET", "/api/admin/users", "", nil); code != 403 {
		t.Fatalf("Benutzer sieht Verwaltung: %d", code)
	}
	if code := user.json("POST", "/api/admin/users", `{"username":"x1","displayName":"X","role":"admin","password":"richtig-langes-passwort"}`, nil); code != 403 {
		t.Fatalf("Benutzer legt Admin an: %d", code)
	}

	// anlegen: Validierung
	for _, bad := range []string{
		`{"username":"A B","displayName":"X","role":"user","password":"richtig-langes-passwort"}`,
		`{"username":"lena","displayName":"Lena","role":"root","password":"richtig-langes-passwort"}`,
		`{"username":"lena","displayName":"Lena","role":"user","password":"kurz"}`,
		`{"username":"max","displayName":"Max","role":"user","password":"richtig-langes-passwort"}`,
	} {
		if code := admin.json("POST", "/api/admin/users", bad, nil); code == 200 {
			t.Fatalf("ungültige Eingabe angenommen: %s", bad)
		}
	}
	var created struct{ ID int64 }
	if code := admin.json("POST", "/api/admin/users", `{"username":"Lena","displayName":"Lena Küche","role":"user","password":"richtig-langes-passwort","position":"Küchenchefin"}`, &created); code != 200 {
		t.Fatalf("anlegen: %d", code)
	}
	lena := e.client(t)
	lena.loginAs("lena") // Benutzername wird klein geschrieben

	// sperren meldet sofort ab
	if code := admin.json("POST", fmt.Sprintf("/api/admin/users/%d", created.ID), `{"displayName":"Lena Küche","role":"user","disabled":true}`, nil); code != 200 {
		t.Fatalf("sperren: %d", code)
	}
	if code := lena.json("GET", "/api/me", "", nil); code != 401 {
		t.Fatalf("gesperrter Benutzer noch angemeldet: %d", code)
	}

	// sich selbst nicht entmachten, letzter Admin bleibt
	var me struct{ User struct{ ID int64 } }
	admin.json("GET", "/api/me", "", &me)
	if code := admin.json("POST", fmt.Sprintf("/api/admin/users/%d", me.User.ID), `{"displayName":"Anna","role":"user"}`, nil); code != 400 {
		t.Fatalf("Selbst-Herabstufung: %d", code)
	}
	if err := e.st.UpdateUser(context.Background(), me.User.ID, "Anna", "user", false, "", "", ""); err == nil {
		t.Fatal("letzter Admin konnte entfernt werden")
	}

	// Passwort zurücksetzen beendet die Sitzungen des Benutzers
	if code := admin.json("POST", fmt.Sprintf("/api/admin/users/%d/password", maxID), `{"password":"neues-langes-passwort"}`, nil); code != 200 {
		t.Fatalf("Passwort zurücksetzen: %d", code)
	}
	if code := user.json("GET", "/api/me", "", nil); code != 401 {
		t.Fatal("alte Sitzung nach Passwort-Reset noch gültig")
	}

	// Passwort-Hash und Sitzungen tauchen in der Liste nicht auf
	_, body := admin.do("GET", "/api/admin/users", "", false)
	if strings.Contains(body, "argon2") || strings.Contains(body, "pw") {
		t.Fatalf("Liste enthält Hash: %s", body)
	}
}

func TestOwnPassword(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.loginAs("anna")
	other := e.client(t)
	other.loginAs("anna")
	if code := c.json("POST", "/api/password", `{"old":"falsch-falsch-falsch","new":"ganz-neues-passwort"}`, nil); code != 403 {
		t.Fatalf("falsches altes Passwort: %d", code)
	}
	if code := c.json("POST", "/api/password", `{"old":"richtig-langes-passwort","new":"kurz"}`, nil); code != 400 {
		t.Fatalf("zu kurz: %d", code)
	}
	if code := c.json("POST", "/api/password", `{"old":"richtig-langes-passwort","new":"ganz-neues-passwort"}`, nil); code != 200 {
		t.Fatalf("ändern: %d", code)
	}
	if code := c.json("GET", "/api/me", "", nil); code != 200 {
		t.Fatal("eigene Sitzung nach Passwortwechsel verloren")
	}
	if code := other.json("GET", "/api/me", "", nil); code != 401 {
		t.Fatal("andere Sitzung nach Passwortwechsel noch gültig")
	}
	if c.login("ganz-neues-passwort") != 200 {
		t.Fatal("Anmeldung mit neuem Passwort")
	}
}

func TestAccountManagement(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.loginAs("anna")
	ih, ip, _ := net.SplitHostPort(e.imap)
	sh, sp, _ := net.SplitHostPort(e.smtp)

	// falsches Passwort: nicht speichern
	bad := fmt.Sprintf(`{"name":"Zweites","email":"info@hotel-test.de","imapHost":%q,"imapPort":%s,"imapSecurity":"none","imapUser":"hotel","imapPass":"falsch","smtpHost":%q,"smtpPort":%s,"smtpSecurity":"none","smtpSamePass":true}`, ih, ip, sh, sp)
	res, body := c.do("POST", "/api/admin/accounts", bad, true)
	if res.StatusCode != 400 || !strings.Contains(body, "IMAP") {
		t.Fatalf("falsches Passwort gespeichert: %d %s", res.StatusCode, body)
	}
	good := strings.Replace(bad, `"falsch"`, `"geheim-passwort"`, 1)
	var test struct{ IMAP, SMTP string }
	if code := c.json("POST", "/api/admin/accounts/test", good, &test); code != 200 || test.IMAP != "" {
		t.Fatalf("Test: %d %+v", code, test)
	}
	var saved struct{ ID int64 }
	if code := c.json("POST", "/api/admin/accounts", good, &saved); code != 200 || saved.ID == 0 {
		t.Fatalf("speichern: %d", code)
	}

	// Liste enthält keine Passwörter
	_, body = c.do("GET", "/api/admin/accounts", "", false)
	if strings.Contains(body, "geheim") || !strings.Contains(body, `"smtpSamePass":true`) {
		t.Fatalf("Kontoliste: %s", body)
	}

	// bearbeiten ohne Passwort behält das gespeicherte
	edit := fmt.Sprintf(`{"id":%d,"name":"Umbenannt","imapHost":%q,"imapPort":%s,"imapSecurity":"none","imapUser":"hotel","smtpHost":%q,"smtpPort":%s,"smtpSecurity":"none","smtpSamePass":true}`, saved.ID, ih, ip, sh, sp)
	if code := c.json("POST", "/api/admin/accounts", edit, nil); code != 200 {
		t.Fatalf("bearbeiten: %d", code)
	}
	a, _ := e.st.Account(context.Background(), saved.ID)
	if a.Name != "Umbenannt" || len(a.IMAPPass) == 0 {
		t.Fatalf("nach Bearbeiten: %+v", a)
	}

	// unverschlüsselt nur mit ausdrücklicher Freigabe
	e.srv.cfg.AllowInsecure = false
	if code := c.json("POST", "/api/admin/accounts/test", good, nil); code != 400 {
		t.Fatalf("unverschlüsselt ohne Freigabe: %d", code)
	}
	e.srv.cfg.AllowInsecure = true

	// löschen entfernt auch den Index
	if code := c.json("DELETE", fmt.Sprintf("/api/admin/accounts/%d", saved.ID), "", nil); code != 200 {
		t.Fatalf("löschen: %d", code)
	}
	if code := c.json("DELETE", fmt.Sprintf("/api/admin/accounts/%d", e.accID), "", nil); code != 200 {
		t.Fatalf("löschen 2: %d", code)
	}
	var n int
	e.st.DB.QueryRow(`SELECT count(*) FROM messages`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d Nachrichten übrig", n)
	}
}

func TestFirstRunSetup(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	// es gibt schon einen Benutzer -> keine Einrichtung
	code := e.srv.EnableSetup()
	var info struct{ Setup bool }
	c.json("GET", "/api/info", "", &info)
	if info.Setup {
		t.Fatal("Einrichtung trotz vorhandener Benutzer")
	}
	if st := c.json("POST", "/api/setup", `{"code":"`+code+`","username":"boss","password":"richtig-langes-passwort"}`, nil); st != 403 {
		t.Fatalf("Einrichtung mit vorhandenen Benutzern: %d", st)
	}

	// frische Datenbank
	e.st.DB.Exec(`DELETE FROM users`)
	code = e.srv.EnableSetup()
	c.json("GET", "/api/info", "", &info)
	if !info.Setup {
		t.Fatal("Einrichtung nicht angeboten")
	}
	if st := c.json("POST", "/api/setup", `{"code":"FALSCH","username":"boss","password":"richtig-langes-passwort"}`, nil); st != 403 {
		t.Fatalf("falscher Code: %d", st)
	}
	if st := c.json("POST", "/api/setup", `{"code":"`+strings.ToLower(code)+`","username":"boss","displayName":"Chefin","password":"richtig-langes-passwort"}`, nil); st != 200 {
		t.Fatalf("Einrichtung: %d", st)
	}
	var me struct{ User struct{ Role string } }
	if st := c.json("GET", "/api/me", "", &me); st != 200 || me.User.Role != "admin" {
		t.Fatalf("nach Einrichtung: %d %+v", st, me)
	}
	// nur einmal
	if st := c.json("POST", "/api/setup", `{"code":"`+code+`","username":"boss2","password":"richtig-langes-passwort"}`, nil); st != 403 {
		t.Fatalf("zweite Einrichtung: %d", st)
	}
}

func TestListenerRebind(t *testing.T) {
	e := newEnv(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	lst := NewListener(e.srv.Handler(), log)
	e.srv.AttachListener(lst)
	if err := lst.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- lst.Wait(ctx) }()
	defer func() { cancel(); <-done }()

	old := lst.Addr()
	c := e.client(t)
	c.base = "http://" + old
	c.loginAs("anna")

	// freien Port suchen
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	newAddr := l.Addr().String()
	l.Close()

	if code := c.json("POST", "/api/admin/system", `{"listen":"127.0.0.1:99999"}`, nil); code != 400 {
		t.Fatalf("ungültiger Port: %d", code)
	}
	// belegter Port -> Fehler, alter Port läuft weiter
	if code := c.json("POST", "/api/admin/system", `{"listen":"`+e.ts.Listener.Addr().String()+`"}`, nil); code != 400 {
		t.Fatalf("belegter Port: %d", code)
	}
	var out struct {
		Listen string
		Moved  bool
	}
	if code := c.json("POST", "/api/admin/system", `{"listen":"`+newAddr+`","syncMinutes":5}`, &out); code != 200 || !out.Moved || out.Listen != newAddr {
		t.Fatalf("Portwechsel: %d %+v", code, out)
	}
	if got := e.st.Setting(context.Background(), SettingListen); got != newAddr {
		t.Fatalf("gespeichert: %q", got)
	}
	if e.srv.syncer.CurrentInterval() != 5*time.Minute {
		t.Fatal("Intervall nicht übernommen")
	}
	// neue Adresse antwortet, alte nach kurzer Zeit nicht mehr
	c.hc.CloseIdleConnections()
	res, err := http.Get("http://" + newAddr + "/api/info")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("neue Adresse: %v", err)
	}
	res.Body.Close()
	time.Sleep(2500 * time.Millisecond)
	if _, err := net.DialTimeout("tcp", old, time.Second); err == nil {
		t.Fatal("alte Adresse lauscht noch")
	}

	// über HM_LISTEN gesperrt
	lst.Locked = true
	c.base = "http://" + newAddr
	var sys struct{ ListenLocked bool }
	c.json("GET", "/api/admin/system", "", &sys)
	if !sys.ListenLocked {
		t.Fatal("Sperre nicht gemeldet")
	}
}
