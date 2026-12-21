package web

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"hotelmail/internal/mailparse"
	"hotelmail/internal/store"
	"hotelmail/internal/testutil"
)

func TestSignatureInlineAndAttachments(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.loginAs("anna")
	acc := strconv.FormatInt(e.accID, 10)
	var ident store.Identity
	c.json("POST", "/api/identities", `{"accountId":`+acc+`,"name":"Hotel","email":"info@hotel.de","signatureHtml":"<p>Herzliche Grüße<br>{{name}}</p>"}`, &ident)

	// Signatur für den Editor: Platzhalter ersetzt
	var sig struct{ HTML, Mark string }
	c.json("GET", fmt.Sprintf("/api/identities/%d/signature", ident.ID), "", &sig)
	if !strings.Contains(sig.HTML, "Anna Rezeption") || sig.Mark == "" {
		t.Fatalf("Signatur: %+v", sig)
	}

	send := func(body string) (int, string) {
		t.Helper()
		code := c.json("POST", "/api/send", body, nil)
		return code, string(e.sink.Last().Data)
	}
	// Signatur an der Marke: zwischen eigenem Text und Zitat
	html := `<div>Danke für Ihre Nachricht.</div><div>[[hm-signatur]]</div><div class="hm-quote-head">Am Montag schrieb Gast:</div><blockquote><div>Alte Mail</div></blockquote>`
	pdf := base64.StdEncoding.EncodeToString([]byte("%PDF-1.4 Angebot"))
	code, raw := send(fmt.Sprintf(`{"identityId":%d,"to":"gast@example.org","subject":"AW: Test","html":%q,"sigInline":true,"attachments":[{"name":"C:\\fakepath\\Angebot März.pdf","data":%q}]}`, ident.ID, html, pdf))
	if code != 200 {
		t.Fatalf("senden: %d", code)
	}
	p, err := mailparse.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	own, sg, quote := strings.Index(p.HTML, "Danke"), strings.Index(p.HTML, "Anna Rezeption"), strings.Index(p.HTML, "Alte Mail")
	if !(own >= 0 && own < sg && sg < quote) || strings.Contains(p.HTML, "[[hm-signatur]]") {
		t.Fatalf("Signatur nicht zwischen Text und Zitat:\n%s", p.HTML)
	}
	if strings.Count(p.HTML, "Anna Rezeption") != 1 || strings.Contains(p.Text, "[[hm-signatur]]") {
		t.Fatal("Signatur doppelt oder Marke im Text")
	}
	if ti, ts := strings.Index(p.Text, "Danke"), strings.Index(p.Text, "Anna Rezeption"); !(ti >= 0 && ti < ts && ts < strings.Index(p.Text, "Alte Mail")) {
		t.Fatalf("Textfassung:\n%s", p.Text)
	}
	if len(p.Attachments) != 1 || p.Attachments[0].Filename != "Angebot März.pdf" || p.Attachments[0].ContentType != "application/pdf" ||
		string(p.Attachments[0].Data()) != "%PDF-1.4 Angebot" {
		t.Fatalf("Anhang: %+v", p.Attachments)
	}

	// Signatur im Editor gelöscht → keine Signatur
	_, raw = send(fmt.Sprintf(`{"identityId":%d,"to":"gast@example.org","subject":"x","html":"<div>Kurz</div>","sigInline":true}`, ident.ID))
	if strings.Contains(raw, "Anna Rezeption") {
		t.Fatal("gelöschte Signatur trotzdem gesendet")
	}
	// … außer bei erzwungener Firmensignatur
	c.json("POST", "/api/admin/signature", `{"html":"<p>Firma {{name}}</p>","force":true}`, nil)
	_, raw = send(fmt.Sprintf(`{"identityId":%d,"to":"gast@example.org","subject":"x","html":"<div>Kurz</div>","sigInline":true}`, ident.ID))
	if !strings.Contains(raw, "Firma Anna Rezeption") {
		t.Fatal("erzwungene Firmensignatur fehlt")
	}

	// Grenzen
	if code, _ := send(fmt.Sprintf(`{"identityId":%d,"to":"gast@example.org","subject":"x","body":"x","attachments":[{"name":"a.txt","data":"!!"}]}`, ident.ID)); code != 400 {
		t.Fatalf("kaputtes Base64: %d", code)
	}
	if code, _ := send(fmt.Sprintf(`{"identityId":%d,"to":"gast@example.org","subject":"x","body":"x","attachments":[{"name":"a.txt","data":""}]}`, ident.ID)); code != 400 {
		t.Fatalf("leere Datei: %d", code)
	}
}

