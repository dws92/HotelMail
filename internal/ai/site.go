package ai

// Einlesen der eigenen Webseite als Wissensquelle.
//
// Gelesen werden nur Seiten derselben Domain (mit und ohne „www.“), über die
// sitemap.xml und Links. Weiterleitungen auf fremde Adressen werden nicht
// verfolgt. Aus jeder Seite wird der sichtbare Text gezogen (ohne Skripte,
// Menüs und Formulare) und in Abschnitte zerlegt, die HotelMail später
// passend zur Gästemail durchsucht.

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
)

type Page struct {
	URL   string
	Title string
	Text  string
}

type Crawler struct {
	HTTP     *http.Client
	MaxPages int           // Standard 150
	Delay    time.Duration // Pause zwischen zwei Seiten (Standard 300 ms)
	Agent    string
}

const maxPageBytes = 2 << 20

// sameSite: gleiche Domain, „www.“ egal.
func sameSite(a, b string) bool {
	return strings.TrimPrefix(strings.ToLower(a), "www.") == strings.TrimPrefix(strings.ToLower(b), "www.")
}

// ParseStart prüft die Startadresse (nur http/https, mit Domain).
func ParseStart(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil, errors.New("bitte die Adresse der Webseite angeben, z. B. https://www.hotel.de")
	}
	u.Fragment = ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u, nil
}

var skipExt = map[string]bool{".pdf": true, ".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".svg": true,
	".zip": true, ".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".mp4": true, ".mp3": true, ".css": true, ".js": true,
	".ico": true, ".xml": true, ".json": true, ".ics": true, ".vcf": true}

// normalize macht aus einem Link eine vergleichbare Adresse (oder "", wenn
// er nicht zur Seite gehört oder keine Webseite ist).
func normalize(base *url.URL, start *url.URL, href string) string {
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(href, "#") {
		return ""
	}
	u, err := base.Parse(href)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !sameSite(u.Hostname(), start.Hostname()) {
		return ""
	}
	if skipExt[strings.ToLower(path.Ext(u.Path))] {
		return ""
	}
	u.Fragment = ""
	u.User = nil
	if u.Path == "" {
		u.Path = "/"
	}
	// Seiten mit Abfrageparametern (Kalender, Filter, Sitzungen) meist endlos – auslassen
	if u.RawQuery != "" {
		return ""
	}
	return u.String()
}

func (c *Crawler) client(start *url.URL) *http.Client {
	hc := &http.Client{Timeout: 20 * time.Second}
	if c.HTTP != nil {
		cp := *c.HTTP
		hc = &cp
	}
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("zu viele Weiterleitungen")
		}
		if !sameSite(req.URL.Hostname(), start.Hostname()) {
			return fmt.Errorf("Weiterleitung auf fremde Adresse %s nicht verfolgt", req.URL.Hostname())
		}
		return nil
	}
	return hc
}

func (c *Crawler) get(ctx context.Context, hc *http.Client, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	agent := c.Agent
	if agent == "" {
		agent = "HotelMail-Webseitenleser"
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9")
	return hc.Do(req)
}

// Crawl liest die Webseite ab start. problems enthält Seiten, die nicht
// gelesen werden konnten; err nur, wenn gar nichts ging.
func (c *Crawler) Crawl(ctx context.Context, start *url.URL) (pages []Page, problems []string, err error) {
	max := c.MaxPages
	if max <= 0 {
		max = 150
	}
	delay := c.Delay
	if delay == 0 {
		delay = 300 * time.Millisecond
	}
	hc := c.client(start)
	queue := []string{start.String()}
	seen := map[string]bool{start.String(): true}
	add := func(u string) {
		if u != "" && !seen[u] && len(seen) < max*4 {
			seen[u] = true
			queue = append(queue, u)
		}
	}
	for _, u := range c.sitemap(ctx, hc, start) {
		add(normalize(start, start, u))
	}
	texts := map[[32]byte]bool{}
	for len(queue) > 0 && len(pages) < max {
		if ctx.Err() != nil {
			return pages, problems, ctx.Err()
		}
		u := queue[0]
		queue = queue[1:]
		if len(pages) > 0 || len(problems) > 0 {
			select {
			case <-ctx.Done():
				return pages, problems, ctx.Err()
			case <-time.After(delay):
			}
		}
		res, err := c.get(ctx, hc, u)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", u, err))
			continue
		}
		final := res.Request.URL
		ct := strings.ToLower(res.Header.Get("Content-Type"))
		if res.StatusCode != http.StatusOK || !strings.Contains(ct, "html") {
			res.Body.Close()
			if res.StatusCode != http.StatusOK {
				problems = append(problems, fmt.Sprintf("%s: Status %d", u, res.StatusCode))
			}
			continue
		}
		title, text, links := ExtractText(io.LimitReader(res.Body, maxPageBytes))
		res.Body.Close()
		for _, l := range links {
			add(normalize(final, start, l))
		}
		if utf8.RuneCountInString(text) < 40 {
			continue
		}
		sum := sha256.Sum256([]byte(text))
		if texts[sum] { // gleiche Seite unter anderer Adresse
			continue
		}
		texts[sum] = true
		pages = append(pages, Page{URL: final.String(), Title: title, Text: text})
	}
	if len(pages) == 0 {
		if len(problems) > 0 {
			return nil, problems, fmt.Errorf("keine Seite lesbar: %s", problems[0])
		}
		return nil, problems, errors.New("auf der Webseite wurde kein lesbarer Text gefunden")
	}
	return pages, problems, nil
}

