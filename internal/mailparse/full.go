package mailparse

import (
	"hotelmail/internal/risk"

	"bytes"
	"encoding/base64"
	"fmt"
	"html"
	"io"
	"mime"
	netmail "net/mail"
	"regexp"
	"strings"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // Zeichensätze registrieren
	"github.com/emersion/go-message/mail"
	"github.com/microcosm-cc/bluemonday"
)

type Attachment struct {
	Index       int    `json:"index"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Size        int    `json:"size"`
	Inline      bool   `json:"inline"`
	contentID   string
	data        []byte
}

func (a *Attachment) Data() []byte { return a.data }

// Parsed ist eine vollständig gelesene Nachricht.
type Parsed struct {
	Text        string
	HTML        string // roh, NICHT bereinigt – nur über SafeHTML ausgeben
	Attachments []*Attachment
	References  string
	ListUnsub   string
	RiskHeaders risk.Headers // für die Spam-/Phishing-Einschätzung
}

const maxParts = 200

func Parse(raw []byte) (*Parsed, error) {
	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil && mr == nil {
		return nil, err
	}
	defer mr.Close()
	p := &Parsed{}
	p.References = mr.Header.Get("References")
	p.ListUnsub = mr.Header.Get("List-Unsubscribe")
	p.RiskHeaders = risk.HeadersFrom(func(k string) []string { return mr.Header.Values(k) })
	idx := 0
	for i := 0; i < maxParts; i++ {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			if message.IsUnknownCharset(err) || message.IsUnknownEncoding(err) {
				continue
			}
			break
		}
		switch h := part.Header.(type) {
		case *mail.InlineHeader:
			ct, params, _ := h.ContentType()
			body, _ := io.ReadAll(io.LimitReader(part.Body, 20<<20))
			cid := strings.Trim(h.Get("Content-Id"), "<> ")
			switch {
			case ct == "text/plain" && p.Text == "":
				p.Text = string(body)
			case ct == "text/html" && p.HTML == "":
				p.HTML = string(body)
			default:
				name := params["name"]
				if name == "" {
					name = fmt.Sprintf("teil-%d", idx+1)
				}
				p.Attachments = append(p.Attachments, &Attachment{Index: idx, Filename: name, ContentType: ct, Size: len(body), Inline: cid != "", contentID: cid, data: body})
				idx++
			}
		case *mail.AttachmentHeader:
			ct, _, _ := h.ContentType()
			name, _ := h.Filename()
			if name == "" {
				name = fmt.Sprintf("anhang-%d", idx+1)
			}
			body, _ := io.ReadAll(io.LimitReader(part.Body, 50<<20))
			cid := strings.Trim(h.Get("Content-Id"), "<> ")
			p.Attachments = append(p.Attachments, &Attachment{Index: idx, Filename: name, ContentType: ct, Size: len(body), contentID: cid, data: body})
			idx++
		}
	}
	markEmbedded(p)
	return p, nil
}

// markEmbedded: Bilder, die im HTML-Text per cid: eingebunden sind (Logos,
// Signaturbilder), gelten als eingebettet – auch wenn der Absender sie als
// normalen Anhang markiert hat, wie es Outlook/Exchange oft tun. Sie erscheinen
// dann im Text statt als lange Reihe „image001.png, image002.png …“ bei den
// Anhängen. Nur Bilder: ein eingebundenes Programm o. ä. bleibt sichtbar.
func markEmbedded(p *Parsed) {
	if p.HTML == "" {
		return
	}
	used := map[string]bool{}
	for _, m := range cidRe.FindAllStringSubmatch(p.HTML, -1) {
		used[strings.ToLower(m[2])] = true
	}
	for _, a := range p.Attachments {
		if !a.Inline && a.contentID != "" && used[strings.ToLower(a.contentID)] && strings.HasPrefix(a.ContentType, "image/") {
			a.Inline = true
		}
	}
}

// --- Sichere HTML-Anzeige ----------------------------------------------------
//
// Drei Schutzschichten:
//  1. bluemonday entfernt Skripte, Event-Handler, Formulare, iframes usw.
//  2. Ausgabe in einem <iframe sandbox> ohne Skriptrechte (siehe web-Paket).
//  3. Eigene Content-Security-Policy: keine Skripte, externe Bilder nur auf Wunsch.

var policy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowAttrs("style", "class", "align", "valign", "width", "height", "bgcolor", "color", "border",
		"cellpadding", "cellspacing", "dir").Globally()
	p.AllowElements("font", "center", "style", "span", "div", "table", "thead", "tbody", "tfoot", "tr", "td", "th", "caption", "colgroup", "col")
	p.AllowAttrs("face", "size").OnElements("font")
	p.AllowAttrs("colspan", "rowspan").OnElements("td", "th")
	p.AllowURLSchemes("http", "https", "mailto", "tel", "cid", "data")
	p.AllowDataURIImages()
	p.RequireNoReferrerOnLinks(true)
	p.AddTargetBlankToFullyQualifiedLinks(true)
	p.AllowUnsafe(true) // nur damit <style>-Inhalte erhalten bleiben; Skripte sind trotzdem entfernt
	return p
}()

var cidRe = regexp.MustCompile(`(?i)(src\s*=\s*["']?)cid:([^"'\s>]+)`)

// SafeHTML liefert bereinigtes HTML. Eingebettete Bilder (cid:) werden als
// data:-URL eingesetzt, damit der Browser keine weiteren Anfragen stellt.
func (p *Parsed) SafeHTML() string {
	if p.HTML == "" {
		return "<pre class=\"hm-plain\">" + linkify(html.EscapeString(p.Text)) + "</pre>"
	}
	return policy.Sanitize(p.inlineCIDs())
}

// inlineCIDs setzt eingebettete Bilder (cid:) als data:-URL ein.
func (p *Parsed) inlineCIDs() string {
	total := 0
	return cidRe.ReplaceAllStringFunc(p.HTML, func(m string) string {
		sub := cidRe.FindStringSubmatch(m)
		for _, a := range p.Attachments {
			if a.contentID != "" && strings.EqualFold(a.contentID, sub[2]) && strings.HasPrefix(a.ContentType, "image/") && total+len(a.data) < 15<<20 {
				total += len(a.data)
				return sub[1] + "data:" + a.ContentType + ";base64," + base64.StdEncoding.EncodeToString(a.data)
			}
		}
		return sub[1] + "about:blank"
	})
}

var urlRe = regexp.MustCompile(`https?://[^\s<>"']+`)

func linkify(escaped string) string {
	return urlRe.ReplaceAllStringFunc(escaped, func(u string) string {
		return `<a href="` + u + `" target="_blank" rel="noopener noreferrer nofollow">` + u + `</a>`
	})
}

// SanitizeSignature bereinigt vom Benutzer eingegebenes Signatur-HTML.
// Erlaubt typische Signatur-Gestaltung (Tabellen-Layout, Schriften, Farben,
// Logos), aber keine Skripte, Formulare oder eingebetteten Seiten.
func SanitizeSignature(s string) string { return sigPolicy.Sanitize(s) }

var sigPolicy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowAttrs("style", "align", "valign", "width", "height", "bgcolor", "color", "border",
		"cellpadding", "cellspacing").Globally()
	p.AllowElements("font", "center", "span", "div", "table", "tbody", "tr", "td", "th")
	p.AllowAttrs("face", "size", "color").OnElements("font")
	p.AllowAttrs("colspan", "rowspan").OnElements("td", "th")
	p.AllowURLSchemes("http", "https", "mailto", "tel")
	p.AllowDataURIImages()
	p.AddTargetBlankToFullyQualifiedLinks(true)
	return p
}()

// DecodeHeader dekodiert RFC-2047-kodierte Kopfzeilen (=?utf-8?q?...?=).
func DecodeHeader(s string) string {
	dec := mime.WordDecoder{CharsetReader: charsetReader}
	if out, err := dec.DecodeHeader(s); err == nil {
		return out
	}
	return s
}

// ParseAddressList liest eine Adressliste aus einer Kopfzeile (auch mit kodierten Namen).
func ParseAddressList(s string) ([]*netmail.Address, error) {
	return (&netmail.AddressParser{WordDecoder: &mime.WordDecoder{CharsetReader: charsetReader}}).ParseList(s)
}
