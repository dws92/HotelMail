package web

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html"
	"net/http"
	"sort"
	"strings"
	"time"
	_ "time/tzdata" // Zeitzonen auch unter Windows und im schlanken Container

	"hotelmail/internal/mailparse"
	"hotelmail/internal/risk"
	"hotelmail/internal/store"
)

// maxPrintThread: so viele Mails eines Verlaufs kommen höchstens auf den Ausdruck.
const maxPrintThread = 50

// printScript druckt nach dem Laden und bedient die Knöpfe oben. Einziges
// erlaubtes Skript der Seite (CSP mit Hash) – Mailinhalte können keins ausführen.
const printScript = `document.getElementById("hmp-print").addEventListener("click",function(){window.print()});` +
	`document.getElementById("hmp-close").addEventListener("click",function(){window.close()});` +
	`window.addEventListener("load",function(){setTimeout(function(){window.print()},300)});`

var printScriptHash = func() string {
	h := sha256.Sum256([]byte(printScript))
	return "'sha256-" + base64.StdEncoding.EncodeToString(h[:]) + "'"
}()

type printMail struct {
	m       *store.Message
	p       *mailparse.Parsed
	remote  bool // externe Bilder erlaubt
	trimmed bool // zitierter Verlauf entfernt
}

// handlePrint liefert eine Druckansicht: nur diese Mail (ohne zitierten
// Verlauf) oder den ganzen Verlauf (alle Mails des Gesprächs, neueste zuerst).
func (s *Server) handlePrint(w http.ResponseWriter, r *http.Request) {
	m, _, p, ok := s.msgOr404(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	thread := q.Get("umfang") == "verlauf"
	loc := time.Local
	if tz := q.Get("tz"); tz != "" && len(tz) < 64 {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	allowRemote := func(x *store.Message) bool {
		return s.st.IsSafeSender(r.Context(), x.FromAddr) && x.Phish < risk.Suspicious
	}
	mails := []printMail{{m: m, p: p, remote: q.Get("images") == "1" || allowRemote(m)}}
	if thread {
		list, err := s.st.Thread(r.Context(), m)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		a, err := s.access(r)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		seen := map[string]bool{m.MessageID: m.MessageID != ""}
		for _, x := range visible(a, list) {
			if x.ID == m.ID || (x.MessageID != "" && seen[x.MessageID]) || len(mails) >= maxPrintThread {
				continue // dieselbe Mail in mehreren Ordnern (z. B. Gesendet und Posteingang) nur einmal
			}
			seen[x.MessageID] = x.MessageID != ""
			xm, _, xp, err := s.loadMessage(r, x.ID)
			if err != nil {
				continue // z. B. auf dem Mailserver inzwischen gelöscht
			}
			mails = append(mails, printMail{m: xm, p: xp, remote: allowRemote(xm)})
		}
		sort.SliceStable(mails, func(i, j int) bool { return mails[i].m.Date > mails[j].m.Date })
	}
	// Zitierte frühere Mails weglassen – außer bei der ältesten Mail des Verlaufs
	// (sie kann Teile enthalten, die HotelMail nicht als eigene Mail kennt) und
	// bei Weiterleitungen (dort ist der zitierte Teil der eigentliche Inhalt).
	for i := range mails {
		if thread && i == len(mails)-1 || isForward(mails[i].m.Subject) {
			continue
		}
		np := mails[i].p.WithoutQuotes()
		mails[i].trimmed = np.HTML != mails[i].p.HTML || np.Text != mails[i].p.Text
		mails[i].p = np
	}
	img := "data:"
	all := true
	for _, x := range mails {
		all = all && x.remote
	}
	if all {
		img = "data: https: http:"
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src "+printScriptHash+"; img-src "+img+
		"; style-src 'unsafe-inline'; font-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")

	var b strings.Builder
	subject := m.Subject
	if subject == "" {
		subject = "(kein Betreff)"
	}
	fmt.Fprintf(&b, `<!DOCTYPE html><html lang="de"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><base target="_blank"><title>%s</title><style>%s</style></head><body>`,
		html.EscapeString(subject), printCSS)
	b.WriteString(`<div class="hmp-bar"><button id="hmp-print" type="button">Drucken</button><button id="hmp-close" type="button">Schließen</button>`)
	if thread {
		fmt.Fprintf(&b, `<span>Verlauf: %d Mails, neueste zuerst</span>`, len(mails))
	}
	b.WriteString(`</div>`)
	fmt.Fprintf(&b, `<div class="hmp-top"><span>%s</span><span>Gedruckt am %s von %s</span></div>`,
		html.EscapeString(s.brand(r.Context()).Name), time.Now().In(loc).Format("02.01.2006, 15:04"), html.EscapeString(userFrom(r).DisplayName))
	fmt.Fprintf(&b, `<h1>%s</h1>`, html.EscapeString(subject))
	for i, x := range mails {
		writePrintMail(&b, x, loc, i > 0)
	}
	fmt.Fprintf(&b, `<script>%s</script></body></html>`, printScript)
	_, _ = w.Write([]byte(b.String()))
}

func writePrintMail(b *strings.Builder, x printMail, loc *time.Location, sep bool) {
	m := x.m
	cls := "hmp-mail"
	if sep {
		cls += " hmp-sep"
	}
	fmt.Fprintf(b, `<section class="%s"><table class="hmp-head">`, cls)
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(b, `<tr><th>%s</th><td>%s</td></tr>`, k, html.EscapeString(v))
		}
	}
	from := m.FromAddr
	if m.FromName != "" {
		from = m.FromName + " <" + m.FromAddr + ">"
	}
	row("Von", from)
	row("An", m.To)
	row("CC", m.Cc)
	if m.Date > 0 {
		row("Datum", germanDateTime(time.Unix(m.Date, 0).In(loc)))
	}
	if sep {
		row("Betreff", m.Subject)
	}
	var atts []string
	for _, a := range x.p.Attachments {
		if !a.Inline {
			atts = append(atts, fmt.Sprintf("%s (%s)", a.Filename, humanSize(int64(a.Size))))
		}
	}
	row("Anhänge", strings.Join(atts, ", "))
	b.WriteString(`</table><div class="hmp-body">`)
	if m.Phish >= risk.Likely {
		// Phishing-Verdacht: nur als Text, Links nicht anklickbar
		t := x.p.Text
		if t == "" {
			t = mailparse.HTMLToText(x.p.HTML)
		}
		b.WriteString(`<pre class="hm-plain">` + html.EscapeString(t) + `</pre>`)
	} else {
		b.WriteString(x.p.SafeHTML())
	}
	b.WriteString(`</div>`)
	if x.trimmed {
		b.WriteString(`<p class="hmp-note">Zitierter Verlauf ausgeblendet.</p>`)
	}
	b.WriteString(`</section>`)
}

