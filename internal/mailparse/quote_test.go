package mailparse

import (
	"strings"
	"testing"
)

func TestWithoutQuotes(t *testing.T) {
	cases := []struct {
		name, html, keep, drop string
		cut                    bool
	}{
		{"Gmail", `<div>Gerne!</div><div class="gmail_quote">Am Mo. schrieb X:<blockquote>Alt</blockquote></div>`, "Gerne!", "Alt", true},
		{"Thunderbird", `<p>Danke</p><div class="moz-cite-prefix">Am 2.5. schrieb Y:</div><blockquote type="cite">Alt</blockquote>`, "Danke", "Alt", true},
		{"Outlook Web", `<div>Passt so.</div><div id="divRplyFwdMsg"><b>Von:</b> Z</div><div>Alt</div>`, "Passt so.", "Alt", true},
		{"Outlook Desktop", `<div class="WordSection1"><p>Hallo</p><div><div style="border:none;border-top:solid #E1E1E1 1.0pt;padding:3.0pt 0 0 0"><p><b>Von:</b> Gerda</p></div></div><p>Alt</p></div>`, "Hallo", "Alt", true},
		{"Textmarke", `<p>Okay</p><p>-----Ursprüngliche Nachricht-----</p><p>Alt</p>`, "Okay", "Alt", true},
		{"HotelMail", `<p>Neu</p><div class="hm-quote-head">Am 1.5. schrieb A:</div><blockquote>Alt</blockquote>`, "Neu", "Alt", true},
		{"Zitat ganz oben", `<blockquote type="cite">Nur Zitat</blockquote>`, "Nur Zitat", "", false},
		{"ohne Zitat", `<p>Eins</p><blockquote>Eingerückt, aber kein Zitat</blockquote>`, "Eingerückt", "", false},
	}
	for _, c := range cases {
		p := &Parsed{HTML: c.html}
		q := p.WithoutQuotes()
		if (q.HTML != p.HTML) != c.cut {
			t.Errorf("%s: geschnitten=%v, erwartet %v: %s", c.name, q.HTML != p.HTML, c.cut, q.HTML)
		}
		if !strings.Contains(q.HTML, c.keep) || c.drop != "" && strings.Contains(q.HTML, c.drop) {
			t.Errorf("%s: %s", c.name, q.HTML)
		}
	}
	for in, want := range map[string]string{
		"Super.\n\nAm 1. Mai um 10:00 schrieb Hotel:\n> Ja":          "Super.",
		"Danke!\n\nVon: Hotel\nGesendet: Montag\nAn: Gerda\n\nAlt":   "Danke!",
		"Ja\n> zitiert\nnoch was":                                    "Ja\nnoch was",
		"On Mon, May 1, 2026 at 10:00 Hotel wrote:\n> nur ein Zitat": "On Mon, May 1, 2026 at 10:00 Hotel wrote:",
	} {
		if got := StripQuotedText(in); got != want {
			t.Errorf("StripQuotedText(%q) = %q, erwartet %q", in, got, want)
		}
	}
}