// sitemap liest /sitemap.xml (auch einen Sitemap-Index, eine Ebene tief).
func (c *Crawler) sitemap(ctx context.Context, hc *http.Client, start *url.URL) []string {
	type urlset struct {
		URLs     []string `xml:"url>loc"`
		Sitemaps []string `xml:"sitemap>loc"`
	}
	read := func(u string) urlset {
		var s urlset
		res, err := c.get(ctx, hc, u)
		if err != nil {
			return s
		}
		defer res.Body.Close()
		if res.StatusCode == http.StatusOK {
			_ = xml.NewDecoder(io.LimitReader(res.Body, maxPageBytes)).Decode(&s)
		}
		return s
	}
	root := *start
	root.Path, root.RawQuery = "/sitemap.xml", ""
	s := read(root.String())
	out := s.URLs
	for i, sm := range s.Sitemaps {
		if i >= 10 {
			break
		}
		if u, err := url.Parse(sm); err == nil && sameSite(u.Hostname(), start.Hostname()) {
			out = append(out, read(u.String()).URLs...)
		}
	}
	return out
}

// ExtractText zieht Titel, sichtbaren Text und Links aus einer HTML-Seite.
func ExtractText(r io.Reader) (title, text string, links []string) {
	doc, err := html.Parse(r)
	if err != nil {
		return "", "", nil
	}
	skip := map[string]bool{"script": true, "style": true, "noscript": true, "svg": true, "template": true, "iframe": true,
		"nav": true, "form": true, "button": true, "select": true, "head": true, "object": true, "canvas": true}
	block := map[string]bool{"p": true, "div": true, "br": true, "li": true, "tr": true, "h1": true, "h2": true, "h3": true,
		"h4": true, "h5": true, "h6": true, "section": true, "article": true, "header": true, "footer": true, "table": true,
		"ul": true, "ol": true, "dd": true, "dt": true, "blockquote": true, "address": true, "main": true, "aside": true, "td": true}
	var b strings.Builder
	// Links auch aus Menüs und anderen ausgelassenen Bereichen sammeln
	var linksOnly func(n *html.Node)
	linksOnly = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			for _, a := range n.Attr {
				if a.Key == "href" {
					links = append(links, a.Val)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			linksOnly(c)
		}
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if n.Data == "title" && title == "" && n.FirstChild != nil {
				title = strings.TrimSpace(n.FirstChild.Data)
			}
			if n.Data == "a" {
				for _, a := range n.Attr {
					if a.Key == "href" {
						links = append(links, a.Val)
					}
				}
			}
			for _, a := range n.Attr {
				if (a.Key == "aria-hidden" && a.Val == "true") || a.Key == "hidden" {
					linksOnly(n)
					return
				}
			}
			if skip[n.Data] {
				if n.Data != "head" {
					linksOnly(n)
				}
				if n.Data == "head" {
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						if c.Type == html.ElementNode && c.Data == "title" && c.FirstChild != nil && title == "" {
							title = strings.TrimSpace(c.FirstChild.Data)
						}
					}
				}
				return
			}
			if block[n.Data] {
				b.WriteString("\n")
			}
		}
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if n.Type == html.ElementNode && block[n.Data] {
			b.WriteString("\n")
		} else if n.Type == html.ElementNode && (n.Data == "a" || n.Data == "span" || n.Data == "th" || n.Data == "label") {
			b.WriteString(" ")
		}
	}
	walk(doc)
	var lines []string
	for _, l := range strings.Split(b.String(), "\n") {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(strings.Fields(title), " "), strings.Join(lines, "\n"), links
}

// Chunks zerlegt den Text einer Seite in Abschnitte von etwa size Zeichen –
// an Zeilengrenzen, damit Sätze zusammenbleiben.
func Chunks(text string, size int) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if s := strings.TrimSpace(cur.String()); utf8.RuneCountInString(s) >= 30 {
			out = append(out, s)
		}
		cur.Reset()
	}
	for _, l := range strings.Split(text, "\n") {
		for utf8.RuneCountInString(l) > size { // sehr lange Zeile: an Satzgrenze teilen
			r := []rune(l)
			cut := size
			for i := size; i > size/2; i-- {
				if r[i] == '.' || r[i] == '!' || r[i] == '?' {
					cut = i + 1
					break
				}
			}
			if cur.Len() > 0 {
				flush()
			}
			cur.WriteString(string(r[:cut]))
			flush()
			l = strings.TrimSpace(string(r[cut:]))
		}
		if cur.Len() > 0 && utf8.RuneCountInString(cur.String())+utf8.RuneCountInString(l) > size {
			flush()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n")
		}
		cur.WriteString(l)
	}
	flush()
	return out
}
