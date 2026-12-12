package mailparse

import (
	"strings"
	"testing"
)

func TestSanitizeComposeRemovesDanger(t *testing.T) {
	in := `<div onclick="x()">Hallo<script>alert(1)</script><img src="x" onerror="alert(2)"></div>` +
		`<a href="javascript:alert(3)">böse</a><iframe src="https://evil"></iframe><form><input></form>` +
		`<style>body{display:none}</style><div class="MsoNormal" style="position:fixed;color:red;mso-line-height-rule:exactly">Text</div>`
	out := SanitizeCompose(in)
	for _, bad := range []string{"onclick", "<script", "onerror", "javascript:", "<iframe", "<form", "<input", "<style", "position", "class=", "mso-"} {
		if strings.Contains(strings.ToLower(out), bad) {
			t.Errorf("%q nicht entfernt: %s", bad, out)
		}
	}
	if !strings.Contains(out, "color: red") && !strings.Contains(out, "color:red") {
		t.Errorf("erlaubte Farbe fehlt: %s", out)
	}
}

func TestSanitizeComposeOutlook(t *testing.T) {
	in := `<div style="text-align:center"><b>Fett</b> <span class="font" style="font-family:Georgia, serif">G</span></div>` +
		`<blockquote><div>Zitat</div></blockquote><ul><li>eins</li></ul><h1>Titel</h1>` +
		`<img src="data:image/png;base64,iVBORw0KGgo=" style="width:120.4px;height:auto">` +
		`<a href="https://example.org">Link</a><table><tbody><tr><td>x</td></tr></tbody></table><p>Absatz</p>`
	out := SanitizeCompose(in)
	for _, want := range []string{
		"text-align: center", "<b>Fett</b>", "font-family: Georgia, serif",
		`<blockquote style="margin:0 0 0 0.8ex;border-left:2px solid #cccccc;padding-left:1ex">`,
		`<ul style="margin-top:0;margin-bottom:0">`, `<h1 style="font-size:20pt;font-weight:bold;margin:0 0 8px 0">`,
		`width="120"`, `border="0"`, `href="https://example.org"`, `cellspacing="0"`, `<td style="padding:4px">`,
		`<p style="margin:0 0 1em 0">`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("fehlt %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "class=") {
		t.Errorf("Klassen nicht entfernt: %s", out)
	}
}

func TestComposeText(t *testing.T) {
	in := `<div>Sehr geehrte Frau Müller,</div><div><br></div><div>vielen Dank für Ihre <b>Anfrage</b>.</div>` +
		`<ul><li>Doppelzimmer</li><li>Frühstück</li></ul><ol><li>Anreise</li><li>Abreise</li></ol>` +
		`<div>Mehr unter <a href="https://hotel.de/zimmer">unseren Zimmern</a> oder <a href="mailto:info@hotel.de">info@hotel.de</a>.</div>` +
		`<div>Am 1.12. schrieb Gast:</div><blockquote><div>Zeile 1</div><div>Zeile 2</div></blockquote><hr><pre>a  b` + "\n" + `c</pre>`
	got := ComposeText(in)
	want := "Sehr geehrte Frau Müller,\n\nvielen Dank für Ihre Anfrage.\n- Doppelzimmer\n- Frühstück\n\n1. Anreise\n2. Abreise\n\n" +
		"Mehr unter unseren Zimmern <https://hotel.de/zimmer> oder info@hotel.de.\nAm 1.12. schrieb Gast:\n> Zeile 1\n> Zeile 2\n" +
		"----------------------------------------\na  b\nc"
	if got != want {
		t.Errorf("Textfassung:\n%s\n--- erwartet:\n%s", got, want)
	}
}
