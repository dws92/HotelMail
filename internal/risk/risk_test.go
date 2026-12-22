package risk

import (
	"strings"
	"testing"
)

func TestPhishingCases(t *testing.T) {
	cases := []struct {
		name     string
		in       Input
		minPhish int
		maxPhish int
		minSpam  int
		reason   string // Teil eines erwarteten Grundes
	}{
		{"Booking-Phishing an Hotels", Input{
			FromName: "Booking.com", FromAddr: "service@booking-guest-verify.com",
			Subject: "Dringend: Reservierung 4711",
			Text:    "Die Kreditkarte des Gastes ist ungültig. Bestätigen Sie Ihre Zahlungsdaten innerhalb von 24 Stunden, sonst wird die Reservierung storniert.",
			HTML:    `<p>Bitte hier anmelden: <a href="http://booking-guest-verify.com/login">https://admin.booking.com/hotel</a></p>`,
		}, 60, 100, 0, "Der Name nennt „Booking.com“"},
		{"echte Booking-Mail", Input{
			FromName: "Booking.com", FromAddr: "noreply@mailer.booking.com",
			Subject: "Neue Buchung", Text: "Bitte bestätigen Sie die Buchung im Extranet.",
			HTML: `<a href="https://admin.booking.com/x">admin.booking.com</a>`,
			H:    Headers{AuthResults: "mx.hotel.de; spf=pass smtp.mailfrom=booking.com; dkim=pass header.d=booking.com; dmarc=pass"},
		}, 0, Suspicious - 1, 0, ""},
		{"normale Gastanfrage", Input{
			FromName: "Sarah Klein", FromAddr: "sarah.klein@gmail.com", Subject: "Tischreservierung Samstag",
			Text: "Hallo, ich würde gerne für Samstag um 19 Uhr einen Tisch für 6 Personen reservieren.",
		}, 0, 0, 0, ""},
		{"Beschwerde-Masche mit Video-Link", Input{
			FromName: "Daniel R", FromAddr: "info@dalianwuzhou.com", Subject: "Diebstahl im Hotelzimmer",
			Text: "Ich war vom 5. bis 8. Dezember Gast in Ihrem Hotel. Als ich zurückkam, war es verschwunden. " +
				"Meine Actionkamera hat aufgezeichnet, wie eine Mitarbeiterin das Telefon nahm. Den Clip können Sie hier ansehen: Video herunterladen. " +
				"Ich beabsichtige, sie bei der Polizei anzuzeigen.",
			HTML: `<p>Den Clip können Sie hier ansehen: <a href="https://clip-share.pages.dev/v/8812">Video herunterladen.</a></p>`,
		}, Likely, 100, 0, "angeblichen Beweisen"},
		{"Beschwerde-Masche, Video auf Absender-Domain", Input{
			FromName: "Karlos S", FromAddr: "info@huamum.com", Subject: "Vorfall in Ihrem Hotel",
			Text: "Als ich zurückkam, war es nicht mehr da. Meine Actionkamera zeichnet bei Bewegungserkennung auf. " +
				"Eine Mitarbeiterin nahm das Telefon und steckte es in die Tasche ihrer Schürze. Den Clip können Sie hier ansehen: Video herunterladen. " +
				"Bitte nennen Sie mir den Namen der Person. Ich möchte den Vorfall der Polizei melden und bitte Sie, den Wert zu erstatten.",
			HTML: `<p>Den Clip können Sie hier ansehen: <a href="https://huamum.com/clip/77">Video herunterladen.</a></p>`,
		}, Likely, 100, 0, "huamum.com"},
		{"Kakerlaken-Masche, Link im Text", Input{
			FromName: "Anna", FromAddr: "anna.m@gmail.com", Subject: "Beschwerde",
			Text: "In unserem Zimmer waren Kakerlaken! Die Fotos sind im Anhang: https://drive.google.com/file/d/abc/view",
		}, Suspicious, 100, 0, "spricht von einem Anhang"},
		{"echte Beschwerde ohne Link", Input{
			FromName: "Peter Lang", FromAddr: "p.lang@web.de", Subject: "Beschwerde",
			Text: "Leider war in unserem Zimmer Schimmel im Bad. Wir bitten um eine Rückmeldung.",
		}, 0, 0, 0, ""},
		{"Gast schickt Fotos ohne Beschwerde", Input{
			FromName: "Julia", FromAddr: "julia@gmail.com", Subject: "Fotos von der Hochzeit",
			Text: "Hier die Fotos ansehen: https://www.dropbox.com/sh/xyz",
		}, 0, 0, 0, ""},
		{"Tippfehler-Domain", Input{FromName: "Service", FromAddr: "info@b00king.com"}, 45, 100, 0, "vertauschten Zeichen"},
		{"Domain mit Zusatz", Input{FromName: "Partner", FromAddr: "a@booking.com-extranet.ru"}, 45, 100, 0, "gibt sich als"},
		{"Adresse im Namen", Input{FromName: "service@paypal.de", FromAddr: "x@mailer-abc.ru"}, 40, 100, 0, "Im Absendernamen steht"},
		{"Programm im Anhang", Input{FromName: "Buchhaltung", FromAddr: "b@firma.de", Attachments: []string{"Rechnung.pdf.exe"}}, 60, 100, 0, "doppelte Dateiendung"},
		{"HTML-Anhang", Input{FromName: "Bank", FromAddr: "b@firma.de", Attachments: []string{"login.html"}}, 30, 100, 0, "Webseite"},
		{"DMARC fehlgeschlagen", Input{FromName: "Lieferant", FromAddr: "info@lieferant.de", H: Headers{AuthResults: "mx; spf=fail; dmarc=fail (p=reject)"}}, 35, 100, 0, "DMARC"},
		{"Antwort an Freemail bei Marke", Input{FromName: "PayPal", FromAddr: "service@paypal.de", H: Headers{ReplyTo: "PayPal <paypal.support@gmail.com>"}}, 25, 100, 0, "Antworten gehen"},
		{"Link-Text täuscht", Input{FromName: "Info", FromAddr: "info@shop.de", HTML: `<a href="https://evil.example/x">www.sparkasse.de</a>`}, 30, 100, 0, "zeigt „sparkasse.de“"},
		{"IP-Link", Input{FromName: "Info", FromAddr: "info@shop.de", Text: "Login: http://185.12.3.4/login"}, 20, 100, 0, "IP-Adresse"},
		{"Newsletter mit Klickzähler", Input{FromName: "Hotelfach", FromAddr: "news@hotelfach.de",
			HTML: `<a href="https://hotelfach.us1.list-manage.com/track/click?u=1">www.hotelfach.de</a>`}, 0, 0, 0, ""},
		{"Spamfilter des Servers", Input{FromName: "Shop", FromAddr: "a@b.de", H: Headers{SpamStatus: "Yes, score=7.4 required=5.0 tests=..."}}, 0, 0, 60, "Spamfilter"},
		{"X-Spam-Flag", Input{FromName: "Shop", FromAddr: "a@b.de", H: Headers{SpamFlag: "YES"}}, 0, 0, 60, "Spamfilter"},
		{"Spamfilter unauffällig", Input{FromName: "Shop", FromAddr: "a@b.de", H: Headers{SpamStatus: "No, score=0.3 required=5.0"}}, 0, 0, 0, ""},
		{"Spam-Text", Input{FromName: "Gewinn", FromAddr: "a@b.de", Subject: "SIE HABEN GEWONNEN!!!", Text: "Sie haben gewonnen! Casino Bonus, 100% kostenlos"}, 0, 0, 45, "Spam-Formulierungen"},
	}
	for _, c := range cases {
		r := Analyze(c.in)
		if r.Phish < c.minPhish || r.Phish > c.maxPhish || r.Spam < c.minSpam {
			t.Errorf("%s: phish=%d spam=%d (erwartet phish %d–%d, spam ≥%d)\n  %v", c.name, r.Phish, r.Spam, c.minPhish, c.maxPhish, c.minSpam, r.Reasons)
			continue
		}
		if c.reason != "" && !strings.Contains(strings.Join(r.Reasons, "\n"), c.reason) {
			t.Errorf("%s: Grund %q fehlt: %v", c.name, c.reason, r.Reasons)
		}
		if c.maxPhish == 0 && c.minSpam == 0 && len(r.Reasons) > 0 {
			t.Errorf("%s: unauffällige Mail mit Gründen: %v", c.name, r.Reasons)
		}
	}
}

