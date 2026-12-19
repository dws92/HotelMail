package web

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	"hotelmail/internal/mailparse"
	"hotelmail/internal/store"
	"hotelmail/internal/testutil"
)

func TestDrafts(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.loginAs("anna")
	acc := strconv.FormatInt(e.accID, 10)
	var ident store.Identity
	c.json("POST", "/api/identities", `{"accountId":`+acc+`,"name":"Hotel","email":"info@hotel.de","signatureHtml":"<p>Gruß {{name}}</p>"}`, &ident)
	drafts := func() []*store.Message {
		t.Helper()
		e.resync(t)
		return messagesIn(t, e, "Entwürfe")
	}

	// Vorbereiten ohne Empfänger, mit halb getippter Adresse in CC und Anhang
	pdf := base64.StdEncoding.EncodeToString([]byte("%PDF-1.4 Angebot"))
	html := `<div>Angebot für Ihre Gruppe</div><div>[[hm-signatur]]</div>`
	var saved struct {
		DraftID int64 `json:"draftId"`
	}
	body := func(id int64, subject, extra string) string {
		return fmt.Sprintf(`{"draftId":%d,"identityId":%d,"to":"","cc":"halb@","subject":%q,"html":%q,"sigInline":true,"attachments":[{"name":"Angebot.pdf","data":%q}]%s}`,
			id, ident.ID, subject, html, pdf, extra)
	}
	if code := c.json("POST", "/api/drafts", body(0, "Gruppenangebot", ""), &saved); code != 200 || saved.DraftID == 0 {
		t.Fatalf("Entwurf speichern: %d %+v", code, saved)
	}
	list := drafts()
	if len(list) != 1 || list[0].Subject != "Gruppenangebot" {
		t.Fatalf("Kopie in Entwürfe: %+v", list)
	}
	// verschlüsselt gespeichert
	var data []byte
	e.st.DB.QueryRow(`SELECT data FROM compose_drafts`).Scan(&data)
	if len(data) == 0 || strings.Contains(string(data), "Gruppenangebot") {
		t.Fatal("Entwurf nicht verschlüsselt")
	}

	// erneut speichern ersetzt die Kopie
	if code := c.json("POST", "/api/drafts", body(saved.DraftID, "Gruppenangebot Mai", ""), &saved); code != 200 {
		t.Fatalf("erneut speichern: %d", code)
	}
	list = drafts()
	if len(list) != 1 || list[0].Subject != "Gruppenangebot Mai" {
		t.Fatalf("alte Kopie nicht ersetzt: %+v", list)
	}

	// Weiterschreiben: voller Stand mit Signaturstelle und Anhang
	var d draftOut
	if code := c.json("GET", fmt.Sprintf("/api/messages/%d/draft", list[0].ID), "", &d); code != 200 {
		t.Fatalf("Entwurf öffnen: %d", code)
	}
	if d.DraftID != saved.DraftID || d.Cc != "halb@" || !strings.Contains(d.HTML, d.Mark) || len(d.Attachments) != 1 ||
		d.Attachments[0].Name != "Angebot.pdf" || d.Attachments[0].Size != 16 || d.IdentityID != ident.ID {
		t.Fatalf("Entwurf: %+v", d)
	}
	// Mails außerhalb von „Entwürfe“ sind keine Entwürfe
	testutil.Append(t, e.admin, "INBOX", "From: g@example.org\r\nSubject: Eingang\r\nMessage-ID: <in1@example.org>\r\n\r\nHallo\r\n")
	e.resync(t)
	for _, m := range messagesIn(t, e, "INBOX") {
		if m.Subject == "Eingang" {
			if code := c.json("GET", fmt.Sprintf("/api/messages/%d/draft", m.ID), "", nil); code != 400 {
				t.Fatalf("Posteingang als Entwurf: %d", code)
			}
		}
	}
	// ohne Zugriff aufs Postfach: weder öffnen noch überschreiben
	e.addUser(t, "max", "Max", "user")
	e.st.SetUserAccounts(t.Context(), mustUser(t, e, "max"), []int64{})
	m := e.client(t)
	m.loginAs("max")
	if code := m.json("GET", fmt.Sprintf("/api/messages/%d/draft", list[0].ID), "", nil); code != 404 {
		t.Fatalf("fremder Entwurf geöffnet: %d", code)
	}
	if code := m.json("POST", "/api/drafts", body(saved.DraftID, "x", ""), nil); code != 404 {
		t.Fatalf("fremder Entwurf überschrieben: %d", code)
	}

	// Senden entfernt den Entwurf
	sendBody := fmt.Sprintf(`{"draftId":%d,"draftMessageId":%d,"identityId":%d,"to":"gruppe@example.org","subject":"Gruppenangebot Mai","html":%q,"sigInline":true,"attachments":[{"name":"Angebot.pdf","data":%q}]}`,
		saved.DraftID, list[0].ID, ident.ID, html, pdf)
	if code := c.json("POST", "/api/send", sendBody, nil); code != 200 {
		t.Fatalf("senden: %d", code)
	}
	if p, err := mailparse.Parse(e.sink.Last().Data); err != nil || !strings.Contains(p.Text, "Gruß Anna Rezeption") || len(p.Attachments) != 1 {
		t.Fatal("Signatur fehlt in der gesendeten Mail")
	}
	if list = drafts(); len(list) != 0 {
		t.Fatalf("Entwurf nach dem Senden noch da: %+v", list)
	}
	var n int
	e.st.DB.QueryRow(`SELECT count(*) FROM compose_drafts`).Scan(&n)
	if n != 0 {
		t.Fatal("gespeicherter Entwurf nach dem Senden noch da")
	}

	// Entwurf aus Outlook weiterbearbeiten
	foreign := "From: Hotel <info@hotel.de>\r\nTo: chef@example.org\r\nSubject: Aus Outlook\r\nMessage-ID: <ol1@hotel.de>\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=X\r\n\r\n" +
		"--X\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nNoch nicht fertig\r\n" +
		"--X\r\nContent-Type: application/pdf; name=plan.pdf\r\nContent-Disposition: attachment; filename=plan.pdf\r\nContent-Transfer-Encoding: base64\r\n\r\n" + pdf + "\r\n--X--\r\n"
	testutil.Append(t, e.admin, "Entwürfe", foreign, imap.FlagDraft)
	list = drafts()
	if len(list) != 1 {
		t.Fatalf("Outlook-Entwurf: %+v", list)
	}
	d = draftOut{}
	c.json("GET", fmt.Sprintf("/api/messages/%d/draft", list[0].ID), "", &d)
	if d.DraftID != 0 || d.DraftMessageID != list[0].ID || d.Subject != "Aus Outlook" || !strings.Contains(d.HTML, "Noch nicht fertig") ||
		len(d.Attachments) != 1 || d.Attachments[0].Name != "plan.pdf" || d.IdentityID != ident.ID {
		t.Fatalf("Outlook-Entwurf übernommen: %+v", d)
	}
	// gespeichert ersetzt er das Original
	if code := c.json("POST", "/api/drafts", fmt.Sprintf(`{"draftMessageId":%d,"identityId":%d,"to":"chef@example.org","subject":"Aus Outlook","html":"<div>Jetzt fertig</div>","sigInline":true}`, list[0].ID, ident.ID), &saved); code != 200 {
		t.Fatalf("Outlook-Entwurf speichern: %d", code)
	}
	if list = drafts(); len(list) != 1 || list[0].MessageID == "ol1@hotel.de" {
		t.Fatalf("Original nicht ersetzt: %+v", list)
	}
	// Verwerfen löscht beides
	if code := c.json("POST", "/api/drafts/delete", fmt.Sprintf(`{"draftId":%d}`, saved.DraftID), nil); code != 200 {
		t.Fatalf("verwerfen: %d", code)
	}
	if list = drafts(); len(list) != 0 {
		t.Fatalf("verworfener Entwurf noch da: %+v", list)
	}
}

// Postfach ohne Absender (z. B. das allgemeine Postfach): HotelMail legt einen
// mit Name und Adresse des Postfachs an, statt aus einem anderen Postfach zu antworten.
func TestIdentityForMailboxWithoutSender(t *testing.T) {
	e := newEnv(t)
	if _, err := e.st.DB.Exec(`UPDATE accounts SET email='info@hotel-test.de' WHERE id=?`, e.accID); err != nil {
		t.Fatal(err)
	}
	c := e.client(t)
	c.loginAs("anna")
	var ids []store.Identity
	c.json("GET", "/api/identities", "", &ids)
	if len(ids) != 1 || ids[0].AccountID != e.accID || ids[0].Email != "info@hotel-test.de" || ids[0].UserID != 0 || !ids[0].IsDefault {
		t.Fatalf("Absender: %+v", ids)
	}
	c.json("GET", "/api/identities", "", &ids) // nicht doppelt
	if len(ids) != 1 {
		t.Fatalf("doppelt angelegt: %+v", ids)
	}
}
