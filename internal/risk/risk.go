// Package risk schätzt ein, ob eine Mail Spam oder Phishing ist.
//
// Es ist eine Sammlung nachvollziehbarer Regeln, kein lernendes Verfahren:
// Jeder Hinweis bringt Punkte und einen Satz, der dem Mitarbeiter erklärt,
// warum gewarnt wird. 0 = unauffällig, 100 = sehr wahrscheinlich.
package risk

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/idna"
)

// Headers: die für die Einschätzung wichtigen Kopfzeilen.
type Headers struct {
	ReplyTo     string
	AuthResults string // Authentication-Results (alle, zusammengefügt)
	ReceivedSPF string
	SpamFlag    string // X-Spam-Flag
	SpamStatus  string // X-Spam-Status
	SpamScore   string // X-Spam-Score
}

// HeaderNames: welche Kopfzeilen beim Abruf mitgeholt werden.
var HeaderNames = []string{"Reply-To", "Authentication-Results", "Received-SPF", "X-Spam-Flag", "X-Spam-Status", "X-Spam-Score"}

// HeadersFrom liest die Kopfzeilen über eine Abfragefunktion (mehrfach vorhandene werden verbunden).
func HeadersFrom(values func(key string) []string) Headers {
	get := func(k string) string { return strings.Join(values(k), " ; ") }
	return Headers{
		ReplyTo: get("Reply-To"), AuthResults: get("Authentication-Results"), ReceivedSPF: get("Received-SPF"),
		SpamFlag: get("X-Spam-Flag"), SpamStatus: get("X-Spam-Status"), SpamScore: get("X-Spam-Score"),
	}
}

type Input struct {
	FromName, FromAddr string
	Subject            string
	Text               string // Klartext
	HTML               string // roh, nur für Links
	Attachments        []string
	H                  Headers
}

type Result struct {
	Phish   int      `json:"phish"` // 0–100
	Spam    int      `json:"spam"`  // 0–100
	Reasons []string `json:"reasons"`
}

// Schwellen für die Anzeige
const (
	Suspicious = 35
	Likely     = 60
)

type scorer struct {
	phish, spam int
	reasons     []string
	seen        map[string]bool
}

func (s *scorer) add(phish, spam int, reason string) {
	if s.seen[reason] {
		return
	}
	s.seen[reason] = true
	s.phish += phish
	s.spam += spam
	if reason != "" {
		s.reasons = append(s.reasons, reason)
	}
}

func clamp(v int) int {
	return max(0, min(100, v))
}