func TestReceivedSPFAndPunycode(t *testing.T) {
	r := Analyze(Input{FromName: "x", FromAddr: "a@firma.de", H: Headers{ReceivedSPF: "Fail (mailfrom) identity=mailfrom; client-ip=1.2.3.4"}})
	if r.Phish < 20 {
		t.Fatalf("Received-SPF fail: %+v", r)
	}
	r = Analyze(Input{FromName: "x", FromAddr: "a@xn--bookng-9ta.com"})
	if r.Phish < 20 {
		t.Fatalf("Punycode: %+v", r)
	}
}

func TestLookalikeNoFalseAlarms(t *testing.T) {
	for _, d := range []string{"hotel-seeblick.de", "getraenke-mayer.de", "mail.booking.com", "booking.com", "hotelbuchung.de",
		"pineapple.de", "gmail.com", "web.de", "expediapartnercentral.com", "storage.googleapis.com", "dhl-paket.example", "lester.com"} {
		if b, why := lookalike(d); b != nil {
			t.Errorf("%s fälschlich als Nachahmung von %s erkannt (%s)", d, b.label, why)
		}
	}
	for _, d := range []string{"bookimg.com", "paypa1.com", "amaz0n.de", "secure-paypal.net", "expedia-partner.info", "airbnb.com.verify.ru", "trlvago.com"} {
		if b, _ := lookalike(d); b == nil {
			t.Errorf("%s nicht als Nachahmung erkannt", d)
		}
	}
}

func FuzzAnalyze(f *testing.F) {
	f.Add("Booking.com", "a@b.de", "<a href='http://x'>y</a>", "Betreff")
	f.Fuzz(func(t *testing.T, name, addr, html, subj string) {
		r := Analyze(Input{FromName: name, FromAddr: addr, HTML: html, Subject: subj, Text: html})
		if r.Phish < 0 || r.Phish > 100 || r.Spam < 0 || r.Spam > 100 {
			t.Fatal(r)
		}
	})
}
