// hotelmail-demo startet HotelMail komplett im Arbeitsspeicher – mit einem
// Test-IMAP-Server voller Beispielmails und einem Test-SMTP-Server.
// Zum Ausprobieren, ohne ein echtes Postfach anzubinden:
//
//	go run ./cmd/hotelmail-demo      ->  http://127.0.0.1:8080  (demo / demo-passwort)
package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/emersion/go-smtp"

	"hotelmail/internal/archive"
	"hotelmail/internal/auth"
	"hotelmail/internal/imapx"
	"hotelmail/internal/secret"
	"hotelmail/internal/store"
	"hotelmail/internal/web"
)

type sample struct {
	folder, fromName, from, subject, body string
	daysAgo                               int
	seen, flagged                         bool
	attach                                string
	html                                  bool
}

var samples = []sample{
	// typische Phishing-Mail an Hotels: Name "Booking.com", aber fremde Domain und täuschender Link
	{"INBOX", "Booking.com", "service@booking-guest-verify.com", "Dringend: Kreditkarte des Gastes ungültig – Reservierung 5521",
		`<p>Sehr geehrter Partner,</p><p>die Kreditkarte des Gastes ist ungültig. Bitte bestätigen Sie Ihre Zahlungsdaten innerhalb von 24 Stunden, ` +
			`sonst wird die Reservierung storniert.</p><p><a href="http://booking-guest-verify.com/extranet/login">https://admin.booking.com/hotel/hoteladmin</a></p>` +
			`<p>Ihr Booking.com Partner Service</p>`, 0, false, false, "", true},
	{"Spam", "Gewinnspiel-Team", "win@prize-center.example", "SIE HABEN GEWONNEN!!!", "Herzlichen Glückwunsch, Sie haben gewonnen! 100% kostenlos – jetzt Casino-Bonus sichern.", 1, false, false, "", false},
	{"INBOX", "Booking.com", "noreply@booking.com", "Neue Buchung: 4711-2024 (Familie Müller)", "Neue Reservierung\n\nGast: Familie Müller\nAnreise: 24.12.2024\nAbreise: 27.12.2024\nZimmer: Doppelzimmer Seeblick + Zustellbett\nPreis: 642,00 EUR\n\nBemerkung: Wir reisen mit Hund an.", 0, false, false, "", false},
	{"INBOX", "Jürgen Schröder", "j.schroeder@example.org", "Anfrage Hochzeitsfeier im Mai", "<p>Guten Tag,</p><p>wir möchten am <b>17. Mai 2025</b> unsere Hochzeit mit ca. <b>80 Gästen</b> bei Ihnen feiern. Haben Sie an diesem Tag den Festsaal frei? Wir benötigen außerdem 12 Doppelzimmer.</p><p>Bitte senden Sie uns ein Angebot inkl. Menüvorschlägen (davon 6 vegetarisch, 2 glutenfrei).</p><p>Viele Grüße<br>Jürgen Schröder</p><img src=\"https://tracker.example/pixel.gif\" width=1 height=1>", 0, false, true, "", true},
	{"INBOX", "Getränke Mayer GmbH", "rechnung@getraenke-mayer.de", "Ihre Rechnung Nr. 2024-1188", "Sehr geehrte Damen und Herren,\n\nanbei erhalten Sie die Rechnung für die Lieferung vom 02.12.2024.\n\nMit freundlichen Grüßen\nBuchhaltung", 1, false, false, "Rechnung-2024-1188.pdf", false},
	{"INBOX", "Sarah Klein", "sarah.klein@example.com", "Tischreservierung Samstag 19 Uhr", "Hallo,\n\nich würde gerne für Samstag um 19 Uhr einen Tisch für 6 Personen reservieren. Ein Gast hat eine Nussallergie.\n\nDanke!\nSarah Klein", 1, true, false, "", false},
	{"INBOX", "Expedia Partner Central", "noreply@expediapartnercentral.com", "Stornierung Buchung 88213", "Die folgende Buchung wurde storniert:\n\nGast: Peter Weber\nAnreise: 10.01.2025\nStornogebühr: 0,00 EUR", 2, true, false, "", false},
	{"INBOX", "Thomas Becker", "t.becker@firma-becker.de", "AW: AW: Tagung 3 Tage März – Angebot gewünscht", "Sehr geehrte Frau Rezeption,\n\nvielen Dank für das Angebot. Zwei Fragen noch: Ist ein zweiter Beamer möglich, und können wir die Zimmer bis 14 Uhr behalten? Wir müssen bis Freitag zusagen.\n\nThomas Becker\nFirma Becker\n\n> Gerne bieten wir Ihnen an: Seminarraum „Seeblick“, Vollpension, 189,00 EUR p. P./Tag …", 3, true, true, "", false},
	{"Archiv/2024", "Thomas Becker", "t.becker@firma-becker.de", "Tagung 3 Tage März – Angebot gewünscht", "Sehr geehrte Damen und Herren,\n\nfür unsere Vertriebstagung (25 Personen) vom 11.–13. März suchen wir einen Seminarraum mit Beamer sowie Vollpension. Bitte senden Sie uns ein Angebot.\n\nThomas Becker\nFirma Becker", 12, true, false, "", false},
	{"Gesendet", "Hotel Seeblick", "info@seeblick-demo.de", "AW: Tagung 3 Tage März – Angebot gewünscht", "Sehr geehrter Herr Becker,\n\ngerne bieten wir Ihnen an: Seminarraum „Seeblick“ mit Beamer und Flipchart, Vollpension inkl. Kaffeepausen, 189,00 EUR pro Person und Tag.\n\nHerzliche Grüße\nIhr Team vom Hotel Seeblick", 11, true, false, "", false},
	{"INBOX", "Lisa Hoffmann", "lisa.hoffmann@example.net", "Bewerbung als Köchin", "Sehr geehrte Damen und Herren,\n\nhiermit bewerbe ich mich als Köchin ab der Wintersaison. Lebenslauf und Zeugnisse finden Sie im Anhang.\n\nMit freundlichen Grüßen\nLisa Hoffmann", 4, true, false, "Lebenslauf-Hoffmann.pdf", false},
	{"INBOX", "Michael Schulz", "m.schulz@example.de", "Beschwerde: Lärm in Zimmer 214", "Guten Tag,\n\nleider war es in der Nacht vom Freitag auf Samstag sehr laut (Feier im Nebenzimmer). Wir haben kaum geschlafen. Ich bitte um eine Stellungnahme.\n\nMichael Schulz", 5, true, false, "", false},
	{"INBOX", "Hotel-Newsletter", "news@hotelfach.example", "Branchen-News: Trends 2025 in der Hotellerie", "Die wichtigsten Trends: Digitalisierung, Nachhaltigkeit, Fachkräftemangel …", 6, true, false, "", false},
	{"Archiv/2024", "Anna Fischer", "anna.fischer@example.com", "Gutschein Wellness-Wochenende", "Hallo,\n\nich möchte einen Gutschein für ein Wellness-Wochenende (2 Nächte, Halbpension, Massage) verschenken. Ist das möglich?\n\nAnna Fischer", 40, true, false, "", false},
	{"Archiv/2024", "Stadtwerke", "service@stadtwerke.example", "Abschlagsrechnung Strom", "Ihre neue Abschlagsrechnung liegt im Kundenportal bereit.", 60, true, false, "Abschlag-Strom.pdf", false},
	{"Archiv/2024", "Familie Wagner", "wagner.family@example.org", "Danke für den schönen Urlaub!", "Liebes Team,\n\nvielen Dank für die tolle Woche! Das Frühstück war super und die Kinder lieben den Pool. Wir kommen nächstes Jahr wieder.\n\nFamilie Wagner", 120, true, true, "", false},
	{"Archiv/2023", "Booking.com", "noreply@booking.com", "Neue Buchung: 3398-2023 (Herr Richter)", "Neue Reservierung\n\nGast: Klaus Richter\nAnreise: 03.08.2023\nAbreise: 05.08.2023\nZimmer: Einzelzimmer Bergblick", 400, true, false, "", false},
	{"Gesendet", "Hotel Seeblick", "info@seeblick-demo.de", "AW: Gutschein Wellness-Wochenende", "Liebe Frau Fischer,\n\ngerne stellen wir Ihnen den Gutschein aus. Der Preis beträgt 389,00 EUR.\n\nHerzliche Grüße\nIhr Team vom Hotel Seeblick", 39, true, false, "", false},
}