// Analyze bewertet eine Mail. Ohne HTML/Text (z. B. beim Abruf) werden nur
// Absender, Betreff, Anhänge und Kopfzeilen geprüft.
func Analyze(in Input) Result {
	s := &scorer{seen: map[string]bool{}}
	from := strings.ToLower(strings.TrimSpace(in.FromAddr))
	fromDomain := domainOf(from)
	name := strings.TrimSpace(in.FromName)

	trusted := false // Absender gehört nachweislich zur Marke
	auth := parseAuth(in.H.AuthResults + " ; " + in.H.ReceivedSPF)

	// 1. Marke im Namen, aber fremde Absenderadresse
	if b := brandIn(name); b != nil && fromDomain != "" {
		if b.owns(fromDomain) {
			trusted = auth.dmarc != "fail" && auth.spf != "fail"
		} else {
			s.add(45, 0, "Der Name nennt „"+b.label+"“, die Mail kommt aber von „"+fromDomain+"“.")
		}
	}

	// 2. E-Mail-Adresse im Namen, die nicht die echte ist
	if m := emailRe.FindString(name); m != "" && !strings.EqualFold(m, from) {
		s.add(40, 0, "Im Absendernamen steht „"+m+"“, die tatsächliche Adresse ist aber „"+from+"“.")
	}

	// 3. Nachgemachte Domain des Absenders
	if b, why := lookalike(fromDomain); b != nil {
		s.add(45, 0, "Die Absender-Domain „"+fromDomain+"“ "+why+" „"+b.domains[0]+"“.")
	}
	if strings.Contains(fromDomain, "xn--") {
		s.add(20, 0, "Die Absender-Domain enthält Sonderzeichen-Kodierung („xn--“), wie sie für Fälschungen genutzt wird.")
	}

	// 4. Antworten gehen an eine andere Domain
	if rt := strings.ToLower(emailRe.FindString(in.H.ReplyTo)); rt != "" && fromDomain != "" {
		rd := domainOf(rt)
		if registrable(rd) != registrable(fromDomain) {
			p := 12
			if brandIn(name) != nil || freemail[registrable(rd)] {
				p = 25
			}
			s.add(p, 5, "Antworten gehen nicht an den Absender, sondern an „"+rt+"“.")
		}
	}

	// 5. Absendernachweis des Mailservers (SPF/DKIM/DMARC)
	switch {
	case auth.dmarc == "fail":
		s.add(35, 20, "Der Mailserver konnte nicht bestätigen, dass die Mail wirklich von „"+fromDomain+"“ stammt (DMARC fehlgeschlagen).")
	case auth.spf == "fail":
		s.add(20, 15, "Der Absender-Server ist für „"+fromDomain+"“ nicht zugelassen (SPF fehlgeschlagen).")
	case auth.spf == "softfail":
		s.add(8, 8, "Der Absender-Server ist für „"+fromDomain+"“ nur bedingt zugelassen (SPF softfail).")
	}
	if auth.dkim == "fail" && auth.dmarc != "fail" {
		s.add(12, 8, "Die digitale Signatur der Mail ist ungültig (DKIM fehlgeschlagen).")
	}

	// 6. Urteil des Spamfilters auf dem Mailserver (z. B. SpamAssassin bei Plesk)
	if score, ok := spamScore(in.H); ok {
		switch {
		case score >= 5:
			s.add(0, 65, "Der Spamfilter des Mailservers stuft die Mail als Spam ein (Wert "+strconv.FormatFloat(score, 'f', 1, 64)+").")
		case score >= 3:
			s.add(0, 30, "Der Spamfilter des Mailservers findet die Mail auffällig (Wert "+strconv.FormatFloat(score, 'f', 1, 64)+").")
		}
	} else if strings.HasPrefix(strings.ToLower(strings.TrimSpace(in.H.SpamFlag)), "yes") ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(in.H.SpamStatus)), "yes") {
		s.add(0, 65, "Der Spamfilter des Mailservers stuft die Mail als Spam ein.")
	}

	// 7. Anhänge
	for _, a := range in.Attachments {
		la := strings.ToLower(strings.TrimSpace(a))
		ext := la[strings.LastIndex(la, ".")+1:]
		switch {
		case dangerousExt[ext]:
			s.add(50, 20, "Der Anhang „"+a+"“ ist ein ausführbares Programm oder Skript.")
		case ext == "html" || ext == "htm" || ext == "shtml" || ext == "svg":
			s.add(30, 5, "Der Anhang „"+a+"“ ist eine Webseite – so werden oft gefälschte Anmeldeseiten verschickt.")
		case ext == "docm" || ext == "xlsm" || ext == "pptm":
			s.add(30, 5, "Der Anhang „"+a+"“ ist ein Office-Dokument mit Makros.")
		}
		if doubleExtRe.MatchString(la) {
			s.add(25, 0, "Der Anhang „"+a+"“ hat eine doppelte Dateiendung.")
		}
	}

	// 8. Links
	for _, l := range links(in.HTML, in.Text) {
		host := l.host
		if net.ParseIP(strings.Trim(host, "[]")) != nil {
			s.add(20, 5, "Ein Link führt direkt auf eine IP-Adresse („"+host+"“) statt auf eine Domain.")
			continue
		}
		if b, why := lookalike(host); b != nil {
			s.add(40, 0, "Ein Link führt auf „"+host+"“ – diese Domain "+why+" „"+b.domains[0]+"“.")
		}
		if l.shown != "" && registrable(l.shown) != registrable(host) && !related(l.shown, host) && !trackers[registrable(host)] {
			s.add(30, 5, "Ein Link zeigt „"+l.shown+"“ an, führt aber auf „"+host+"“.")
		}
		if shorteners[registrable(host)] {
			s.add(8, 5, "Ein Link ist über einen Kürzungsdienst („"+registrable(host)+"“) verschleiert.")
		}
	}

	body := strings.ToLower(in.Subject + "\n" + in.Text)

	// 9. Beschwerde-Masche: angeblicher Gast meldet Diebstahl, Ungeziefer o. Ä.,
	// droht mit Polizei oder Anwalt und schickt einen Link zum „Video“/„Foto“.
	// Hinter dem Link steckt Schadsoftware oder eine gefälschte Anmeldeseite.
	complaint := 0
	for _, re := range complaintGroups {
		if re.MatchString(body) {
			complaint++
		}
	}
	var proof *link
	for _, l := range links(in.HTML, in.Text) {
		// auch Links auf die eigene Domain des Absenders zählen: die Betrüger
		// legen das „Video“ meist gleich auf ihre Wegwerf-Domain
		if trackers[registrable(l.host)] {
			continue
		}
		if fileHosts[registrable(l.host)] || fileHosts[l.host] || evidenceRe.MatchString(l.text) {
			proof = &l
			break
		}
	}
	if proof != nil && complaint > 0 {
		s.add(36+min(complaint, 3)*8, 0, "Beschwerde (z. B. Diebstahl, Ungeziefer, Polizei) mit Link zu angeblichen Beweisen auf „"+proof.host+
			"“ – eine verbreitete Masche gegen Hotels, um Schadsoftware unterzuschieben. Den Link nicht öffnen; bei echten Gästen über die Buchung nachfragen.")
	}
	if proof != nil && len(in.Attachments) == 0 && attachClaimRe.MatchString(body) {
		s.add(15, 0, "Der Text spricht von einem Anhang, die Mail hat aber keinen – stattdessen ein Link auf „"+proof.host+"“.")
	}

	// 10. Typische Formulierungen
	n := 0
	for _, re := range phishPhrases {
		if re.MatchString(body) {
			n++
		}
	}
	if n > 0 {
		s.add(min(n, 3)*9, 0, "Der Text enthält typische Phishing-Formulierungen (z. B. Konto gesperrt, Daten bestätigen, Frist).")
	}
	n = 0
	for _, re := range spamPhrases {
		if re.MatchString(body) {
			n++
		}
	}
	if n > 0 {
		s.add(0, min(n, 3)*12, "Der Text enthält typische Spam-Formulierungen.")
	}
	if subj := in.Subject; len([]rune(subj)) > 12 && strings.ToUpper(subj) == subj && strings.ToLower(subj) != subj {
		s.add(0, 10, "Der Betreff ist durchgehend in Großbuchstaben geschrieben.")
	}
	if strings.Count(in.Subject, "!") >= 3 || strings.Contains(in.Subject, "$$") || strings.Contains(in.Subject, "€€") {
		s.add(0, 10, "Der Betreff enthält auffällig viele Ausrufe- oder Geldzeichen.")
	}

	// Echte Mail der Marke mit bestandener Prüfung: Formulierungen allein
	// ("bestätigen Sie die Buchung") sind dann kein Grund zur Warnung.
	if trusted && auth.dmarc == "pass" {
		s.phish -= 30
	}
	if s.reasons == nil {
		s.reasons = []string{} // im JSON [] statt null
	}
	return Result{Phish: clamp(s.phish), Spam: clamp(s.spam), Reasons: s.reasons}
}

