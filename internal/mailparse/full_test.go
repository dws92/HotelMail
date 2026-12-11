package mailparse

import (
	"strings"
	"testing"
)

// Outlook schickt Signaturbilder oft als „attachment“ mit Content-ID. Sind sie im
// HTML eingebunden, gehören sie nicht in die Anhangsliste.
func TestEmbeddedImagesMarkedInline(t *testing.T) {
	raw := "From: a@b.de\r\nTo: c@d.de\r\nSubject: x\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=B\r\n\r\n" +
		"--B\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Hallo</p><img src=\"cid:image001.png@01DB\"><img src='CID:logo'>\r\n" +
		"--B\r\nContent-Type: image/png\r\nContent-Disposition: attachment; filename=\"image001.png\"\r\nContent-Id: <image001.png@01DB>\r\nContent-Transfer-Encoding: base64\r\n\r\niVBORw0KGgo=\r\n" +
		"--B\r\nContent-Type: image/jpeg\r\nContent-Disposition: attachment; filename=\"Logo.jpg\"\r\nContent-Id: <logo>\r\nContent-Transfer-Encoding: base64\r\n\r\n/9j/4AAQ\r\n" +
		"--B\r\nContent-Type: image/png\r\nContent-Disposition: attachment; filename=\"Foto-Zimmer.png\"\r\nContent-Id: <nicht-im-text>\r\nContent-Transfer-Encoding: base64\r\n\r\niVBORw0KGgo=\r\n" +
		"--B\r\nContent-Type: application/x-msdownload\r\nContent-Disposition: attachment; filename=\"tool.exe\"\r\nContent-Id: <logo2>\r\n\r\nMZ\r\n" +
		"--B\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"Angebot.pdf\"\r\n\r\n%PDF\r\n" +
		"--B--\r\n"
	p, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"image001.png": true, "Logo.jpg": true, "Foto-Zimmer.png": false, "tool.exe": false, "Angebot.pdf": false}
	if len(p.Attachments) != len(want) {
		t.Fatalf("%d Anhänge", len(p.Attachments))
	}
	for _, a := range p.Attachments {
		if a.Inline != want[a.Filename] {
			t.Errorf("%s: inline=%v", a.Filename, a.Inline)
		}
	}
	// eingebettete Bilder werden weiterhin im Text angezeigt
	if h := p.SafeHTML(); strings.Count(h, "data:image/") != 2 {
		t.Errorf("Bilder nicht eingebettet: %s", h)
	}
}
