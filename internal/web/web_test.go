package web

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2/imapclient"

	"hotelmail/internal/archive"
	"hotelmail/internal/auth"
	"hotelmail/internal/imapx"
	"hotelmail/internal/secret"
	"hotelmail/internal/store"
	"hotelmail/internal/testutil"
)

const evilMail = "From: Angreifer <evil@example.com>\r\nTo: info@hotel-test.de\r\nSubject: Ihre Buchung\r\nDate: Mon, 02 Dec 2024 10:00:00 +0100\r\nMessage-ID: <evil1@example.com>\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=B\r\n\r\n--B\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p onclick=\"steal()\">Hallo</p><script>alert(document.cookie)</script><img src=\"https://tracker.example/pixel.gif\"><a href=\"javascript:alert(1)\">Klick</a><iframe src=\"https://evil\"></iframe>\r\n--B\r\nContent-Type: text/html; name=\"rechnung.html\"\r\nContent-Disposition: attachment; filename=\"../../rechnung.html\"\r\n\r\n<script>alert(1)</script>\r\n--B--\r\n"

type testEnv struct {
	ts    *httptest.Server
	st    *store.Store
	sink  *testutil.SMTPSink
	accID int64
	srv   *Server
	imap  string // Adresse des Test-IMAP-Servers
	smtp  string
	admin *imapclient.Client // zum Einliefern weiterer Test-Mails
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	imapAddr, admin := testutil.StartIMAP(t, "Gesendet", "Papierkorb", "Archiv", "Entwürfe")
	smtpAddr, sink := testutil.StartSMTP(t)
	testutil.Append(t, admin, "INBOX", evilMail)

	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secret.New(make([]byte, 32))
	st.SetCipher(box)
	ih, ip, _ := net.SplitHostPort(imapAddr)
	sh, sp, _ := net.SplitHostPort(smtpAddr)
	ipn, _ := strconv.Atoi(ip)
	spn, _ := strconv.Atoi(sp)
	acc := &store.Account{Name: "Hotel", IMAPHost: ih, IMAPPort: ipn, IMAPSecurity: "none", IMAPUser: "hotel",
		IMAPPass: box.Seal("geheim-passwort"), SMTPHost: sh, SMTPPort: spn, SMTPSecurity: "none"}
	ctx := context.Background()
	acc.ID, _ = st.CreateAccount(ctx, acc)
	hash, _ := auth.HashPassword("richtig-langes-passwort")
	if _, err := st.CreateUser(ctx, "anna", "Anna Rezeption", hash, "admin"); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	syncer := imapx.NewSyncer(st, box, log)
	syncer.AllowInsecure = true
	if syncer.Archive, err = archive.Open(t.TempDir(), box, st); err != nil {
		t.Fatal(err)
	}
	if err := syncer.SyncAccount(ctx, acc); err != nil {
		t.Fatal(err)
	}
	pool := imapx.NewPool(st, box, true)
	t.Cleanup(pool.Close)
	srv := New(Config{SecureCookies: false, AllowInsecure: true}, st, box, pool, syncer, log)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &testEnv{ts: ts, st: st, sink: sink, accID: acc.ID, srv: srv, imap: imapAddr, smtp: smtpAddr, admin: admin}
}

type client struct {
	t    *testing.T
	hc   *http.Client
	base string
}

func (e *testEnv) client(t *testing.T) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, hc: &http.Client{Jar: jar}, base: e.ts.URL}
}

func (c *client) do(method, path, body string, csrf bool) (*http.Response, string) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.base+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf {
		req.Header.Set("X-Requested-With", "hotelmail")
	}
	res, err := c.hc.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	return res, string(b)
}

func (c *client) login(pw string) int {
	res, _ := c.do("POST", "/api/login", `{"username":"anna","password":"`+pw+`"}`, true)
	return res.StatusCode
}

