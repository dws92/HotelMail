package mailparse

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// --- Im Editor verfasstes HTML -------------------------------------------------
//
// Der Text kommt aus dem WYSIWYG-Editor im Browser. Er wird hier
//  1. streng bereinigt (nur Formatierungen, die Mailprogramme verstehen;
//     keine Skripte, Formulare, Klassen, externen Stylesheets) und
//  2. für Outlook aufbereitet: Outlook (Windows) stellt Mails mit der
//     Word-Engine dar. Sie ignoriert <style>-Blöcke, CSS-Klassen, max-width
//     und Bildgrößen per CSS, kennt aber Inline-Styles und HTML-Attribute.
//     Deshalb bekommt jedes Element seine Gestaltung direkt als style-Attribut,
//     Bilder ihre Größe als width/height-Attribut.

var composePolicy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements("div", "p", "br", "span", "b", "strong", "i", "em", "u", "s", "strike", "del", "sub", "sup",
		"ul", "ol", "li", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6", "pre", "code", "hr",
		"table", "thead", "tbody", "tfoot", "tr", "td", "th", "caption", "font", "small", "big", "center")
	p.AllowAttrs("dir").Matching(regexp.MustCompile(`^(ltr|rtl|auto)$`)).Globally()
	p.AllowAttrs("align").Matching(regexp.MustCompile(`(?i)^(left|right|center|justify)$`)).Globally()
	p.AllowAttrs("valign").Matching(regexp.MustCompile(`(?i)^(top|middle|bottom|baseline)$`)).OnElements("td", "th", "tr")
	num := regexp.MustCompile(`^[0-9]{1,4}%?$`)
	p.AllowAttrs("width").Matching(num).OnElements("table", "td", "th", "img")
	p.AllowAttrs("height").Matching(num).OnElements("img", "td", "th", "tr")
	p.AllowAttrs("border", "cellpadding", "cellspacing").Matching(regexp.MustCompile(`^[0-9]{1,2}$`)).OnElements("table")
	p.AllowAttrs("colspan", "rowspan").Matching(regexp.MustCompile(`^[0-9]{1,3}$`)).OnElements("td", "th")
	p.AllowAttrs("bgcolor").Matching(regexp.MustCompile(`^#?[0-9a-zA-Z]{1,20}$`)).OnElements("table", "td", "th", "tr")
	p.AllowAttrs("color", "face", "size").OnElements("font")
	p.AllowAttrs("start").Matching(regexp.MustCompile(`^[0-9]{1,5}$`)).OnElements("ol")
	p.AllowAttrs("type").Matching(regexp.MustCompile(`^[1aAiI]$`)).OnElements("ol")

	// Links und Bilder
	p.AllowStandardURLs()
	p.AllowURLSchemes("http", "https", "mailto", "tel")
	p.AllowAttrs("href").OnElements("a")
	p.AllowAttrs("title").OnElements("a", "img")
	p.AllowElements("a")
	p.AllowImages()
	p.AllowDataURIImages()
	p.RequireNoReferrerOnLinks(false)

	// Inline-Styles: nur Eigenschaften, die für Text- und Tabellen-Gestaltung
	// nötig sind (bluemonday prüft jeden Wert).
	p.AllowStyles("color", "background-color", "font-family", "font-size", "font-weight", "font-style",
		"text-decoration", "text-decoration-line", "text-align", "vertical-align", "line-height", "white-space",
		"margin", "margin-top", "margin-bottom", "margin-left", "margin-right",
		"padding", "padding-top", "padding-bottom", "padding-left", "padding-right",
		"border", "border-top", "border-bottom", "border-left", "border-right", "border-collapse", "border-color",
		"border-style", "border-width", "width", "height", "list-style-type", "text-indent").Globally()
	return p
}()

// SanitizeCompose bereinigt im Editor verfasstes HTML und bereitet es für
// Outlook & Co. auf.
func SanitizeCompose(s string) string {
	return outlookify(composePolicy.Sanitize(s))
}

// SanitizeEditable bereinigt HTML für den Editor (Vorlagen, weitergeleitete
// Mails) – gleiche Regeln wie beim Senden, aber ohne Outlook-Aufbereitung.
func SanitizeEditable(s string) string { return composePolicy.Sanitize(s) }

// ForwardHTML liefert den Inhalt einer HTML-Mail zum Weiterleiten im Editor:
// streng bereinigt, eingebettete Bilder als data:-URL (beim Senden werden sie
// wieder Inline-Anhänge). Externe Bilder nur mit remoteImages – sonst würde
// schon das Öffnen des Editors Tracking-Pixel laden. Leer bei reinen Textmails.
func (p *Parsed) ForwardHTML(remoteImages bool) string {
	if p.HTML == "" {
		return ""
	}
	out := composePolicy.Sanitize(p.inlineCIDs())
	ctx := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(out), ctx)
	if err != nil {
		return ""
	}
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if c.Type == html.ElementNode && c.DataAtom == atom.Img {
				src := strings.ToLower(getAttr(c, "src"))
				w, h := getAttr(c, "width"), getAttr(c, "height")
				tiny := (w == "0" || w == "1") && (h == "0" || h == "1") // Tracking-Pixel
				if !strings.HasPrefix(src, "data:") && (!remoteImages || tiny) {
					n.RemoveChild(c)
				}
			} else {
				walk(c)
			}
			c = next
		}
	}
	walk(root)
	var b strings.Builder
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		_ = html.Render(&b, c)
	}
	return b.String()
}

