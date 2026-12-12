package smtpx

import (
	"net/mail"
	"strings"
	"testing"
)

func TestBuildWithSignatureImage(t *testing.T) {
	logo := "iVBORw0KGgoAAAANSUhEUgAAAAoAAAAKCAYAAACNMs+9AAAAFklEQVR42mNk+M9Qz0AEYBxVSF+FAAhKDveksOjmAAAAAElFTkSuQmCC"
	d := &Draft{
		From:          &mail.Address{Name: "Hotel Seeblick", Address: "info@seeblick.de"},
		To:            []*mail.Address{{Address: "gast@example.org"}},
		Subject:       "Grüße aus dem Hotel",
		Body:          "Hallo!",
		SignatureHTML: `<p><b>Hotel Seeblick</b></p><img src="data:image/png;base64,` + logo + `"><img src="data:image/png;base64,` + logo + `">`,
	}
	raw, _, err := Build(d)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{"multipart/alternative", "multipart/related", "Content-Id: <sig", "Content-Disposition: inline", "cid:sig", "image/png"} {
		if !strings.Contains(s, want) {
			t.Errorf("fehlt: %q\n%s", want, s)
		}
	}
	if strings.Contains(s, "data:image") {
		t.Error("data:-Bild nicht in cid umgewandelt")
	}
	if n := strings.Count(s, "Content-Id:"); n != 1 {
		t.Errorf("gleiches Bild sollte nur einmal angehängt werden, gefunden: %d", n)
	}
	// ohne Bilder: kein multipart/related
	d.SignatureHTML = "<p>Gruß</p>"
	raw, _, _ = Build(d)
	if strings.Contains(string(raw), "multipart/related") {
		t.Error("unnötiges multipart/related")
	}
}

func TestBuildHTMLBody(t *testing.T) {
	img := "iVBORw0KGgoAAAANSUhEUgAAAAoAAAAKCAYAAACNMs+9AAAAFklEQVR42mNk+M9Qz0AEYBxVSF+FAAhKDveksOjmAAAAAElFTkSuQmCC"
	d := &Draft{
		From:    &mail.Address{Address: "info@seeblick.de"},
		To:      []*mail.Address{{Address: "gast@example.org"}},
		Subject: "Angebot",
		Body:    "Hallo Welt",
		HTML:    `<div>Hallo <b>Welt</b></div><img src="data:image/png;base64,` + img + `" width="10">`,
	}
	raw, _, err := Build(d)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.NewReplacer("=\r\n", "", "=3D", "=").Replace(string(raw)) // Quoted-Printable grob entfalten
	for _, want := range []string{"text/plain", "Hallo Welt", "<b>Welt</b>", "multipart/related", "cid:bild", "filename=bild-1.png", "<!DOCTYPE html>"} {
		if !strings.Contains(s, want) {
			t.Errorf("fehlt: %q", want)
		}
	}
	if strings.Contains(s, "data:image") {
		t.Error("data:-Bild im Text nicht in cid umgewandelt")
	}
	// zu viele Bilder: Fehler statt still verschluckt
	var many strings.Builder
	for i := 0; i < maxImages+1; i++ {
		many.WriteString(`<img src="data:image/png;base64,` + img + strings.Repeat("A", 4*(i+1)) + `">`)
	}
	d.HTML = many.String()
	if _, _, err := Build(d); err == nil {
		t.Error("zu viele Bilder wurden akzeptiert")
	}
}