func TestAuthAndCSRF(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)

	if res, _ := c.do("GET", "/api/me", "", false); res.StatusCode != 401 {
		t.Fatalf("ohne Anmeldung: %d", res.StatusCode)
	}
	// Login ohne CSRF-Header muss scheitern
	if res, _ := c.do("POST", "/api/login", `{"username":"anna","password":"richtig-langes-passwort"}`, false); res.StatusCode != 403 {
		t.Fatalf("Login ohne CSRF-Header: %d", res.StatusCode)
	}
	if code := c.login("falsch"); code != 401 {
		t.Fatalf("falsches Passwort: %d", code)
	}
	if code := c.login("richtig-langes-passwort"); code != 200 {
		t.Fatalf("Login: %d", code)
	}
	res, body := c.do("GET", "/api/me", "", false)
	if res.StatusCode != 200 || !strings.Contains(body, "Anna Rezeption") {
		t.Fatalf("me: %d %s", res.StatusCode, body)
	}
	if strings.Contains(body, "imap") || strings.Contains(body, "Pass") {
		t.Fatalf("Zugangsdaten im API-Ergebnis: %s", body)
	}
	// Sicherheits-Header
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
		if res.Header.Get(h) == "" {
			t.Errorf("Header %s fehlt", h)
		}
	}
	// Fremder Origin wird abgelehnt
	req, _ := http.NewRequest("POST", e.ts.URL+"/api/sync", nil)
	req.Header.Set("X-Requested-With", "hotelmail")
	req.Header.Set("Origin", "https://boese-seite.example")
	r2, _ := c.hc.Do(req)
	if r2.StatusCode != 403 {
		t.Fatalf("fremder Origin: %d", r2.StatusCode)
	}
	// Abmelden macht die Sitzung ungültig
	c.do("POST", "/api/logout", "", true)
	if res, _ := c.do("GET", "/api/me", "", false); res.StatusCode != 401 {
		t.Fatal("Sitzung nach Abmeldung noch gültig")
	}
}

func TestLoginLockout(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	for i := 0; i < 8; i++ {
		c.login("falsch-falsch")
	}
	if code := c.login("richtig-langes-passwort"); code != 429 {
		t.Fatalf("nach 8 Fehlversuchen erwartet 429, bekommen %d", code)
	}
}

func TestMessageSecurity(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.login("richtig-langes-passwort")
	_, body := c.do("GET", "/api/search?q=buchung", "", false)
	var sr struct {
		Messages []store.Message `json:"messages"`
	}
	json.Unmarshal([]byte(body), &sr)
	if len(sr.Messages) != 1 {
		t.Fatalf("Suche: %s", body)
	}
	id := strconv.FormatInt(sr.Messages[0].ID, 10)

	res, html := c.do("GET", "/api/messages/"+id+"/body", "", false)
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "img-src data:;") || strings.Contains(csp, "script-src") {
		t.Errorf("CSP für Mailinhalt: %q", csp)
	}
	for _, bad := range []string{"<script", "onclick", "javascript:", "<iframe", "document.cookie"} {
		if strings.Contains(html, bad) {
			t.Errorf("gefährlicher Inhalt %q nicht entfernt:\n%s", bad, html)
		}
	}
	if !strings.Contains(html, "Hallo") {
		t.Error("harmloser Inhalt fehlt")
	}
	res, _ = c.do("GET", "/api/messages/"+id+"/body?images=1", "", false)
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "img-src data: https:") {
		t.Error("Bilder laden schaltet externe Bilder nicht frei")
	}

	res, _ = c.do("GET", "/api/messages/"+id+"/attachments/0", "", false)
	cd := res.Header.Get("Content-Disposition")
	if res.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(cd, "attachment") || strings.Contains(cd, "..") {
		t.Errorf("Anhang unsicher ausgeliefert: %q %q", res.Header.Get("Content-Type"), cd)
	}
}