// Gestaltung, die Outlook sonst nach eigenem Geschmack wählt (Word-Formatvorlagen).
var inlineDefaults = map[atom.Atom]string{
	atom.P:          "margin:0 0 1em 0",
	atom.Ul:         "margin-top:0;margin-bottom:0",
	atom.Ol:         "margin-top:0;margin-bottom:0",
	atom.Blockquote: "margin:0 0 0 0.8ex;border-left:2px solid #cccccc;padding-left:1ex",
	atom.Pre:        "font-family:'Courier New',Courier,monospace;font-size:10pt;white-space:pre-wrap;margin:0",
	atom.Code:       "font-family:'Courier New',Courier,monospace",
	atom.H1:         "font-size:20pt;font-weight:bold;margin:0 0 8px 0",
	atom.H2:         "font-size:16pt;font-weight:bold;margin:0 0 6px 0",
	atom.H3:         "font-size:13pt;font-weight:bold;margin:0 0 4px 0",
	atom.H4:         "font-size:11pt;font-weight:bold;margin:0",
	atom.H5:         "font-size:11pt;font-weight:bold;margin:0",
	atom.H6:         "font-size:11pt;font-weight:bold;margin:0",
	atom.Hr:         "border:0;border-top:1px solid #cccccc;height:1px;margin:8px 0",
	atom.Table:      "border-collapse:collapse",
	atom.A:          "color:#0563c1;text-decoration:underline",
}

var tableWidthRe = regexp.MustCompile(`^[0-9]{1,4}(px|%)$`)

var pxRe = regexp.MustCompile(`(?i)^\s*([0-9]+(?:\.[0-9]+)?)px\s*$`)

func outlookify(s string) string {
	ctx := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(s), ctx)
	if err != nil {
		return s
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			fixElement(n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	var b strings.Builder
	for _, n := range nodes {
		walk(n)
		if err := html.Render(&b, n); err != nil {
			return s
		}
	}
	return b.String()
}

func fixElement(n *html.Node) {
	style := getAttr(n, "style")
	if def, ok := inlineDefaults[n.DataAtom]; ok {
		style = mergeStyle(def, style)
	}
	switch n.DataAtom {
	case atom.Img:
		// Outlook ignoriert CSS-Größen bei Bildern: als Attribut mitgeben.
		props := parseStyle(style)
		if w := pxRe.FindStringSubmatch(props["width"]); w != nil && getAttr(n, "width") == "" {
			setAttr(n, "width", roundPx(w[1]))
		}
		if h := pxRe.FindStringSubmatch(props["height"]); h != nil && getAttr(n, "height") == "" {
			setAttr(n, "height", roundPx(h[1]))
		}
		if getAttr(n, "border") == "" {
			setAttr(n, "border", "0")
		}
		style = mergeStyle("max-width:100%", style)
		if getAttr(n, "alt") == "" {
			setAttr(n, "alt", "")
		}
	case atom.Table:
		if getAttr(n, "cellspacing") == "" {
			setAttr(n, "cellspacing", "0")
		}
		if getAttr(n, "width") == "" { // Outlook liest die Tabellenbreite aus dem Attribut
			if w := parseStyle(style)["width"]; tableWidthRe.MatchString(w) {
				setAttr(n, "width", strings.TrimSuffix(w, "px"))
			}
		}
	case atom.Td, atom.Th:
		if style == "" {
			style = "padding:4px"
		}
	}
	if style != "" {
		setAttr(n, "style", style)
	}
}

func roundPx(v string) string {
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return v
	}
	return strconv.Itoa(int(f + 0.5))
}

// mergeStyle: Eigenschaften aus over überschreiben die aus base.
func mergeStyle(base, over string) string {
	m := parseStyle(over)
	var out []string
	for _, decl := range strings.Split(base, ";") {
		k, _, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		if _, set := m[k]; set {
			continue
		}
		// „margin:…“ als Vorgabe nicht anwenden, wenn ein einzelner Rand gesetzt ist
		if k == "margin" && hasPrefixKey(m, "margin-") || k == "padding" && hasPrefixKey(m, "padding-") ||
			k == "border" && hasPrefixKey(m, "border-") {
			continue
		}
		out = append(out, strings.TrimSpace(decl))
	}
	if strings.TrimSpace(over) != "" {
		out = append(out, strings.Trim(strings.TrimSpace(over), ";"))
	}
	return strings.Join(out, ";")
}