func TestForwardAttachmentsAndInlineView(t *testing.T) {
	e := newEnv(t)
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	raw := "From: Gast <gast@example.org>\r\nTo: info@hotel-test.de\r\nSubject: Unterlagen\r\nMessage-ID: <unter1@example.org>\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=X\r\n\r\n" +
		"--X\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nAnbei die Unterlagen.\r\n" +
		"--X\r\nContent-Type: application/pdf; name=liste.pdf\r\nContent-Disposition: attachment; filename=liste.pdf\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte("%PDF-1.7 Gaesteliste")) + "\r\n" +
		"--X\r\nContent-Type: image/png; name=foto.png\r\nContent-Disposition: attachment; filename=foto.png\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString(png) + "\r\n" +
		"--X\r\nContent-Type: text/html; name=trick.pdf\r\nContent-Disposition: attachment; filename=trick.pdf\r\n\r\n<script>alert(1)</script>\r\n" +
		"--X\r\nContent-Type: image/svg+xml; name=bild.svg\r\nContent-Disposition: attachment; filename=bild.svg\r\n\r\n<svg onload=alert(1)></svg>\r\n--X--\r\n"
	testutil.Append(t, e.admin, "INBOX", raw)
	e.resync(t)
	c := e.client(t)
	c.loginAs("anna")
	var id string
	for _, m := range messagesIn(t, e, "INBOX") {
		if m.Subject == "Unterlagen" {
			id = strconv.FormatInt(m.ID, 10)
		}
	}
	get := func(path string) (string, string, string, string) {
		res, body := c.do("GET", path, "", false)
		return res.Header.Get("Content-Type"), res.Header.Get("Content-Disposition"), res.Header.Get("Content-Security-Policy"), body
	}
	ct, cd, _, _ := get("/api/messages/" + id + "/attachments/0?view=1")
	if ct != "application/pdf" || !strings.HasPrefix(cd, "inline") {
		t.Fatalf("PDF nicht im Browser: %s %s", ct, cd)
	}
	ct, cd, csp, _ := get("/api/messages/" + id + "/attachments/1?view=1")
	if ct != "image/png" || !strings.HasPrefix(cd, "inline") || !strings.Contains(csp, "sandbox") {
		t.Fatalf("Bild: %s %s %s", ct, cd, csp)
	}
	// als PDF getarntes HTML und SVG: nie im Browser
	for _, i := range []string{"2", "3"} {
		ct, cd, _, _ = get("/api/messages/" + id + "/attachments/" + i + "?view=1")
		if ct != "application/octet-stream" || !strings.HasPrefix(cd, "attachment") {
			t.Fatalf("Anhang %s im Browser angezeigt: %s %s", i, ct, cd)
		}
	}
	// ohne view: Download wie bisher
	if ct, cd, _, _ = get("/api/messages/" + id + "/attachments/0"); !strings.HasPrefix(cd, "attachment") {
		t.Fatalf("Download: %s %s", ct, cd)
	}

	// Weiterleiten mit ausgewählten Anhängen der Originalmail
	acc := strconv.FormatInt(e.accID, 10)
	var ident store.Identity
	c.json("POST", "/api/identities", `{"accountId":`+acc+`,"name":"Hotel","email":"info@hotel.de"}`, &ident)
	if code := c.json("POST", "/api/send", fmt.Sprintf(`{"identityId":%d,"to":"kollege@example.org","subject":"WG: Unterlagen","body":"zur Info","forwardId":%s,"forwardAtts":[0,1]}`, ident.ID, id), nil); code != 200 {
		t.Fatalf("weiterleiten: %d", code)
	}
	p, _ := mailparse.Parse(e.sink.Last().Data)
	if len(p.Attachments) != 2 || p.Attachments[0].Filename != "liste.pdf" || p.Attachments[1].Filename != "foto.png" {
		t.Fatalf("weitergeleitete Anhänge: %+v", p.Attachments)
	}
	if code := c.json("POST", "/api/send", fmt.Sprintf(`{"identityId":%d,"to":"k@example.org","subject":"x","body":"x","forwardId":%s,"forwardAtts":[9]}`, ident.ID, id), nil); code != 400 {
		t.Fatalf("ungültiger Anhang: %d", code)
	}
	// fremde Mail: Mitarbeiter ohne Zugriff kann keine Anhänge weiterleiten
	e.addUser(t, "max", "Max", "user")
	e.st.SetUserAccounts(t.Context(), mustUser(t, e, "max"), []int64{})
	m := e.client(t)
	m.loginAs("max")
	if code := m.json("POST", "/api/send", fmt.Sprintf(`{"identityId":%d,"to":"k@example.org","subject":"x","body":"x","forwardId":%s,"forwardAtts":[0]}`, ident.ID, id), nil); code != 400 {
		t.Fatalf("fremde Anhänge weitergeleitet: %d", code)
	}
}