// --- Absendernachweis ---------------------------------------------------------

type authResult struct{ spf, dkim, dmarc string }

var authRe = regexp.MustCompile(`\b(spf|dkim|dmarc)\s*=\s*([a-z]+)`)
var spfHeaderRe = regexp.MustCompile(`^\s*(pass|fail|softfail|neutral|none|temperror|permerror)\b`)

func parseAuth(h string) authResult {
	var a authResult
	lh := strings.ToLower(h)
	for _, m := range authRe.FindAllStringSubmatch(lh, -1) {
		v := m[2]
		set := func(p *string) {
			// ein "fail" bleibt stehen, auch wenn ein weiterer Server "pass" meldet
			if *p != "fail" {
				*p = v
			}
		}
		switch m[1] {
		case "spf":
			set(&a.spf)
		case "dkim":
			set(&a.dkim)
		case "dmarc":
			set(&a.dmarc)
		}
	}
	// Received-SPF: "Fail (…)" am Anfang eines Teils
	for _, part := range strings.Split(lh, ";") {
		if m := spfHeaderRe.FindStringSubmatch(part); m != nil && a.spf == "" {
			a.spf = m[1]
		}
	}
	return a
}

var spamScoreRe = regexp.MustCompile(`(?i)(?:score|hits)\s*=\s*(-?[0-9]+(?:\.[0-9]+)?)`)