func hasPrefixKey(m map[string]string, prefix string) bool {
	for k := range m {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

func parseStyle(s string) map[string]string {
	m := map[string]string{}
	for _, decl := range strings.Split(s, ";") {
		k, v, ok := strings.Cut(decl, ":")
		if ok {
			m[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	return m
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func setAttr(n *html.Node, key, val string) {
	for i := range n.Attr {
		if n.Attr[i].Key == key {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: val})
}

// --- Textfassung --------------------------------------------------------------

// ComposeText erzeugt aus dem verfassten HTML die Textfassung (text/plain)
// der Mail: Absätze und Zeilenumbrüche bleiben erhalten, Listen bekommen
// Spiegelstriche bzw. Nummern, Zitate „> “, Links stehen in spitzen Klammern.
func ComposeText(s string) string {
	ctx := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(s), ctx)
	if err != nil {
		return HTMLToText(s)
	}
	w := &textWriter{}
	for _, n := range nodes {
		w.node(n, 0)
	}
	return w.result()
}

type textWriter struct {
	lines   []string
	cur     strings.Builder
	quote   int
	lists   []int // Zähler pro Listenebene, -1 = Aufzählung
	pre     int
	started bool // aktuelle Zeile hat schon Inhalt
}

func (w *textWriter) prefix() string {
	return strings.Repeat("> ", w.quote)
}

func (w *textWriter) text(s string) {
	if w.pre == 0 {
		s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' || r == '\t' }), " ")
		s = strings.ReplaceAll(s, " ", " ")
		if !w.started {
			s = strings.TrimLeft(s, " ")
		}
		if s == "" {
			return
		}
		w.cur.WriteString(s)
		w.started = true
		return
	}
	for i, part := range strings.Split(s, "\n") {
		if i > 0 {
			w.newline()
		}
		w.cur.WriteString(part)
		w.started = true
	}
}

// newline beendet die aktuelle Zeile (auch eine leere).
func (w *textWriter) newline() {
	w.lines = append(w.lines, strings.TrimRight(w.prefix()+w.cur.String(), " "))
	w.cur.Reset()
	w.started = false
}

// block beendet die aktuelle Zeile, falls sie Inhalt hat.
func (w *textWriter) block() {
	if w.started {
		w.newline()
	}
}

func (w *textWriter) node(n *html.Node, depth int) {
	if depth > 200 {
		return
	}
	switch n.Type {
	case html.TextNode:
		w.text(n.Data)
		return
	case html.ElementNode:
	default:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			w.node(c, depth+1)
		}
		return
	}
	children := func() {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			w.node(c, depth+1)
		}
	}
	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Head, atom.Title:
		return
	case atom.Br:
		w.newline()
	case atom.Hr:
		w.block()
		w.text("----------------------------------------")
		w.newline()
	case atom.Img:
		if alt := strings.TrimSpace(getAttr(n, "alt")); alt != "" {
			w.text("[" + alt + "]")
		}
	case atom.A:
		before := w.cur.Len()
		children()
		href := getAttr(n, "href")
		label := strings.TrimSpace(w.cur.String()[min(before, w.cur.Len()):])
		target := strings.TrimPrefix(href, "mailto:")
		if href != "" && label != target && label != href && !strings.HasPrefix(href, "#") {
			w.text(" <" + target + ">")
		}
	case atom.Blockquote:
		w.block()
		w.quote++
		children()
		w.block()
		w.quote--
	case atom.Ul, atom.Ol:
		w.block()
		start := 1
		if v, err := strconv.Atoi(getAttr(n, "start")); err == nil {
			start = v
		}
		if n.DataAtom == atom.Ul {
			start = -1
		}
		w.lists = append(w.lists, start)
		children()
		w.lists = w.lists[:len(w.lists)-1]
		w.block()
		if len(w.lists) == 0 {
			w.newline()
		}
	case atom.Li:
		w.block()
		indent := strings.Repeat("  ", max(len(w.lists)-1, 0))
		marker := "- "
		if l := len(w.lists); l > 0 && w.lists[l-1] >= 0 {
			marker = strconv.Itoa(w.lists[l-1]) + ". "
			w.lists[l-1]++
		}
		w.cur.WriteString(indent + marker)
		children()
		w.block()
	case atom.Pre:
		w.block()
		w.pre++
		children()
		w.pre--
		w.block()
	case atom.Td, atom.Th:
		if w.started {
			w.cur.WriteString("\t")
		}
		children()
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.P:
		w.block()
		children()
		w.block()
		w.newline() // Leerzeile nach Überschrift/Absatz
	case atom.Div, atom.Tr, atom.Table, atom.Center, atom.Caption:
		w.block()
		children()
		w.block()
	default:
		children()
	}
}

func (w *textWriter) result() string {
	w.block()
	// Mehrfache Leerzeilen zusammenfassen
	var out []string
	blank := 0
	for _, l := range w.lines {
		if l == "" {
			blank++
			if blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, l)
	}
	return strings.Trim(strings.Join(out, "\n"), "\n")
}
