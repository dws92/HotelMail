package web

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"hotelmail/internal/imapx"
	"hotelmail/internal/store"
	"hotelmail/internal/testutil"
)

func TestAutoActive(t *testing.T) {
	berlin := "Europe/Berlin"
	loc := autoLoc(berlin)
	at := func(s string) time.Time {
		tm, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return tm
	}
	const monFri = 0b0111110
	urlaub := &store.AutoReply{Start: "2027-07-01T00:00", End: "2027-07-15T00:00", TZ: berlin}
	feierabend := &store.AutoReply{Weekdays: monFri, TimeFrom: "18:00", TimeTo: "08:00", TZ: berlin}
	wochenende := &store.AutoReply{Weekdays: 1 | 1<<6, TZ: berlin}
	mittag := &store.AutoReply{TimeFrom: "12:00", TimeTo: "14:00", TZ: berlin}
	cases := []struct {
		r    *store.AutoReply
		when string
		want bool
	}{
		{urlaub, "2027-06-30 23:59", false},
		{urlaub, "2027-07-01 00:00", true},
		{urlaub, "2027-07-14 23:59", true},
		{urlaub, "2027-07-15 00:00", false},
		{feierabend, "2027-07-02 19:00", true},  // Freitagabend
		{feierabend, "2027-07-03 07:59", true},  // Samstagmorgen gehört noch zu Freitag
		{feierabend, "2027-07-03 09:00", false}, // Samstag tagsüber
		{feierabend, "2027-07-05 07:00", false}, // Montagmorgen: Sonntag ist nicht angehakt
		{feierabend, "2027-07-06 12:00", false}, // Dienstag mittags
		{feierabend, "2027-07-06 18:00", true},
		{wochenende, "2027-07-03 12:00", true},
		{wochenende, "2027-07-05 12:00", false},
		{mittag, "2027-07-06 13:00", true},
		{mittag, "2027-07-06 14:00", false},
	}
	for _, c := range cases {
		if got := autoActive(c.r, at(c.when)); got != c.want {
			t.Errorf("%+v um %s: %v, erwartet %v", *c.r, c.when, got, c.want)
		}
	}
	r := &store.AutoReply{Start: "2027-07-01T00:00", End: "2027-07-15T00:00"}
	m := &store.Message{FromName: "Gerda Gast", Subject: "Zimmer"}
	if got := autoFill("Hallo {{gast}}, bis {{bis}} ({{betreff}})", r, m); got != "Hallo Gerda Gast, bis 14.07.2027 (Zimmer)" {
		t.Errorf("Platzhalter: %q", got)
	}
}

func TestNoAutoReplyHeaders(t *testing.T) {
	for h, want := range map[string]bool{
		"":                                    false,
		"Auto-Submitted: no":                  false,
		"Auto-Submitted: auto-replied":        true,
		"Precedence: bulk":                    true,
		"List-Unsubscribe: <mailto:x@y.de>":   true,
		"X-Auto-Response-Suppress: OOF, DR":   true,
		"Return-Path: <>":                     true,
		"Return-Path: <gerda@example.org>":    false,
		"Feedback-ID: 123:newsletter:esp":     true,
		"X-Auto-Response-Suppress: RN, NRN":   false,
		"Precedence: first-class":             false,
		"List-Id: Hoteliers <list.example>":   true,
		"X-Autoreply: yes":                    true,
		"Content-Language: de":                false,
		"Auto-Submitted: auto-generated":      true,
		"Precedence: junk":                    true,
		"Precedence: list":                    true,
		"X-Loop: hotel@example.org":           true,
		"X-Auto-Response-Suppress: All":       true,
		"X-Auto-Response-Suppress: AutoReply": true,
	} {
		k, v, _ := strings.Cut(h, ": ")
		got := imapx.NoAutoReply(func(key string) string {
			if strings.EqualFold(key, k) {
				return v
			}
			return ""
		})
		if got != want {
			t.Errorf("%q: %v, erwartet %v", h, got, want)
		}
	}
}

