package mailparse

import (
	"bytes"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// quoteLine erkennt den Beginn einer zitierten früheren Mail im Text:
// „-----Ursprüngliche Nachricht-----“, „Am … schrieb …:“, „On … wrote:“ und
// den Outlook-Kopf „Von: … / Gesendet: …“.
var quoteLine = regexp.MustCompile(`(?im)^[ \t]*(-{2,}\s*(original|ursprüngliche)|am .{3,80} schrieb .{1,120}:\s*$|on .{3,80} wrote:\s*$|(von|from):\s.+\n\s*(gesendet|datum|sent|date):)`)

// quoteText: kurze Textstücke, an denen ein Zitat im HTML beginnt.
var quoteText = regexp.MustCompile(`(?i)^\s*(-{2,}\s*(original message|ursprüngliche nachricht)|am .{3,80} schrieb .{1,120}:\s*$|on .{3,80} wrote:\s*$)`)

// StripQuotedText entfernt zitierte frühere Mails aus Klartext.
func StripQuotedText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if loc := quoteLine.FindStringIndex(s); loc != nil && strings.TrimSpace(s[:loc[0]]) != "" {
		s = s[:loc[0]]
	}
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), ">") {
			continue
		}
		keep = append(keep, l)
	}
	s = strings.Join(keep, "\n")
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}

// WithoutQuotes liefert die Mail ohne zitierten Verlauf (nur die neue
// Nachricht). Ist nichts zu erkennen oder bliebe nichts übrig, kommt die Mail
// unverändert zurück. Anhänge bleiben erhalten (eingebettete Bilder).
func (p *Parsed) WithoutQuotes() *Parsed {
	q := *p
	if t := StripQuotedText(p.Text); t != "" {
		q.Text = t
	}
	if p.HTML != "" {
		if h, ok := cutHTMLQuote(p.HTML); ok {
			q.HTML = h
		}
	}
	return &q
}

// cutHTMLQuote schneidet das HTML am ersten Zitat-Merkmal ab: alles ab dort
// (in Dokumentreihenfolge) fällt weg.
func cutHTMLQuote(src string) (string, bool) {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return "", false
	}
	var mark *html.Node
	var walk func(n *html.Node) bool
	walk = func(n *html.Node) bool {
		if isQuoteStart(n) {
			mark = n
			return true
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if walk(c) {
				return true
			}
		}
		return false
	}
	if !walk(doc) {
		return "", false
	}
	// Merkmal und alles danach entfernen – auf jeder Ebene bis zum Dokument
	for n := mark; n != nil && n.Parent != nil; n = n.Parent {
		for s := n.NextSibling; s != nil; {
			next := s.NextSibling
			if s.DataAtom != atom.Body && s.DataAtom != atom.Head {
				n.Parent.RemoveChild(s)
			}
			s = next
		}
	}
	mark.Parent.RemoveChild(mark)
	if strings.TrimSpace(nodeText(doc)) == "" {
		return "", false // Zitat stand ganz oben: lieber alles drucken
	}
	var b bytes.Buffer
	if err := html.Render(&b, doc); err != nil {
		return "", false
	}
	return b.String(), true
}

// isQuoteStart erkennt die Zitat-Kennzeichen der üblichen Mailprogramme.
func isQuoteStart(n *html.Node) bool {
	switch n.Type {
	case html.TextNode:
		return n.Parent != nil && n.Parent.DataAtom != atom.Style && n.Parent.DataAtom != atom.Script && quoteText.MatchString(n.Data)
	case html.ElementNode:
	default:
		return false
	}
	attr := func(k string) string {
		for _, a := range n.Attr {
			if strings.EqualFold(a.Key, k) {
				return a.Val
			}
		}
		return ""
	}
	class := " " + strings.ToLower(attr("class")) + " "
	id := strings.ToLower(attr("id"))
	for _, c := range []string{"gmail_quote", "gmail_attr", "moz-cite-prefix", "yahoo_quoted", "hm-quote-head", "outlookmessageheader"} {
		if strings.Contains(class, " "+c+" ") {
			return true
		}
	}
	if strings.HasSuffix(id, "divrplyfwdmsg") || id == "appendonsend" {
		return true
	}
	if n.DataAtom == atom.Blockquote && (strings.EqualFold(attr("type"), "cite") || strings.Contains(class, " quote")) {
		return true
	}
	// Outlook (Desktop): <div style="border-top:solid …"> mit „Von:“/„From:“ darin
	if n.DataAtom == atom.Div {
		st := strings.ToLower(strings.ReplaceAll(attr("style"), " ", ""))
		if strings.Contains(st, "border-top:solid") || strings.Contains(st, "border-top-style:solid") {
			t := strings.TrimSpace(nodeText(n))
			return strings.HasPrefix(t, "Von:") || strings.HasPrefix(t, "From:")
		}
	}
	return false
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var f func(*html.Node)
	f = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		if n.Type == html.ElementNode && (n.DataAtom == atom.Style || n.DataAtom == atom.Script || n.DataAtom == atom.Head) {
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			f(c)
		}
	}
	f(n)
	return b.String()
}