var monthsDE = [...]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}
var weekdaysDE = [...]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}

func germanDateTime(t time.Time) string {
	return fmt.Sprintf("%s, %d. %s %d, %s Uhr", weekdaysDE[t.Weekday()], t.Day(), monthsDE[t.Month()-1], t.Year(), t.Format("15:04"))
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return strings.Replace(fmt.Sprintf("%.1f MB", float64(n)/(1<<20)), ".", ",", 1)
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", (n+512)>>10)
	default:
		return fmt.Sprintf("%d Byte", n)
	}
}

// isForward: Betreff einer Weiterleitung (WG:, Fwd:, FW:, …).
func isForward(subject string) bool {
	s := strings.ToLower(strings.TrimSpace(subject))
	for _, p := range []string{"wg:", "fw:", "fwd:", "wtr:", "tr:"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// printCSS: schlicht, schwarz auf weiß; die Knopfleiste erscheint nicht auf dem Papier.
// Klassen mit „hmp-“, damit Stile aus den Mails sie möglichst nicht treffen.
const printCSS = `body{font-family:system-ui,Arial,sans-serif;font-size:14px;color:#000;background:#fff;margin:24px auto;max-width:820px;padding:0 16px}
.hmp-bar{display:flex;gap:8px;align-items:center;margin-bottom:16px;font-size:13px;color:#555}
.hmp-bar button{font:inherit;padding:6px 14px;border:1px solid #bbb;border-radius:6px;background:#f6f6f6;cursor:pointer}
.hmp-bar button:first-child{background:#2c5d8a;border-color:#2c5d8a;color:#fff}
.hmp-top{display:flex;justify-content:space-between;font-size:11px;color:#666;border-bottom:1px solid #999;padding-bottom:4px}
h1{font-size:20px;margin:14px 0 10px}
.hmp-mail.hmp-sep{border-top:2px solid #999;margin-top:22px;padding-top:12px}
table.hmp-head{border-collapse:collapse;margin:0 0 12px;font-size:13px;width:auto}
table.hmp-head th{text-align:left;font-weight:600;color:#444;padding:1px 14px 1px 0;vertical-align:top;white-space:nowrap}
table.hmp-head td{padding:1px 0;word-break:break-word}
.hmp-body{word-wrap:break-word}
.hmp-body img{max-width:100%;height:auto}
.hmp-body pre.hm-plain{white-space:pre-wrap;font-family:inherit;margin:0}
.hmp-body blockquote{border-left:3px solid #ccc;margin-left:0;padding-left:10px;color:#333}
.hmp-note{font-size:11px;color:#777;margin-top:8px}
@media print{.hmp-bar{display:none}body{margin:0;max-width:none;padding:0}a{color:inherit}table.hmp-head{break-inside:avoid}}`