func spamScore(h Headers) (float64, bool) {
	if v := strings.TrimSpace(h.SpamScore); v != "" {
		if f, err := strconv.ParseFloat(strings.Fields(v)[0], 64); err == nil {
			return f, true
		}
	}
	if m := spamScoreRe.FindStringSubmatch(h.SpamStatus); m != nil {
		if f, err := strconv.ParseFloat(m[1], 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

// --- Marken und Domains -----------------------------------------------------

type brand struct {
	label    string
	keywords []string // im Absendernamen (ganze Wörter)
	domains  []string // echte Domains (inkl. Subdomains)
}

func (b *brand) owns(domain string) bool {
	for _, d := range b.domains {
		if domain == d || strings.HasSuffix(domain, "."+d) {
			return true
		}
	}
	return false
}

// Marken, deren Namen Betrüger in Hotellerie und Gastronomie häufig missbrauchen.
var builtin = []*brand{
	{"Booking.com", []string{"booking.com", "booking"}, []string{"booking.com", "bstatic.com"}},
	{"Expedia", []string{"expedia"}, []string{"expedia.com", "expedia.de", "expediapartnercentral.com", "expediagroup.com"}},
	{"Airbnb", []string{"airbnb"}, []string{"airbnb.com", "airbnb.de"}},
	{"HRS", []string{"hrs"}, []string{"hrs.com", "hrs.de"}},
	{"Trivago", []string{"trivago"}, []string{"trivago.com", "trivago.de"}},
	{"Tripadvisor", []string{"tripadvisor"}, []string{"tripadvisor.com", "tripadvisor.de"}},
	{"HolidayCheck", []string{"holidaycheck"}, []string{"holidaycheck.de", "holidaycheck.com"}},
	{"OpenTable", []string{"opentable"}, []string{"opentable.com", "opentable.de"}},
	{"TheFork", []string{"thefork"}, []string{"thefork.com", "thefork.de"}},
	{"Quandoo", []string{"quandoo"}, []string{"quandoo.com", "quandoo.de"}},
	{"PayPal", []string{"paypal"}, []string{"paypal.com", "paypal.de"}},
	{"Amazon", []string{"amazon"}, []string{"amazon.com", "amazon.de", "amazonaws.com", "amazonses.com", "media-amazon.com"}},
	{"Sparkasse", []string{"sparkasse"}, []string{"sparkasse.de"}},
	{"Volksbank", []string{"volksbank", "raiffeisenbank"}, []string{"volksbank.de", "vr.de"}},
	{"DHL", []string{"dhl"}, []string{"dhl.de", "dhl.com"}},
	{"Microsoft", []string{"microsoft", "office 365"}, []string{"microsoft.com", "office.com", "office365.com", "outlook.com", "live.com", "microsoftonline.com", "sharepoint.com", "office.net"}},
	{"Apple", []string{"apple", "icloud"}, []string{"apple.com", "icloud.com"}},
	{"Google", []string{"google"}, []string{"google.com", "google.de", "googleapis.com", "gstatic.com", "googleusercontent.com", "youtube.com"}},
	{"IONOS", []string{"ionos", "1&1"}, []string{"ionos.de", "ionos.com", "1und1.de"}},
	{"Telekom", []string{"telekom"}, []string{"telekom.de", "t-online.de"}},
	{"Plesk", []string{"plesk"}, []string{"plesk.com"}},
	{"SumUp", []string{"sumup"}, []string{"sumup.com", "sumup.de"}},
	{"Stripe", []string{"stripe"}, []string{"stripe.com"}},
	{"ELSTER", []string{"elster", "finanzamt"}, []string{"elster.de"}},
}

func brandIn(name string) *brand {
	n := strings.ToLower(name)
	for _, b := range current() {
		for _, k := range b.keywords {
			if containsWord(n, k) {
				return b
			}
		}
	}
	return nil
}

func containsWord(s, w string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], w)
		if j < 0 {
			return false
		}
		j += i
		before := j == 0 || !isWordRune(rune(s[j-1]))
		end := j + len(w)
		after := end == len(s) || !isWordRune(rune(s[end]))
		if before && after {
			return true
		}
		i = j + 1
	}
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

var homoglyph = strings.NewReplacer("0", "o", "1", "l", "3", "e", "5", "s", "rn", "m", "vv", "w", "-", "")

// lookalike: Domain ahmt eine Marken-Domain nach (b00king.com, booking-secure.com, booking.com.xyz.ru).
func lookalike(host string) (*brand, string) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return nil, ""
	}
	for _, b := range current() {
		if b.owns(host) {
			return nil, ""
		}
	}
	if u, err := idna.ToUnicode(host); err == nil && u != host {
		host = u // Punycode → lesbare Form für den Vergleich
	}
	reg := registrable(host)
	for _, b := range current() {
		for _, d := range b.domains {
			bname := strings.SplitN(d, ".", 2)[0]
			if len(bname) < 5 {
				continue // "hrs", "dhl" … zu kurz für sichere Vergleiche
			}
			if strings.Contains(host, d+".") || strings.Contains(host, d+"-") {
				return b, "gibt sich als"
			}
			label := strings.SplitN(reg, ".", 2)[0]
			if label == bname {
				continue // gleicher Name unter anderer Endung: zu unsicher für eine Warnung
			}
			norm := homoglyph.Replace(label)
			if norm == bname {
				return b, "imitiert mit vertauschten Zeichen"
			}
			// Tippfehler-Domains: bei kurzen Namen nur 1 Zeichen Abstand
			maxDist := 1
			if len(bname) >= 7 {
				maxDist = 2
			}
			if len(bname) >= 6 && levenshtein(label, bname) <= maxDist {
				return b, "ähnelt auffällig"
			}
			if len(bname) >= 6 && strings.Contains(norm, bname) {
				return b, "enthält den Markennamen, gehört aber nicht zu"
			}
		}
	}
	return nil, ""
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			c := 1
			if ra[i-1] == rb[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

var twoPartTLD = map[string]bool{"co.uk": true, "org.uk": true, "com.au": true, "co.at": true, "or.at": true, "gv.at": true, "com.br": true, "co.jp": true, "com.tr": true, "co.nz": true}

// registrable: die "eigentliche" Domain (mail.booking.com → booking.com).
func registrable(host string) string {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	parts := strings.Split(host, ".")
	if len(parts) <= 2 {
		return host
	}
	last2 := strings.Join(parts[len(parts)-2:], ".")
	if twoPartTLD[last2] && len(parts) >= 3 {
		return strings.Join(parts[len(parts)-3:], ".")
	}
	return last2
}

// related: zwei Domains gehören erkennbar zusammen (gleiche Marke).
func related(a, b string) bool {
	for _, br := range current() {
		if br.owns(a) && br.owns(b) {
			return true
		}
	}
	return false
}

func domainOf(addr string) string {
	if i := strings.LastIndex(addr, "@"); i >= 0 {
		return strings.ToLower(strings.Trim(addr[i+1:], "> "))
	}
	return ""
}

var emailRe = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
var doubleExtRe = regexp.MustCompile(`\.(pdf|docx?|xlsx?|jpe?g|png|txt)\.(exe|scr|js|vbs|bat|cmd|com|pif|lnk|hta|html?|zip|iso)$`)

var dangerousExt = map[string]bool{"exe": true, "scr": true, "js": true, "jse": true, "vbs": true, "vbe": true, "bat": true, "cmd": true,
	"com": true, "pif": true, "msi": true, "lnk": true, "hta": true, "iso": true, "img": true, "ps1": true, "jar": true, "wsf": true}

var freemail = map[string]bool{"gmail.com": true, "googlemail.com": true, "outlook.com": true, "hotmail.com": true, "live.com": true,
	"yahoo.com": true, "gmx.de": true, "gmx.net": true, "web.de": true, "t-online.de": true, "aol.com": true, "icloud.com": true, "proton.me": true, "protonmail.com": true, "mail.ru": true, "yandex.ru": true}

// Klickzähler von Newsletter-Diensten: Linktext und Ziel weichen dort normal ab.
var trackers = map[string]bool{"list-manage.com": true, "mailchimp.com": true, "mcusercontent.com": true, "sendgrid.net": true,
	"mandrillapp.com": true, "mailjet.com": true, "mjt.lu": true, "rs6.net": true, "hubspotlinks.com": true, "hs-sites.com": true,
	"awstrack.me": true, "cleverreach.com": true, "newsletter2go.com": true, "sendinblue.com": true, "brevo.com": true, "sendibt3.com": true,
	"klaviyo.com": true, "klclick.com": true, "mlsend.com": true, "mailerlite.com": true, "rapidmail.de": true, "emsend.de": true,
	"exacttarget.com": true, "sfmc-content.com": true, "createsend.com": true, "cmail19.com": true, "cmail20.com": true, "safelinks.protection.outlook.com": true}

var shorteners = map[string]bool{"bit.ly": true, "tinyurl.com": true, "t.co": true, "goo.gl": true, "ow.ly": true, "is.gd": true,
	"buff.ly": true, "cutt.ly": true, "rebrand.ly": true, "shorturl.at": true, "rb.gy": true, "t.ly": true, "tiny.cc": true}

// Beschwerde-Masche: jede Gruppe zählt einmal (Diebstahl, Ungeziefer, Drohung, Aufnahme).
var complaintGroups = compileAll(
	`diebstahl|gestohlen|entwendet|bestohlen|(war|ist|sind)\s+(es\s+|sie\s+)?(verschwunden|nicht\s+mehr\s+(da|auffindbar))|weggenommen|in\s+die\s+tasche|`+
		`(nahm|genommen|mitgenommen|eingesteckt)\b.{0,40}(telefon|handy|smartphone|geldbörse|portemonnaie|uhr|schmuck|laptop|tablet|kamera)|stolen|theft|missing\s+from\s+my\s+room`,
	`kakerlake|schabe[n]?\b|bettwanze|ungeziefer|ratte[n]?\b|mäuse|schimmel|lebensmittelvergiftung|cockroach|bed\s?bugs?|\brats?\b|food\s+poisoning`,
	`polizei|strafanzeige|anzeige\s+(zu\s+)?erstatten|anzuzeigen|anwalt|rechtliche\s+schritte|schadensersatz|police|lawyer|attorney|legal\s+action`,
	`aufgezeichnet|aufzeichnet|aufnahme|überwachungs|kamera|bewegungserkennung|recorded|footage|camera`,
	`namen\s+(der|des|dieser|dieses)\s+(person|mitarbeiter\w*|reinigungskraft|angestellten|zimmermädchen)|wert\s+(zu\s+)?erstatten|`+
		`(entschädigung|schadenersatz|erstattung)\s+(fordern|verlangen|erwarten)|name\s+of\s+the\s+(employee|staff|cleaner)|compensation`,
)

// Linktext, der angebliche Beweise verspricht
var evidenceRe = regexp.MustCompile(`(?i)video|clip|foto|bild(er)?\b|aufnahme|beweis|screenshot|herunterladen|download|ansehen|photo|picture|evidence|footage|view\s+file`)

// Text behauptet einen Anhang
var attachClaimRe = regexp.MustCompile(`(?i)im\s+anhang|angehängt|beigefügt|anbei|attached|attachment`)

// Dateiablagen und Baukasten-Seiten, über die solche „Beweise“ verlinkt werden
var fileHosts = map[string]bool{"drive.google.com": true, "docs.google.com": true, "sites.google.com": true, "dropbox.com": true,
	"wetransfer.com": true, "we.tl": true, "1drv.ms": true, "onedrive.live.com": true, "sharepoint.com": true, "mega.nz": true,
	"mediafire.com": true, "box.com": true, "icloud.com": true, "pages.dev": true, "workers.dev": true, "r2.dev": true,
	"netlify.app": true, "vercel.app": true, "github.io": true, "glitch.me": true, "web.app": true, "firebaseapp.com": true,
	"firebasestorage.googleapis.com": true, "storage.googleapis.com": true, "blogspot.com": true, "weebly.com": true,
	"wixsite.com": true, "canva.site": true, "notion.site": true, "filemail.com": true, "sendspace.com": true, "gofile.io": true}

var phishPhrases = compileAll(
	`konto\s+(wurde\s+|ist\s+)?(gesperrt|eingeschränkt|deaktiviert)`,
	`(bestätigen|verifizieren|aktualisieren)\s+sie\s+(ihre?|das|die)\s+(daten|identität|konto|zahlungs|kreditkart|anmelde|login|bankverbindung)`,
	`innerhalb\s+(von\s+)?(24|48|72)\s+stunden`,
	`ungewöhnliche\s+(aktivität|anmeldung)`,
	`(passwort|kennwort)\s+(läuft|ist)\s+(bald\s+)?ab`,
	`kreditkart\w*\s+(des\s+gastes\s+)?(ist\s+|wurde\s+)?(ungültig|abgelehnt|gesperrt)`,
	`(reservierung|buchung|unterkunft|inserat)\s+(wird|wurde)\s+(storniert|gesperrt|deaktiviert),?\s+(wenn|falls|sofern)`,
	`verify\s+your\s+(account|identity|payment)`,
	`account\s+(has\s+been\s+)?(suspended|locked|limited)`,
	`update\s+your\s+(payment|billing|card)`,
	`unusual\s+(sign-?in|activity)`,
	`within\s+(24|48)\s+hours`,
)

var spamPhrases = compileAll(
	`sie\s+haben\s+(gewonnen|einen\s+preis)`, `you\s+(have\s+)?won`, `gewinnspiel`, `casino`, `viagra|cialis`,
	`bitcoin|krypto-?(investment|gewinn)|crypto\s+investment`, `erbschaft|inheritance`, `100\s*%\s*(kostenlos|gratis|free)`,
	`schnell\s+reich|get\s+rich`, `abnehmen\s+ohne`, `seo\s+(services|ranking)`, `first\s+page\s+of\s+google`,
)

func compileAll(p ...string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(p))
	for i, s := range p {
		out[i] = regexp.MustCompile(`(?i)` + s)
	}
	return out
}