// Gesprächsverläufe der Demo: feste Message-IDs und References, damit
// zusammengehörige Mails in verschiedenen Ordnern verbunden werden.
var threads = map[string]struct{ id, refs, extra, to string }{
	"Tagung 3 Tage März – Angebot gewünscht":         {id: "tagung1@demo"},
	"AW: Tagung 3 Tage März – Angebot gewünscht":     {id: "tagung2@demo", refs: "<tagung1@demo>", to: "Thomas Becker <t.becker@firma-becker.de>"},
	"AW: AW: Tagung 3 Tage März – Angebot gewünscht": {id: "tagung3@demo", refs: "<tagung1@demo> <tagung2@demo>", extra: "X-Priority: 1 (Highest)\r\nImportance: high\r\n"},
	"Gutschein Wellness-Wochenende":                  {id: "gutschein1@demo"},
	"Neue Buchung: 4711-2024 (Familie Müller)":       {id: "buchung4711@demo", extra: "Authentication-Results: mx.seeblick-demo.de; spf=pass smtp.mailfrom=booking.com; dkim=pass header.d=booking.com; dmarc=pass\r\n"},
	"Dringend: Kreditkarte des Gastes ungültig – Reservierung 5521": {id: "phish5521@demo",
		extra: "Authentication-Results: mx.seeblick-demo.de; spf=fail smtp.mailfrom=booking-guest-verify.com; dmarc=fail (p=none)\r\nReply-To: Booking Partner <booking.partner.service@gmail.com>\r\n"},
	"SIE HABEN GEWONNEN!!!":             {id: "spam1@demo", extra: "X-Spam-Flag: YES\r\nX-Spam-Status: Yes, score=8.4 required=5.0\r\n"},
	"AW: Gutschein Wellness-Wochenende": {id: "gutschein2@demo", refs: "<gutschein1@demo>", to: "Anna Fischer <anna.fischer@example.com>"},
}

