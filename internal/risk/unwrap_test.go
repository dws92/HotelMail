package risk

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
)

func TestUnwrapURL(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	cases := []struct{ in, wantHost string }{
		{"https://eu-central-1.protection.sophos.com?d=heidejaeger.de&u=" + url.QueryEscape(b64("https://heidejaeger.de/signatur/logo.png")) + "&i=x&t=y&h=z", "heidejaeger.de"},
		{"https://us-west-2.protection.sophos.com?d=h-g-k.de&u=" + b64("https://www.h-g-k.de/") + "&p=m", "www.h-g-k.de"},
		{"https://eu-central-1.protection.sophos.com?d=h-g-k.de&u=kaputt!!", "h-g-k.de"}, // nur Domain bekannt
		{"https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fwww.booking.com%2Fhotel&data=05", "www.booking.com"},
		{"https://urldefense.com/v3/__https://www.lieferant.de/angebot?id=5__;!!ABC!xyz$", "www.lieferant.de"},
		{"https://urldefense.proofpoint.com/v2/url?u=https-3A__www.lieferant.de_pfad&d=DwMF", "www.lieferant.de"},
		{"https://linkprotect.cudasvc.com/url?a=https%3a%2f%2fwww.metro.de%2f&c=E,1", "www.metro.de"},
		{"https://protect-eu.mimecast.com/s/AbC?domain=hotel.de", "hotel.de"},
		// doppelt verpackt: Safe Links um Sophos
		{"https://eur01.safelinks.protection.outlook.com/?url=" + url.QueryEscape("https://eu-central-1.protection.sophos.com?d=x.de&u="+b64("https://x.de/a")), "x.de"},
	}
	for _, c := range cases {
		u, _ := url.Parse(c.in)
		got, ok := unwrapURL(u)
		if !ok || got.Hostname() != c.wantHost {
			t.Errorf("%s\n  -> %v %v, erwartet %s", c.in, got, ok, c.wantHost)
		}
	}
	// keine Schutzdienste – oder nur ähnlich aussehende Domains: unverändert
	for _, in := range []string{
		"https://www.booking.com/x?url=https://evil.example",
		"https://protection.sophos.com.evil.example/?u=" + b64("https://booking.com"),
		"https://evilprotection.sophos.com.example/?u=" + b64("https://booking.com"),
		"https://urldefense.com.evil.example/v3/__https://booking.com__;",
	} {
		u, _ := url.Parse(in)
		if got, ok := unwrapURL(u); ok || got.String() != in {
			t.Errorf("%s darf nicht entpackt werden: %v", in, got)
		}
	}
	// nur http(s)-Ziele
	u, _ := url.Parse("https://eu-central-1.protection.sophos.com?u=" + b64("javascript:alert(1)"))
	if _, ok := unwrapURL(u); ok {
		t.Error("javascript:-Ziel darf nicht als entpackt gelten")
	}
}

func TestSophosLinksNoFalseAlarm(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	wrap := func(target string) string {
		return "https://eu-central-1.protection.sophos.com?d=h-g-k.de&u=" + url.QueryEscape(b64(target)) + "&i=1&t=2&h=3"
	}
	// zitierte Antwort mit umgeschriebenen Links auf die eigenen Domains
	html := `<p>Bestellung</p><a href="` + wrap("https://heidejaeger.de/") + `">heidejaeger.de</a> ` +
		`<a href="` + wrap("https://www.h-g-k.de/kontakt") + `">www.h-g-k.de</a>`
	r := Analyze(Input{FromName: "Verena Schrader", FromAddr: "v.schrader@h-g-k.de", Subject: "Bestellung Tiefkühlschrank", HTML: html, Text: "Bestellung"})
	for _, x := range r.Reasons {
		if strings.Contains(x, "führt aber") {
			t.Errorf("Fehlalarm bei Sophos-Links: %s", x)
		}
	}
	// versteckte Phishing-Adresse hinter dem Schutzdienst wird erkannt
	html = `<a href="` + wrap("https://booking-login.example/konto") + `">www.booking.com</a>`
	r = Analyze(Input{FromName: "Booking", FromAddr: "x@h-g-k.de", HTML: html, Text: "x"})
	found := false
	for _, x := range r.Reasons {
		if strings.Contains(x, "booking-login.example") {
			found = true
		}
	}
	if !found {
		t.Errorf("verstecktes Ziel nicht erkannt: %v", r.Reasons)
	}
}