// --- Links ------------------------------------------------------------------

type link struct {
	host  string
	shown string // Domain, die im Linktext steht (falls er wie eine Adresse aussieht)
	text  string // Linktext bzw. bei nackten Adressen im Text die Worte davor (klein geschrieben)
}

var shownDomainRe = regexp.MustCompile(`(?i)^(?:https?://)?(?:www\.)?((?:[a-z0-9-]+\.)+[a-z]{2,})(?:[/:?#].*)?$`)
var textURLRe = regexp.MustCompile(`(?i)https?://[^\s<>"')\]]+`)

const maxLinks = 200

func links(rawHTML, text string) []link {
	var out []link
	seen := map[string]bool{}
	addHost := func(href, shownText string) {
		u, err := url.Parse(strings.TrimSpace(href))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return
		}
		u, _ = unwrapURL(u) // Schutz-Links (Sophos, Safe Links …): das echte Ziel prüfen
		l := link{host: strings.ToLower(u.Hostname()), text: strings.ToLower(shownText)}
		if m := shownDomainRe.FindStringSubmatch(strings.TrimSpace(shownText)); m != nil {
			l.shown = strings.ToLower(m[1])
		}
		key := l.host + "|" + l.shown
		if seen[key] || len(out) >= maxLinks {
			// gleiches Ziel: Linktext ergänzen (z. B. „Video herunterladen“ beim zweiten Link)
			for i := range out {
				if out[i].host+"|"+out[i].shown == key && len(out[i].text) < 300 {
					out[i].text += " " + l.text
				}
			}
			return
		}
		seen[key] = true
		out = append(out, l)
	}
	if rawHTML != "" {
		z := html.NewTokenizer(strings.NewReader(rawHTML))
		var href string
		var txt strings.Builder
		inA := false
		for {
			tt := z.Next()
			if tt == html.ErrorToken {
				break
			}
			switch tt {
			case html.StartTagToken:
				tn, hasAttr := z.TagName()
				if string(tn) == "a" {
					href, inA = "", true
					txt.Reset()
					for hasAttr {
						var k, v []byte
						k, v, hasAttr = z.TagAttr()
						if string(k) == "href" {
							href = string(v)
						}
					}
				}
			case html.TextToken:
				if inA && txt.Len() < 300 {
					txt.Write(z.Text())
				}
			case html.EndTagToken:
				if tn, _ := z.TagName(); string(tn) == "a" && inA {
					addHost(href, txt.String())
					inA = false
				}
			}
		}
	}
	for _, ix := range textURLRe.FindAllStringIndex(text, maxLinks) {
		before := text[max(0, ix[0]-80):ix[0]] // „Video ansehen: https://…“
		addHost(text[ix[0]:ix[1]], before)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].shown != "" && out[j].shown == "" })
	return out
}

