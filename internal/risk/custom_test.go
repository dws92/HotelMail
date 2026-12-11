package risk

import (
	"strings"
	"testing"
)

func TestCustomBrands(t *testing.T) {
	t.Cleanup(func() { SetCustom(nil) })
	fake := Input{FromName: "Muster PMS Support", FromAddr: "support@muster-pms-hilfe.com", Subject: "Ihr Zugang läuft ab"}
	if r := Analyze(fake); r.Phish >= Suspicious {
		t.Fatalf("ohne Eintrag schon gewarnt: %+v", r)
	}
	c, err := CleanBrand(Brand{Name: "Muster PMS", Keywords: []string{"Muster Support"}, Domains: []string{"https://www.muster-pms.de/login", "info@muster.cloud"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.Domains, ",") != "muster-pms.de,muster.cloud" {
		t.Fatalf("Domains nicht bereinigt: %v", c.Domains)
	}
	SetCustom([]Brand{c})
	r := Analyze(fake)
	if r.Phish < Suspicious || !strings.Contains(strings.Join(r.Reasons, " "), "Muster PMS") {
		t.Fatalf("gefälschter Absender nicht erkannt: %+v", r)
	}
	// Name und weitere Namen zählen beide – auch bei einer ganz fremden Domain
	for _, name := range []string{"Muster PMS", "Ihr Muster Support"} {
		if r := Analyze(Input{FromName: name, FromAddr: "info@zahlungsdienst.com"}); r.Phish < Suspicious {
			t.Fatalf("%q mit fremder Domain nicht erkannt: %+v", name, r)
		}
	}
	for _, ok := range []string{"noreply@muster-pms.de", "x@mail.muster.cloud"} {
		if r := Analyze(Input{FromName: "Muster PMS", FromAddr: ok}); r.Phish >= Suspicious {
			t.Fatalf("echter Absender %s gewarnt: %+v", ok, r)
		}
	}
	// Nachgemachte Domain ohne Namen im Absender
	if r := Analyze(Input{FromName: "Support", FromAddr: "a@muster-pms.de-konto.net"}); r.Phish < Suspicious {
		t.Fatalf("nachgemachte Domain nicht erkannt: %+v", r)
	}
	// Ohne Eintrag wieder unauffällig
	SetCustom(nil)
	if r := Analyze(fake); r.Phish >= Suspicious {
		t.Fatalf("Liste nicht zurückgesetzt: %+v", r)
	}
}

func TestCustomExtendsBuiltin(t *testing.T) {
	t.Cleanup(func() { SetCustom(nil) })
	in := Input{FromName: "Booking.com Partner", FromAddr: "news@booking-partnerhub.example"}
	if r := Analyze(in); r.Phish < Suspicious {
		t.Fatalf("vorher keine Warnung: %+v", r)
	}
	c, err := CleanBrand(Brand{Name: "booking.com", Domains: []string{"booking-partnerhub.example"}})
	if err != nil {
		t.Fatal(err)
	}
	SetCustom([]Brand{c})
	if r := Analyze(in); r.Phish >= Suspicious {
		t.Fatalf("zusätzliche echte Domain nicht übernommen: %+v", r)
	}
	// echte Booking-Domain gilt weiter, gefälschte wird weiter erkannt
	if r := Analyze(Input{FromName: "Booking.com", FromAddr: "x@booking.com"}); r.Phish >= Suspicious {
		t.Fatalf("booking.com gewarnt: %+v", r)
	}
	if r := Analyze(Input{FromName: "Booking.com", FromAddr: "x@b00king.com"}); r.Phish < Suspicious {
		t.Fatalf("Fälschung nicht mehr erkannt: %+v", r)
	}
	if len(Builtin()) != len(builtin) || len(builtin[0].domains) != 2 {
		t.Fatal("eingebaute Liste verändert")
	}
}

func TestCleanBrand(t *testing.T) {
	for _, bad := range []Brand{
		{Name: "", Domains: []string{"a.de"}},
		{Name: "Firma", Domains: nil},
		{Name: "Firma", Domains: []string{"localhost"}},
		{Name: "Firma", Domains: []string{"1.2.3.4"}},
		{Name: "Firma", Domains: []string{"evil .de"}},
		{Name: "Firma", Domains: []string{"a_b.de"}},
		{Name: "Firma", Keywords: []string{"ab"}, Domains: []string{"a.de"}},
		{Name: "AB", Domains: []string{"a.de"}},
		{Name: strings.Repeat("x", 61), Domains: []string{"a.de"}},
	} {
		if _, err := CleanBrand(bad); err == nil {
			t.Errorf("angenommen: %+v", bad)
		}
	}
	c, err := CleanBrand(Brand{Name: "  Bäckerei   Müller ", Keywords: []string{" Müller Backwaren ", "", "müller backwaren"}, Domains: []string{"Müller-Backwaren.DE"}})
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "Bäckerei Müller" || len(c.Keywords) != 1 || c.Domains[0] != "xn--mller-backwaren-zvb.de" {
		t.Fatalf("%+v", c)
	}
	SetCustom([]Brand{c})
	t.Cleanup(func() { SetCustom(nil) })
	if r := Analyze(Input{FromName: "Müller Backwaren", FromAddr: "rechnung@xn--mller-backwaren-zvb.de"}); r.Phish >= Suspicious {
		t.Fatalf("Umlaut-Domain nicht erkannt: %+v", r)
	}
	if r := Analyze(Input{FromName: "Müller Backwaren", FromAddr: "rechnung@zahlung-info.com"}); r.Phish < Suspicious {
		t.Fatalf("fremde Domain nicht erkannt: %+v", r)
	}
}