func mustUser(t *testing.T, e *testEnv, name string) int64 {
	u, err := e.st.UserByName(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func TestSignatureOfOtherSender(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.loginAs("anna")
	acc := strconv.FormatInt(e.accID, 10)
	var a, b store.Identity
	c.json("POST", "/api/identities", `{"accountId":`+acc+`,"name":"Hotel","email":"info@hotel.de","signatureHtml":"<p>Rezeption Seeblick</p>"}`, &a)
	c.json("POST", "/api/identities", `{"accountId":`+acc+`,"name":"Bankett","email":"bankett@hotel.de","signatureHtml":"<p>Bankettabteilung Seeblick</p>"}`, &b)
	html := `<div>Hallo</div><div>[[hm-signatur]]</div>`
	if code := c.json("POST", "/api/send", fmt.Sprintf(`{"identityId":%d,"sigIdentityId":%d,"to":"gast@example.org","subject":"x","html":%q,"sigInline":true}`, a.ID, b.ID, html), nil); code != 200 {
		t.Fatalf("senden: %d", code)
	}
	raw := string(e.sink.Last().Data)
	if !strings.Contains(raw, "Bankettabteilung") || strings.Contains(raw, "Rezeption Seeblick") || !strings.Contains(raw, "info@hotel.de") {
		t.Fatalf("falsche Signatur oder Absender:\n%s", raw)
	}
	e.addUser(t, "max", "Max", "user")
	m := e.client(t)
	m.loginAs("max")
	// unbekannte Identität als Signatur: abgelehnt
	if code := m.json("POST", "/api/send", fmt.Sprintf(`{"identityId":%d,"sigIdentityId":999999,"to":"gast@example.org","subject":"x","html":%q,"sigInline":true}`, a.ID, html), nil); code != 400 {
		t.Errorf("unbekannte Signatur angenommen: %d", code)
	}
}

func TestSignatureEditedInText(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.loginAs("anna")
	acc := strconv.FormatInt(e.accID, 10)
	var a store.Identity
	c.json("POST", "/api/identities", `{"accountId":`+acc+`,"name":"Hotel","email":"info@hotel.de","signatureHtml":"<p>Rezeption Seeblick</p>"}`, &a)
	html := `<div>Hallo</div><div>[[hm-signatur]]</div>`
	send := func(sig string) (int, string) {
		code := c.json("POST", "/api/send", fmt.Sprintf(`{"identityId":%d,"to":"gast@example.org","subject":"x","html":%q,"sigInline":true,"sigHtml":%q}`, a.ID, html, sig), nil)
		return code, string(e.sink.Last().Data)
	}
	code, raw := send(`<p>Rezeption Seeblick – heute Frau Lange</p><script>alert(1)</script>`)
	if code != 200 || !strings.Contains(raw, "heute Frau Lange") || strings.Contains(raw, "<script") {
		t.Fatalf("geänderte Signatur fehlt oder unbereinigt (%d):\n%s", code, raw)
	}
	// Entwurf behält die geänderte Signatur
	if code := c.json("POST", "/api/drafts", fmt.Sprintf(`{"identityId":%d,"to":"","subject":"E","html":%q,"sigInline":true,"sigHtml":"<p>Nur im Entwurf</p>"}`, a.ID, html), nil); code != 200 {
		t.Fatalf("Entwurf: %d", code)
	}
	e.resync(t)
	list := messagesIn(t, e, "Entwürfe")
	if len(list) != 1 {
		t.Fatalf("Entwürfe: %d", len(list))
	}
	var out struct {
		SigHTML string `json:"sigHtml"`
	}
	c.json("GET", fmt.Sprintf("/api/messages/%d/draft", list[0].ID), "", &out)
	if !strings.Contains(out.SigHTML, "Nur im Entwurf") {
		t.Errorf("Entwurf ohne geänderte Signatur: %q", out.SigHTML)
	}
	// erzwungene Firmensignatur: Änderungen im Text zählen nicht
	if code := c.json("POST", "/api/admin/signature", `{"html":"<p>Firmensignatur Pflicht</p>","force":true}`, nil); code != 200 {
		t.Fatalf("Firmensignatur: %d", code)
	}
	var info struct {
		Locked bool `json:"locked"`
	}
	c.json("GET", fmt.Sprintf("/api/identities/%d/signature", a.ID), "", &info)
	if !info.Locked {
		t.Error("erzwungene Signatur nicht als gesperrt gemeldet")
	}
	if _, raw = send(`<p>Eigene Signatur</p>`); strings.Contains(raw, "Eigene Signatur") || !strings.Contains(raw, "Firmensignatur Pflicht") {
		t.Errorf("erzwungene Signatur umgangen:\n%s", raw)
	}
}