// Brand: ein bekannter Absender (Marke, Lieferant, Bank …) mit seinen echten Domains.
// Steht einer der Namen im Absendernamen, muss die Mail von einer dieser Domains kommen.
type Brand struct {
	Name     string   `json:"name"`
	Keywords []string `json:"keywords"` // weitere Namen im Absender (der Name selbst zählt immer)
	Domains  []string `json:"domains"`
}

// Builtin: die fest eingebaute Liste (zur Anzeige in den Einstellungen).
func Builtin() []Brand {
	out := make([]Brand, len(builtin))
	for i, b := range builtin {
		out[i] = Brand{Name: b.label, Keywords: append([]string(nil), b.keywords...), Domains: append([]string(nil), b.domains...)}
	}
	return out
}

var active atomic.Pointer[[]*brand]

func current() []*brand {
	if p := active.Load(); p != nil {
		return *p
	}
	return builtin
}

// SetCustom ergänzt die eingebaute Liste um eigene Einträge. Ein Eintrag mit
// dem Namen einer eingebauten Marke erweitert diese (weitere echte Domains
// oder Namen), statt sie zu ersetzen. Die Werte müssen geprüft sein (CleanBrand).
func SetCustom(custom []Brand) {
	list := make([]*brand, 0, len(builtin)+len(custom))
	byName := map[string]*brand{}
	for _, b := range builtin {
		c := &brand{label: b.label, keywords: append([]string(nil), b.keywords...), domains: append([]string(nil), b.domains...)}
		list = append(list, c)
		byName[strings.ToLower(b.label)] = c
	}
	for _, cb := range custom {
		kw := appendNew([]string{strings.ToLower(cb.Name)}, cb.Keywords...) // der Name selbst zählt immer
		if b := byName[strings.ToLower(cb.Name)]; b != nil {
			b.keywords = appendNew(b.keywords, kw...)
			b.domains = appendNew(b.domains, cb.Domains...)
			continue
		}
		b := &brand{label: cb.Name, keywords: kw, domains: append([]string(nil), cb.Domains...)}
		list = append(list, b)
		byName[strings.ToLower(cb.Name)] = b
	}
	active.Store(&list)
}