func TestSendAndIdentity(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.login("richtig-langes-passwort")
	sig := `<p>Herzliche Grüße<br>{{name}}<br><b>Hotel Seeblick</b></p><script>x()</script>`
	sigJSON, _ := json.Marshal(sig)
	res, body := c.do("POST", "/api/identities", `{"accountId":`+strconv.FormatInt(e.accID, 10)+`,"name":"Hotel Seeblick","email":"info@seeblick.de","signatureHtml":`+string(sigJSON)+`,"isDefault":true}`, true)
	if res.StatusCode != 200 {
		t.Fatalf("Identität: %d %s", res.StatusCode, body)
	}
	if strings.Contains(body, "script") {
		t.Fatal("Signatur nicht bereinigt")
	}
	var ident store.Identity
	json.Unmarshal([]byte(body), &ident)

	_, body = c.do("GET", "/api/search?q=buchung", "", false)
	var sr struct {
		Messages []store.Message `json:"messages"`
	}
	json.Unmarshal([]byte(body), &sr)
	orig := sr.Messages[0]

	req := map[string]any{"identityId": ident.ID, "to": "Gast <gast@example.org>", "bcc": "chef@seeblick.de",
		"subject": "AW: Ihre Buchung", "body": "Vielen Dank für Ihre Anfrage!", "replyToId": orig.ID}
	rb, _ := json.Marshal(req)
	res, body = c.do("POST", "/api/send", string(rb), true)
	if res.StatusCode != 200 {
		t.Fatalf("Senden: %d %s", res.StatusCode, body)
	}
	m := e.sink.Last()
	data := string(m.Data)
	if m.From != "info@seeblick.de" || len(m.To) != 2 {
		t.Fatalf("Umschlag falsch: %+v", m)
	}
	if strings.Contains(data, "chef@seeblick.de") {
		t.Error("BCC-Empfänger steht im Mailkopf")
	}
	for _, want := range []string{"In-Reply-To: <evil1@example.com>", "Anna Rezeption", "Hotel Seeblick", "multipart/alternative"} {
		if !strings.Contains(data, want) {
			t.Errorf("gesendete Mail enthält %q nicht:\n%s", want, data)
		}
	}
	if strings.Contains(data, "x()") {
		t.Error("Skript aus Signatur in gesendeter Mail")
	}
	// HTML aus dem Editor: bereinigt, für Outlook aufbereitet, mit Textfassung und Inline-Bild
	png := "iVBORw0KGgoAAAANSUhEUgAAAAoAAAAKCAYAAACNMs+9AAAAFklEQVR42mNk+M9Qz0AEYBxVSF+FAAhKDveksOjmAAAAAElFTkSuQmCC"
	hreq := map[string]any{"identityId": ident.ID, "to": "gast@example.org", "subject": "Angebot",
		"body": "egal", "html": `<div>Hallo <b>Frau Müller</b></div><ul><li>Seeblick</li></ul>` +
			`<img src="data:image/png;base64,` + png + `" style="width:80px"><script>alert(1)</script><a href="javascript:x()">böse</a>`}
	rb, _ = json.Marshal(hreq)
	if res, body := c.do("POST", "/api/send", string(rb), true); res.StatusCode != 200 {
		t.Fatalf("HTML senden: %d %s", res.StatusCode, body)
	}
	hdata := strings.NewReplacer("=\r\n", "", "=3D", "=", "=C3=BC", "ü").Replace(string(e.sink.Last().Data))
	for _, want := range []string{"<b>Frau Müller</b>", `<ul style="margin-top:0;margin-bottom:0">`, `width="80"`, "cid:bild",
		"Hallo Frau Müller", "- Seeblick", "multipart/related"} {
		if !strings.Contains(hdata, want) {
			t.Errorf("HTML-Mail enthält %q nicht:\n%s", want, hdata)
		}
	}
	for _, bad := range []string{"<script", "javascript:", "data:image", "egal"} {
		if strings.Contains(hdata, bad) {
			t.Errorf("HTML-Mail enthält %q", bad)
		}
	}

	// Kopie in Gesendet + Original beantwortet
	f, _ := e.st.FolderByName(context.Background(), e.accID, "Gesendet")
	if n, _ := e.st.CountFolder(context.Background(), f.ID); n != 0 {
		// Gesendet wird erst beim nächsten Abgleich eingelesen
		t.Logf("Gesendet enthält bereits %d", n)
	}
	om, _ := e.st.Message(context.Background(), orig.ID)
	if !om.Answered {
		t.Error("Original nicht als beantwortet markiert")
	}

	// Header-Injection im Betreff/Empfänger
	req["subject"] = "Hallo\r\nBcc: opfer@example.com"
	req["to"] = "gast@example.org\r\nBcc: x@y.de"
	rb, _ = json.Marshal(req)
	if res, _ := c.do("POST", "/api/send", string(rb), true); res.StatusCode != 400 {
		t.Errorf("Header-Injection nicht abgewiesen: %d", res.StatusCode)
	}
}
