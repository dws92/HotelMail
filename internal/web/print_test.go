package web

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"hotelmail/internal/testutil"
)

func printMailRaw(from, id, inReplyTo, subject, ctype, body string, at time.Time) string {
	h := "From: " + from + "\r\nTo: info@hotel-test.de\r\nSubject: " + subject + "\r\nDate: " + at.Format(time.RFC1123Z) +
		"\r\nMessage-ID: <" + id + "@example.org>\r\n"
	if inReplyTo != "" {
		h += "In-Reply-To: <" + inReplyTo + "@example.org>\r\nReferences: <" + inReplyTo + "@example.org>\r\n"
	}
	return h + "MIME-Version: 1.0\r\nContent-Type: " + ctype + "; charset=utf-8\r\n\r\n" + body + "\r\n"
}

func TestPrint(t *testing.T) {
	e := newEnv(t)
	base := time.Now().Add(-3 * time.Hour)
	testutil.Append(t, e.admin, "INBOX", printMailRaw("Gerda Gast <gerda@example.org>", "p1", "", "Zimmer im Mai", "text/plain",
		"Haben Sie vom 3. bis 5. Mai ein Doppelzimmer frei?", base))
	testutil.Append(t, e.admin, "INBOX", printMailRaw("Hotel <info@hotel-test.de>", "p2", "p1", "AW: Zimmer im Mai", "text/html",
		`<p>Ja, gerne – das Zimmer ist frei.</p><div class="gmail_quote"><div class="gmail_attr">Am 1. Mai schrieb Gerda:</div>`+
			`<blockquote type="cite">Haben Sie vom 3. bis 5. Mai ein Doppelzimmer frei?</blockquote></div><script>alert(1)</script>`, base.Add(time.Hour)))
	testutil.Append(t, e.admin, "INBOX", printMailRaw("Gerda Gast <gerda@example.org>", "p3", "p2", "Re: AW: Zimmer im Mai", "text/plain",
		"Super, dann buche ich verbindlich.\r\n\r\nAm 1. Mai um 10:00 schrieb Hotel:\r\n> Ja, gerne – das Zimmer ist frei.", base.Add(2*time.Hour)))
	e.resync(t)

	ids := map[string]int64{}
	for _, m := range messagesIn(t, e, "INBOX") {
		ids[m.Subject] = m.ID
	}
	anna := e.client(t)
	anna.loginAs("anna")
	last := strconv.FormatInt(ids["Re: AW: Zimmer im Mai"], 10)

	res, body := anna.do("GET", "/api/messages/"+last+"/drucken?umfang=mail&tz=Europe/Berlin", "", false)
	if res.StatusCode != 200 {
		t.Fatalf("Drucken: %d %s", res.StatusCode, body)
	}
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'sha256-") || strings.Contains(csp, "unsafe-inline' 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("CSP: %s", csp)
	}
	for _, want := range []string{"Super, dann buche ich verbindlich.", "Zitierter Verlauf ausgeblendet", "Gerda Gast &lt;gerda@example.org&gt;", "Uhr", printScript} {
		if !strings.Contains(body, want) {
			t.Errorf("nur diese Mail: %q fehlt", want)
		}
	}
	if strings.Contains(body, "Ja, gerne") {
		t.Error("nur diese Mail: zitierter Verlauf mitgedruckt")
	}

	_, body = anna.do("GET", "/api/messages/"+last+"/drucken?umfang=verlauf", "", false)
	i3, i2, i1 := strings.Index(body, "Super, dann buche"), strings.Index(body, "Ja, gerne"), strings.Index(body, "Haben Sie vom 3.")
	if i3 < 0 || i2 < 0 || i1 < 0 || !(i3 < i2 && i2 < i1) {
		t.Fatalf("Verlauf nicht vollständig oder falsch sortiert: %d %d %d\n%s", i3, i2, i1, body)
	}
	if strings.Count(body, "Ja, gerne") != 1 || strings.Count(body, "Haben Sie vom 3.") != 1 {
		t.Error("Verlauf: zitierte Teile doppelt gedruckt")
	}
	if strings.Contains(body, "alert(1)") {
		t.Error("Skript aus der Mail im Ausdruck")
	}
	if !strings.Contains(body, "Verlauf: 3 Mails") {
		t.Error("Anzahl im Verlauf fehlt")
	}

	// Ohne Zugriff kein Ausdruck
	if code := anna.json("GET", "/api/messages/999999/drucken", "", nil); code != 404 {
		t.Fatalf("fremde Mail: %d", code)
	}
}