func appendNew(dst []string, vals ...string) []string {
	for _, v := range vals {
		found := false
		for _, d := range dst {
			if d == v {
				found = true
				break
			}
		}
		if !found {
			dst = append(dst, v)
		}
	}
	return dst
}

const (
	MaxBrands       = 300
	maxBrandName    = 60
	maxBrandItems   = 20
	minKeywordRunes = 3
)

// CleanBrand prüft und vereinheitlicht einen eigenen Eintrag. Domains dürfen
// auch als Adresse oder Link eingegeben werden ("info@firma.de", "https://www.firma.de/").
func CleanBrand(b Brand) (Brand, error) {
	var out Brand
	out.Name = strings.Join(strings.Fields(b.Name), " ")
	if out.Name == "" {
		return out, errors.New("Bitte einen Namen angeben.")
	}
	if utf8.RuneCountInString(out.Name) > maxBrandName || hasControl(out.Name) {
		return out, errors.New("Der Name darf höchstens 60 Zeichen lang sein.")
	}
	if len(b.Keywords) > maxBrandItems || len(b.Domains) > maxBrandItems {
		return out, errors.New("Höchstens 20 Namen und 20 Domains pro Eintrag.")
	}
	for _, k := range b.Keywords {
		k = strings.ToLower(strings.Join(strings.Fields(k), " "))
		if k == "" {
			continue
		}
		if utf8.RuneCountInString(k) < minKeywordRunes || utf8.RuneCountInString(k) > maxBrandName || hasControl(k) {
			return out, fmt.Errorf("„%s“: Namen müssen 3 bis 60 Zeichen lang sein.", k)
		}
		out.Keywords = appendNew(out.Keywords, k)
	}
	if len(out.Keywords) == 0 && utf8.RuneCountInString(out.Name) < minKeywordRunes {
		return out, errors.New("Der Name ist zu kurz für die Prüfung – bitte mindestens 3 Zeichen oder eigene Namen angeben.")
	}
	for _, d := range b.Domains {
		if strings.TrimSpace(d) == "" {
			continue
		}
		n, err := cleanDomain(d)
		if err != nil {
			return out, err
		}
		out.Domains = appendNew(out.Domains, n)
	}
	if len(out.Domains) == 0 {
		return out, errors.New("Bitte mindestens eine echte Domain angeben, z. B. firma.de.")
	}
	return out, nil
}

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func cleanDomain(raw string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.Index(d, "://"); i >= 0 {
		d = d[i+3:]
	}
	if i := strings.LastIndex(d, "@"); i >= 0 {
		d = d[i+1:]
	}
	if i := strings.IndexAny(d, "/?#:"); i >= 0 {
		d = d[:i]
	}
	d = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(d, "*."), "www."), ".")
	bad := fmt.Errorf("„%s“ ist keine gültige Domain (Beispiel: firma.de).", strings.TrimSpace(raw))
	if a, err := idna.Lookup.ToASCII(d); err == nil {
		d = a // Umlaut-Domains so speichern, wie sie in Mails ankommen (xn--…)
	} else {
		return "", bad
	}
	if !strings.Contains(d, ".") || len(d) > 253 || net.ParseIP(d) != nil {
		return "", bad
	}
	for _, part := range strings.Split(d, ".") {
		if part == "" || strings.HasPrefix(part, "-") || strings.HasSuffix(part, "-") {
			return "", bad
		}
		for _, r := range part {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return "", bad
			}
		}
	}
	return d, nil
}

// Freemail: Domain eines allgemeinen Mail-Anbieters (gmail.com, web.de …) – dort
// steht die Domain nicht für eine Firma, also nie die ganze Domain sperren.
func Freemail(domain string) bool { return freemail[registrable(strings.ToLower(domain))] }
