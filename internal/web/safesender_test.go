package web

import (
	"testing"
	"time"

	"hotelmail/internal/testutil"
)

func spamMail(from, id, subject, extra string) string {
	return "From: " + from + "\r\nTo: info@hotel-test.de\r\nSubject: " + subject + "\r\nDate: " + time.Now().Format(time.RFC1123Z) +
		"\r\nMessage-ID: <" + id + "@example.org>\r\nX-Spam-Flag: YES\r\n" + extra +
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nIhre Bestellung ist unterwegs.\r\n"
}

func TestSafeSenderNoSpam(t *testing.T) {
	e := newEnv(t)
	testutil.Append(t, e.admin, "INBOX", spamMail("Getränke Mayer <rechnung@getraenke-mayer.de>", "s1", "Rechnung 1", ""))
	testutil.Append(t, e.admin, "INBOX", spamMail("Fremd <x@anderer-shop.de>", "s2", "Angebot", ""))
	e.resync(t)
	spamOf := func(subject string) int {
		for _, m := range messagesIn(t, e, "INBOX") {
			if m.Subject == subject {
				return m.Spam
			}
		}
		t.Fatalf("%s nicht gefunden", subject)
		return 0
	}
	if spamOf("Rechnung 1") < 35 {
		t.Fatalf("Ausgangslage: Spam-Markierung des Servers nicht übernommen: %d", spamOf("Rechnung 1"))
	}

	anna := e.client(t)
	anna.loginAs("anna")
	if code := anna.json("POST", "/api/safesenders", `{"pattern":"@gmail.com"}`, nil); code != 400 {
		t.Fatalf("Freemail-Domain als sicher angenommen: %d", code)
	}
	if code := anna.json("POST", "/api/safesenders", `{"pattern":"@getraenke-mayer.de"}`, nil); code != 200 {
		t.Fatalf("sicherer Absender: %d", code)
	}
	if s := spamOf("Rechnung 1"); s != 0 {
		t.Fatalf("vorhandene Mail weiter als Spam markiert: %d", s)
	}
	if spamOf("Angebot") < 35 {
		t.Fatal("andere Absender nicht mehr als Spam erkannt")
	}

	// Neue Mails des Absenders: schon beim Abruf kein Spam – Phishing-Verdacht bleibt
	testutil.Append(t, e.admin, "INBOX", spamMail("Getränke Mayer <rechnung@getraenke-mayer.de>", "s3", "Rechnung 2", ""))
	testutil.Append(t, e.admin, "INBOX", spamMail("Getränke Mayer <rechnung@getraenke-mayer.de>", "s4", "Konto gesperrt",
		"Authentication-Results: mx; spf=fail; dmarc=fail (p=reject)\r\n"))
	e.resync(t)
	if s := spamOf("Rechnung 2"); s != 0 {
		t.Fatalf("neue Mail des sicheren Absenders als Spam markiert: %d", s)
	}
	var phish int
	for _, m := range messagesIn(t, e, "INBOX") {
		if m.Subject == "Konto gesperrt" {
			phish = m.Phish
			if m.Spam == 0 {
				t.Error("gefälschte Mail (DMARC fehlgeschlagen) durch die Liste entschärft")
			}
		}
	}
	if phish < 35 {
		t.Fatalf("Phishing-Verdacht verloren: %d", phish)
	}
}