func build(s sample, date time.Time) string {
	var b bytes.Buffer
	id := fmt.Sprintf("%d@demo", rand.Int63())
	th, ok := threads[s.subject]
	if ok {
		id = th.id
	}
	to := "Hotel Seeblick <info@seeblick-demo.de>"
	if ok && th.to != "" {
		to = th.to // von uns gesendet: an den Gast
	}
	fmt.Fprintf(&b, "From: %s <%s>\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s>\r\nMIME-Version: 1.0\r\n",
		mimeWord(s.fromName), s.from, to, mimeWord(s.subject), date.Format(time.RFC1123Z), id)
	if ok && th.refs != "" {
		f := strings.Fields(th.refs)
		fmt.Fprintf(&b, "In-Reply-To: %s\r\nReferences: %s\r\n", f[len(f)-1], th.refs)
	}
	if ok {
		b.WriteString(th.extra)
	}
	ct := "text/plain"
	if s.html {
		ct = "text/html"
	}
	if s.attach == "" {
		fmt.Fprintf(&b, "Content-Type: %s; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s\r\n", ct, s.body)
		return b.String()
	}
	fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=XYZ\r\n\r\n--XYZ\r\nContent-Type: %s; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s\r\n", ct, s.body)
	fmt.Fprintf(&b, "--XYZ\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"%s\"\r\nContent-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQKJcOkw7zDtsOfCjEgMCBvYmoKPDwvVHlwZS9DYXRhbG9nPj4KZW5kb2JqCnRyYWlsZXIKPDwvUm9vdCAxIDAgUj4+CiUlRU9GCg==\r\n--XYZ--\r\n", s.attach)
	return b.String()
}

func mimeWord(s string) string {
	for _, r := range s {
		if r > 127 {
			return "=?utf-8?b?" + b64(s) + "?="
		}
	}
	return s
}

func b64(s string) string {
	const tbl = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	src := []byte(s)
	var out []byte
	for i := 0; i < len(src); i += 3 {
		var n uint32
		k := min(3, len(src)-i)
		for j := 0; j < 3; j++ {
			n <<= 8
			if j < k {
				n |= uint32(src[i+j])
			}
		}
		for j := 0; j < 4; j++ {
			if j <= k {
				out = append(out, tbl[(n>>(18-6*uint(j)))&63])
			} else {
				out = append(out, '=')
			}
		}
	}
	return string(out)
}

