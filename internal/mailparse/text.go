// Package mailparse dekodiert MIME-Teile, wandelt HTML in Text um und
// bereinigt HTML-Mails für die sichere Anzeige im Browser.
package mailparse

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime/quotedprintable"
	"strings"
	"unicode/utf8"

	"github.com/emersion/go-message/charset"
	"golang.org/x/net/html"
)

// DecodePart wandelt einen roh vom Server geholten Teil (Transfer-Encoding +
// Zeichensatz) in UTF-8-Text um.
func DecodePart(raw []byte, encoding, cs string) string {
	var r io.Reader = bytes.NewReader(raw)
	switch strings.ToLower(encoding) {
	case "base64":
		r = base64.NewDecoder(base64.StdEncoding, newlineStripper{r})
	case "quoted-printable":
		r = quotedprintable.NewReader(r)
	}
	if cs != "" && !strings.EqualFold(cs, "utf-8") && !strings.EqualFold(cs, "us-ascii") {
		if cr, err := charset.Reader(cs, r); err == nil {
			r = cr
		}
	}
	b, _ := io.ReadAll(io.LimitReader(r, 4<<20))
	if !utf8.Valid(b) {
		// Unbekannter/falscher Zeichensatz: als Latin-1 interpretieren (häufigster Fall in DE)
		if cr, err := charset.Reader("iso-8859-1", bytes.NewReader(b)); err == nil {
			if b2, err := io.ReadAll(cr); err == nil {
				b = b2
			}
		}
	}
	return string(b)
}

// newlineStripper entfernt Zeilenumbrüche aus base64-Daten.
type newlineStripper struct{ r io.Reader }

func (n newlineStripper) Read(p []byte) (int, error) {
	for {
		c, err := n.r.Read(p)
		j := 0
		for i := 0; i < c; i++ {
			if p[i] != '\r' && p[i] != '\n' && p[i] != ' ' && p[i] != '\t' {
				p[j] = p[i]
				j++
			}
		}
		if j > 0 || err != nil {
			return j, err
		}
	}
}

// HTMLToText extrahiert lesbaren Text aus HTML (für Index und Vorschau).
func HTMLToText(s string) string {
	z := html.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	skip := 0
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return CollapseSpace(b.String())
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "script", "style", "head", "title":
				if tt == html.StartTagToken {
					skip++
				}
			case "br", "p", "div", "tr", "li", "h1", "h2", "h3", "h4", "td", "table":
				b.WriteByte('\n')
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "script", "style", "head", "title":
				if skip > 0 {
					skip--
				}
			case "p", "div", "tr", "table":
				b.WriteByte('\n')
			}
		case html.TextToken:
			if skip == 0 {
				b.Write(z.Text())
				b.WriteByte(' ')
			}
		}
		if b.Len() > 1<<20 {
			return CollapseSpace(b.String())
		}
	}
}

// CollapseSpace reduziert Leerraum, behält aber Absätze.
func CollapseSpace(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, l := range lines {
		l = strings.Join(strings.Fields(l), " ")
		if l == "" {
			if !blank && len(out) > 0 {
				out = append(out, "")
			}
			blank = true
			continue
		}
		blank = false
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// Snippet erzeugt die Vorschauzeile: ohne Zitate ("> ...") und Leerraum.
func Snippet(text string, max int) string {
	var parts []string
	n := 0
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, ">") {
			continue
		}
		parts = append(parts, l)
		n += len(l)
		if n > max {
			break
		}
	}
	s := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	if utf8.RuneCountInString(s) > max {
		r := []rune(s)
		s = string(r[:max]) + "…"
	}
	return s
}

func charsetReader(cs string, r io.Reader) (io.Reader, error) { return charset.Reader(cs, r) }