func TestAutoReplies(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.st.SaveIdentity(ctx, &store.Identity{AccountID: e.accID, Name: "Hotel Seeblick", Email: "info@hotel-test.de", IsDefault: true}); err != nil {
		t.Fatal(err)
	}
	anna := e.client(t)
	anna.loginAs("anna")
	loc := autoLoc("Europe/Berlin")
	now := time.Now().In(loc)
	start := now.AddDate(0, 0, -1).Format(autoDateLayout)
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 6).Format(autoDateLayout)
	body := func(id int64, enabled bool, start, end, text string) string {
		return fmt.Sprintf(`{"id":%d,"accountId":%d,"name":"Urlaub","enabled":%v,"start":%q,"end":%q,"tz":"Europe/Berlin","subject":"","body":%q,"intervalDays":4}`,
			id, e.accID, enabled, start, end, text)
	}
	for _, bad := range []string{body(0, true, end, start, "x"), body(0, true, start, end, " "), body(0, true, "morgen", end, "x")} {
		if code := anna.json("POST", "/api/autoreplies", bad, nil); code != 400 {
			t.Errorf("ungültige automatische Antwort angenommen: %d %s", code, bad)
		}
	}
	var saved struct {
		ID     int64 `json:"id"`
		Active bool  `json:"active"`
	}
	if code := anna.json("POST", "/api/autoreplies", body(0, true, start, end, "Hallo {{gast}},\nwir sind bis {{bis}} im Urlaub."), &saved); code != 200 || !saved.Active {
		t.Fatalf("Speichern: %d %+v", code, saved)
	}

	// Mitarbeiter ohne Administratorrechte dürfen Firmenpostfächer nicht ändern
	e.addUser(t, "max", "Max", "user")
	max := e.client(t)
	max.loginAs("max")
	if code := max.json("POST", "/api/autoreplies", body(saved.ID, false, start, end, "x"), nil); code != 403 {
		t.Fatalf("Mitarbeiter durfte automatische Antwort ändern: %d", code)
	}
	var st struct {
		Active  *struct{ Name string } `json:"active"`
		CanEdit bool                   `json:"canEdit"`
	}
	max.json("GET", fmt.Sprintf("/api/accounts/%d/autoreply", e.accID), "", &st)
	if st.Active == nil || st.Active.Name != "Urlaub" || st.CanEdit {
		t.Fatalf("Status für Mitarbeiter: %+v", st)
	}

	before := len(e.sink.Mail)
	testutil.Append(t, e.admin, "INBOX", guestMail("auto1", "Zimmer im August", "Haben Sie im August ein Zimmer frei?"))
	testutil.Append(t, e.admin, "INBOX", "From: Newsletter <news@hotelfach.de>\r\nTo: info@hotel-test.de\r\nSubject: Neuigkeiten\r\nList-Unsubscribe: <mailto:off@hotelfach.de>\r\nMessage-ID: <n1@hotelfach.de>\r\nDate: "+
		time.Now().Format(time.RFC1123Z)+"\r\n\r\nText\r\n")
	testutil.Append(t, e.admin, "INBOX", "From: System <noreply@shop.example>\r\nTo: info@hotel-test.de\r\nSubject: Bestellung\r\nMessage-ID: <n2@shop.example>\r\nDate: "+
		time.Now().Format(time.RFC1123Z)+"\r\n\r\nText\r\n")
	testutil.Append(t, e.admin, "INBOX", "From: Tom <tom@example.org>\r\nTo: liste@verein.example\r\nSubject: Rundmail\r\nMessage-ID: <n3@example.org>\r\nDate: "+
		time.Now().Format(time.RFC1123Z)+"\r\n\r\nText\r\n")
	testutil.Append(t, e.admin, "INBOX", "From: Kollege <info@hotel-test.de>\r\nTo: info@hotel-test.de\r\nSubject: Notiz\r\nMessage-ID: <n4@hotel-test.de>\r\nDate: "+
		time.Now().Format(time.RFC1123Z)+"\r\n\r\nText\r\n")
	e.resync(t)
	e.srv.auto.wg.Wait()
	if got := len(e.sink.Mail) - before; got != 1 {
		t.Fatalf("%d automatische Antworten verschickt, erwartet 1 (nur an den Gast)", got)
	}
	last := e.sink.Last()
	raw := string(last.Data)
	if len(last.To) != 1 || last.To[0] != "gerda@example.org" {
		t.Fatalf("Empfänger: %v", last.To)
	}
	for _, want := range []string{"Auto-Submitted: auto-replied", "In-Reply-To: <auto1@example.org>", "Automatische Antwort: Zimmer im August",
		"Hallo Gerda Gast", "bis " + time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 5).Format("02.01.2006"), "Hotel Seeblick"} {
		if !strings.Contains(raw, want) {
			t.Errorf("automatische Antwort: %q fehlt\n%s", want, raw)
		}
	}
	// Kopie in „Gesendet“
	if n := len(messagesIn(t, e, "Gesendet")); n == 0 {
		e.resync(t)
		if len(messagesIn(t, e, "Gesendet")) == 0 {
			t.Error("keine Kopie in Gesendet")
		}
	}

	// Derselbe Gast schreibt noch einmal: keine zweite automatische Antwort
	testutil.Append(t, e.admin, "INBOX", guestMail("auto2", "Nachtrag", "Und mit Hund?"))
	e.resync(t)
	e.srv.auto.wg.Wait()
	if got := len(e.sink.Mail) - before; got != 1 {
		t.Fatalf("zweite automatische Antwort an denselben Absender: %d", got)
	}

	// Ausgeschaltet: keine Antwort mehr
	if code := anna.json("POST", "/api/autoreplies", body(saved.ID, false, start, end, "Hallo {{gast}},\nwir sind bis {{bis}} im Urlaub."), nil); code != 200 {
		t.Fatalf("Ausschalten: %d", code)
	}
	testutil.Append(t, e.admin, "INBOX", strings.Replace(guestMail("auto3", "Frage", "Hallo"), "gerda@example.org", "hans@example.org", 1))
	e.resync(t)
	e.srv.auto.wg.Wait()
	if got := len(e.sink.Mail) - before; got != 1 {
		t.Fatalf("Antwort trotz ausgeschalteter automatischer Antwort: %d", got)
	}

	var list struct {
		Replies []store.AutoReply `json:"replies"`
	}
	anna.json("GET", "/api/autoreplies", "", &list)
	if len(list.Replies) != 1 || list.Replies[0].Sent != 1 {
		t.Fatalf("Liste: %+v", list.Replies)
	}
	// Formatierter Text aus dem Editor: Werte des Absenders werden maskiert, Skripte entfernt
	var fmtd struct{ ID int64 }
	htmlBody := `{"accountId":%d,"name":"Feierabend","enabled":true,"tz":"Europe/Berlin","body":"","bodyHtml":%q,"intervalDays":1}`
	if code := anna.json("POST", "/api/autoreplies", fmt.Sprintf(htmlBody, e.accID,
		`<div>Hallo <b>{{gast}}</b>,</div><div><span style="color:#c00000">wir melden uns morgen.</span></div><script>alert(1)</script>`), &fmtd); code != 200 {
		t.Fatalf("Speichern mit Editor-Text: %d", code)
	}
	testutil.Append(t, e.admin, "INBOX", strings.Replace(strings.Replace(guestMail("auto4", "Frage", "Hallo"),
		"gerda@example.org", "eva@example.org", 1), "Gerda Gast", `"Eva <b>Boese</b>"`, 1))
	e.resync(t)
	e.srv.auto.wg.Wait()
	if got := len(e.sink.Mail) - before; got != 2 {
		t.Fatalf("Antwort mit Editor-Text: %d Mails", got)
	}
	raw = string(e.sink.Last().Data)
	for _, want := range []string{"<b>", "color", "wir melden uns morgen", "&lt;b&gt;Boese"} {
		if !strings.Contains(raw, want) {
			t.Errorf("formatierte Antwort: %q fehlt\n%s", want, raw)
		}
	}
	for _, bad := range []string{"<script", "alert(1)"} {
		if strings.Contains(raw, bad) {
			t.Errorf("formatierte Antwort enthält %q\n%s", bad, raw)
		}
	}
	anna.json("DELETE", fmt.Sprintf("/api/autoreplies/%d", fmtd.ID), "", nil)

	if code := anna.json("DELETE", fmt.Sprintf("/api/autoreplies/%d", saved.ID), "", nil); code != 200 {
		t.Fatalf("Löschen: %d", code)
	}
}