type sinkSession struct{ log *slog.Logger }

func (s *sinkSession) Reset()                               {}
func (s *sinkSession) Logout() error                        { return nil }
func (s *sinkSession) Mail(string, *smtp.MailOptions) error { return nil }
func (s *sinkSession) Rcpt(to string, _ *smtp.RcptOptions) error {
	s.log.Info("Demo-SMTP: Mail an", "empfänger", to)
	return nil
}
func (s *sinkSession) Data(r io.Reader) error { _, err := io.Copy(io.Discard, r); return err }

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	listen := os.Getenv("HM_LISTEN")
	if listen == "" {
		listen = "127.0.0.1:8080"
	}

	// IMAP-Server mit Beispielmails
	mem := imapmemserver.New()
	user := imapmemserver.NewUser("hotel", "demo")
	mem.AddUser(user)
	for _, f := range []string{"INBOX", "Archiv", "Archiv/2023", "Archiv/2024", "Entwürfe", "Gesendet", "Papierkorb", "Spam", "Lieferanten", "Bewerbungen"} {
		_ = user.Create(f, nil)
	}
	// zweites Postfach (Restaurant): Absenderwahl beim Schreiben
	rest := imapmemserver.NewUser("restaurant", "demo")
	mem.AddUser(rest)
	for _, f := range []string{"INBOX", "Entwürfe", "Gesendet", "Papierkorb", "Spam"} {
		_ = rest.Create(f, nil)
	}
	isrv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapUIDPlus: {}},
		InsecureAuth: true,
	})
	iln, _ := net.Listen("tcp", "127.0.0.1:0")
	go isrv.Serve(iln)
	c, err := imapclient.DialInsecure(iln.Addr().String(), nil)
	if err != nil {
		panic(err)
	}
	_ = c.Login("hotel", "demo").Wait()
	now := time.Now()
	for i := len(samples) - 1; i >= 0; i-- {
		s := samples[i]
		date := now.Add(-time.Duration(s.daysAgo)*24*time.Hour - time.Duration(i)*47*time.Minute)
		raw := build(s, date)
		var flags []imap.Flag
		if s.seen {
			flags = append(flags, imap.FlagSeen)
		}
		if s.flagged {
			flags = append(flags, imap.FlagFlagged)
		}
		cmd := c.Append(s.folder, int64(len(raw)), &imap.AppendOptions{Flags: flags, Time: date})
		io.WriteString(cmd, raw)
		cmd.Close()
		cmd.Wait()
	}
	c.Close()
	if rc, err := imapclient.DialInsecure(iln.Addr().String(), nil); err == nil {
		_ = rc.Login("restaurant", "demo").Wait()
		raw := strings.ReplaceAll("From: Familie Brandt <brandt@example.org>\nTo: restaurant@seeblick-demo.de\nSubject: Tisch für Samstag\n"+
			"Date: "+now.Add(-3*time.Hour).Format(time.RFC1123Z)+"\nMessage-ID: <tisch-1@example.org>\nContent-Type: text/plain; charset=utf-8\n\n"+
			"Guten Tag,\n\nhaben Sie am Samstag um 19 Uhr einen Tisch für 4 Personen frei?\n\nViele Grüße\nFamilie Brandt\n", "\n", "\r\n")
		cmd := rc.Append("INBOX", int64(len(raw)), &imap.AppendOptions{Time: now.Add(-3 * time.Hour)})
		io.WriteString(cmd, raw)
		cmd.Close()
		cmd.Wait()
		rc.Close()
	}

	// SMTP-Server, der Mails nur protokolliert
	ssrv := smtp.NewServer(smtp.BackendFunc(func(*smtp.Conn) (smtp.Session, error) { return &sinkSession{log: log}, nil }))
	ssrv.Domain = "localhost"
	sln, _ := net.Listen("tcp", "127.0.0.1:0")
	go ssrv.Serve(sln)

	// Datenbank, Benutzer, Postfach, Absender
	dir, _ := os.MkdirTemp("", "hotelmail-demo")
	defer os.RemoveAll(dir)
	st, err := store.Open(filepath.Join(dir, "demo.db"))
	if err != nil {
		panic(err)
	}
	box, _ := secret.New(make([]byte, 32))
	st.SetCipher(box)
	ctx := context.Background()
	ih, ip, _ := net.SplitHostPort(iln.Addr().String())
	sh, sp, _ := net.SplitHostPort(sln.Addr().String())
	ipn, _ := strconv.Atoi(ip)
	spn, _ := strconv.Atoi(sp)
	acc := &store.Account{Name: "Hotel Seeblick", Email: "info@seeblick-demo.de", IMAPHost: ih, IMAPPort: ipn, IMAPSecurity: "none",
		IMAPUser: "hotel", IMAPPass: box.Seal("demo"), SMTPHost: sh, SMTPPort: spn, SMTPSecurity: "none"}
	acc.ID, _ = st.CreateAccount(ctx, acc)
	hash, _ := auth.HashPassword("demo-passwort")
	demoID, _ := st.CreateUser(ctx, "demo", "Anna Rezeption", hash, "admin")
	st.UpdateProfile(ctx, demoID, "Anna Rezeption", "Empfangsleitung", "01234 5678-10", "")
	maxID, _ := st.CreateUser(ctx, "max", "Max Bankett", hash, "user")
	st.UpdateProfile(ctx, maxID, "Max Bankett", "Bankett & Veranstaltungen", "01234 5678-20", "")
	lenaID, _ := st.CreateUser(ctx, "lena", "Lena Küche", hash, "user")
	st.UpdateProfile(ctx, lenaID, "Lena Küche", "Küchenchefin", "", "")
	st.GrantAccountToAll(ctx, acc.ID)
	racc := &store.Account{Name: "Restaurant", Email: "restaurant@seeblick-demo.de", IMAPHost: ih, IMAPPort: ipn, IMAPSecurity: "none",
		IMAPUser: "restaurant", IMAPPass: box.Seal("demo"), SMTPHost: sh, SMTPPort: spn, SMTPSecurity: "none"}
	racc.ID, _ = st.CreateAccount(ctx, racc)
	st.GrantAccountToAll(ctx, racc.ID)
	st.SaveIdentity(ctx, &store.Identity{AccountID: racc.ID, Name: "Restaurant Seeblick", Email: "restaurant@seeblick-demo.de", IsDefault: true,
		SignatureHTML: `<p>Viele Grüße aus der Küche<br>{{name}}</p><p><b>Restaurant Seeblick</b> · Tel. 01234 5678-30</p>`})
	for _, t := range []store.Template{
		{Name: "Zimmerangebot", Category: "Reservierung", Subject: "Ihr Angebot für {{anreise}} bis {{abreise}}",
			Body: "Sehr geehrte/r {{gast}},\n\nvielen Dank für Ihre Anfrage. Gerne bieten wir Ihnen für den Zeitraum vom {{anreise}} bis {{abreise}} folgendes an:\n\n{{zimmerkategorie}} für {{personen}} Personen inkl. Frühstück\nGesamtpreis: {{preis}} EUR\n\nDas Angebot halten wir Ihnen bis zum {{option_bis}} unverbindlich frei.\n\n"},
		{Name: "Tischreservierung bestätigen", Category: "Restaurant", Subject: "Ihre Tischreservierung",
			Body: "Hallo {{gast}},\n\nwir bestätigen gerne Ihre Reservierung am {{datum_tisch}} um {{uhrzeit}} Uhr für {{personen}} Personen. Allergien und Unverträglichkeiten haben wir notiert.\n\nWir freuen uns auf Ihren Besuch!\n\n"},
		{Name: "Hochzeit – Erstinformation", Category: "Bankett",
			Body: "Sehr geehrte/r {{gast}},\n\nherzlichen Glückwunsch zu Ihrer bevorstehenden Hochzeit! Unser Festsaal bietet Platz für bis zu 120 Gäste. Anbei erhalten Sie unsere Bankettmappe mit Menü- und Getränkepauschalen.\n\nGerne laden wir Sie zu einem persönlichen Gespräch mit Besichtigung ein.\n\n"},
		{Name: "Absage – ausgebucht", Category: "Reservierung",
			Body: "Sehr geehrte/r {{gast}},\n\nvielen Dank für Ihre Anfrage. Leider sind wir im gewünschten Zeitraum bereits vollständig ausgebucht. Gerne prüfen wir alternative Termine für Sie.\n\n"},
	} {
		t.CreatedBy, t.Shared = demoID, true
		st.SaveTemplate(ctx, &t)
	}
	st.AddSafeSender(ctx, "@booking.com", demoID)
	st.SaveIdentity(ctx, &store.Identity{AccountID: acc.ID, Name: "Hotel Seeblick", Email: "info@seeblick-demo.de", IsDefault: true,
		SignatureHTML: `<p>Herzliche Grüße<br>{{name}}</p><p><b>Hotel Seeblick</b> · Seestraße 1 · 12345 Musterhausen<br>Tel. 01234 5678-0 · www.seeblick-demo.de</p>`})
	st.SaveIdentity(ctx, &store.Identity{AccountID: acc.ID, Name: "Hotel Seeblick – Bankett", Email: "bankett@seeblick-demo.de",
		SignatureHTML: `<p>Mit freundlichen Grüßen<br>{{name}}<br>Bankett &amp; Veranstaltungen</p>`})

	syncer := imapx.NewSyncer(st, box, log)
	syncer.AllowInsecure = true
	syncer.Interval = 30 * time.Second
	syncer.Archive, _ = archive.Open(dir, box, st)
	_ = syncer.SyncAccount(ctx, acc)
	_ = syncer.SyncAccount(ctx, racc)
	if hits, _, err := st.Search(ctx, store.ParseQuery("hochzeit"), store.Sort{}, "", 1); err == nil && len(hits) > 0 {
		key := hits[0].Key()
		max, _ := st.UserByID(ctx, maxID)
		lena, _ := st.UserByID(ctx, lenaID)
		st.Assign(ctx, key, maxID, "offen", max)
		st.AddComment(ctx, key, max, "Der Festsaal ist am 17.05. noch frei. @lena kannst du 6 vegetarische und 2 glutenfreie Menüvorschläge machen?")
		st.AddComment(ctx, key, lena, "Klar, schicke ich dir bis morgen. @demo bitte die 12 Doppelzimmer als Option blocken.")
		st.SetPriority(ctx, key, store.PrioHigh, maxID)
	}
	// Notiz zur ersten Tagungs-Anfrage (liegt im Archiv) – erscheint auch bei der neuen Rückfrage
	if lena, err := st.UserByID(ctx, lenaID); err == nil {
		st.AddComment(ctx, "tagung1@demo", lena, "Angebot mit 189 € p. P. raus. Achtung: am 12.03. ist der Seminarraum ab 17 Uhr für die Weinprobe belegt.")
	}
	pool := imapx.NewPool(st, box, true)
	srv := web.New(web.Config{SecureCookies: false, AllowInsecure: true}, st, box, pool, syncer, log)
	go syncer.Run(ctx) // erst jetzt: Server hat die Liste bekannter Absender geladen
	go srv.RunAI(ctx)
	lst := web.NewListener(srv.Handler(), log)
	lst.Locked = os.Getenv("HM_LISTEN") != ""
	srv.AttachListener(lst)
	err = lst.Start(listen)
	if err != nil && !lst.Locked {
		// Port belegt oder von Windows reserviert: auf einen freien ausweichen
		for _, p := range []string{"8090", "8765", "18080", "28080", "0"} {
			if err = lst.Start("127.0.0.1:" + p); err == nil {
				break
			}
		}
	}
	if err != nil {
		log.Error("Port nicht verfügbar – anderen Port mit HM_LISTEN=127.0.0.1:8090 wählen", "err", err)
		if runtime.GOOS == "windows" { // sonst schließt sich das Fenster sofort
			fmt.Fprint(os.Stderr, "Zum Schließen Enter drücken …")
			_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		}
		os.Exit(1)
	}
	log.Info("Demo läuft – Anmeldung: demo / demo-passwort (Kollegen: max, lena – gleiches Passwort)", "adresse", "http://"+lst.Addr())
	if err := lst.Wait(context.Background()); err != nil {
		log.Error("Server", "err", err)
	}
}
