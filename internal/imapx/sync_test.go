package imapx

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"hotelmail/internal/secret"
	"hotelmail/internal/store"
)

const (
	mailPlain  = "From: Booking.com <noreply@booking.com>\r\nTo: rezeption@hotel-test.de\r\nSubject: Neue Buchung 4711\r\nDate: Mon, 02 Dec 2024 10:00:00 +0100\r\nMessage-ID: <a1@booking.com>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nGast: Familie Müller, Anreise 24.12.2024, 3 Nächte, Doppelzimmer.\r\n"
	mailHTML   = "From: =?utf-8?q?J=C3=BCrgen_Schr=C3=B6der?= <js@example.org>\r\nTo: info@hotel-test.de\r\nSubject: =?iso-8859-1?q?Anfrage_Hochzeit_im_M=E4rz?=\r\nDate: Tue, 03 Dec 2024 11:00:00 +0100\r\nMessage-ID: <b2@example.org>\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=iso-8859-1\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n<html><head><style>p{color:red}</style><script>alert(1)</script></head><body><p>Wir m=F6chten unsere Hochzeit mit 80 G=E4sten feiern.</p></body></html>\r\n"
	mailAttach = "From: Lieferant <rechnung@getraenke-mayer.de>\r\nTo: buchhaltung@hotel-test.de\r\nSubject: Ihre Rechnung Dezember\r\nDate: Wed, 04 Dec 2024 09:00:00 +0100\r\nMessage-ID: <c3@getraenke-mayer.de>\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=XX\r\n\r\n--XX\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\nU2VociBnZWVocnRlIERhbWVuIHVuZCBIZXJyZW4sIGFuYmVpIGRpZSBSZWNobnVuZy4=\r\n--XX\r\nContent-Type: application/pdf; name=\"Rechnung-2024-12.pdf\"\r\nContent-Disposition: attachment; filename=\"Rechnung-2024-12.pdf\"\r\nContent-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQK\r\n--XX--\r\n"
)

func startServer(t *testing.T) (string, *imapmemserver.User) {
	t.Helper()
	mem := imapmemserver.New()
	user := imapmemserver.NewUser("hotel", "geheim-passwort")
	mem.AddUser(user)
	for _, name := range []string{"INBOX", "Archiv", "Archiv/2024", "Gesendet"} {
		if err := user.Create(name, nil); err != nil && name != "INBOX" {
			t.Fatal(err)
		}
	}
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapUIDPlus: {}, imap.CapIdle: {}},
		InsecureAuth: true,
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().String(), user
}

func appendMsg(t *testing.T, c *imapclient.Client, folder, raw string, flags ...imap.Flag) {
	t.Helper()
	cmd := c.Append(folder, int64(len(raw)), &imap.AppendOptions{Flags: flags})
	if _, err := io.WriteString(cmd, raw); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

type env struct {
	st     *store.Store
	box    *secret.Box
	acc    *store.Account
	syncer *Syncer
	admin  *imapclient.Client
}

func setup(t *testing.T) *env {
	addr, _ := startServer(t)
	host, port, _ := net.SplitHostPort(addr)
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secret.New(make([]byte, 32))
	st.SetCipher(box)
	var p int
	for _, ch := range port {
		p = p*10 + int(ch-'0')
	}
	acc := &store.Account{Name: "Test", IMAPHost: host, IMAPPort: p, IMAPSecurity: "none", IMAPUser: "hotel", IMAPPass: box.Seal("geheim-passwort"), SMTPSecurity: "none"}
	acc.ID, err = st.CreateAccount(context.Background(), acc)
	if err != nil {
		t.Fatal(err)
	}
	sy := NewSyncer(st, box, slog.New(slog.NewTextHandler(io.Discard, nil)))
	sy.AllowInsecure = true
	admin, err := imapclient.DialInsecure(addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.Login("hotel", "geheim-passwort").Wait(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	return &env{st: st, box: box, acc: acc, syncer: sy, admin: admin}
}

func (e *env) sync(t *testing.T) {
	t.Helper()
	if err := e.syncer.SyncAccount(context.Background(), e.acc); err != nil {
		t.Fatal(err)
	}
}

func (e *env) search(t *testing.T, q string) []*store.Message {
	t.Helper()
	res, _, err := e.st.Search(context.Background(), store.ParseQuery(q), store.Sort{}, "", 50)
	if err != nil {
		t.Fatalf("Suche %q: %v", q, err)
	}
	return res
}

func TestSyncAndSearch(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	appendMsg(t, e.admin, "INBOX", mailPlain)
	appendMsg(t, e.admin, "INBOX", mailHTML, imap.FlagSeen)
	appendMsg(t, e.admin, "Archiv/2024", mailAttach)
	e.sync(t)

	folders, _ := e.st.Folders(ctx, e.acc.ID)
	byName := map[string]*store.Folder{}
	for _, f := range folders {
		byName[f.Name] = f
	}
	if len(folders) != 4 {
		t.Fatalf("erwartet 4 Ordner, bekommen %d", len(folders))
	}
	if byName["INBOX"].Total != 2 || byName["INBOX"].Unread != 1 {
		t.Fatalf("INBOX-Zähler falsch: %+v", byName["INBOX"])
	}
	if byName["Gesendet"].SpecialUse != `\Sent` {
		t.Fatalf("Gesendet-Ordner nicht erkannt: %q", byName["Gesendet"].SpecialUse)
	}

	cases := []struct {
		q    string
		want int
	}{
		{"müller", 1},
		{"muller", 1},                  // ohne Umlaut
		{"hochz", 1},                   // Wortanfang, Text aus HTML in Latin-1
		{"gästen", 1},                  // Umlaut aus quoted-printable
		{"von:booking.com", 1},         // Absender
		{"betreff:rechnung", 1},        // Betreff
		{"anhang:pdf", 1},              // Anhangsname
		{"hat:anhang", 1},              // Filter ohne Volltext
		{"ist:ungelesen", 2},           // Mail 1 + 3
		{"anreise -booking", 0},        // Ausschluss
		{`"familie müller"`, 1},        // Phrase
		{"nach:2024-12-03", 2},         // Datum
		{"alert", 0},                   // Skriptinhalt wird nicht indexiert
		{`" OR * NEAR( ^ :`, 0},        // Unsinn darf keinen Fehler auslösen
		{"schröder", 1},                // RFC-2047-Absendername
		{"dezember vor:2024-12-01", 0}, // Kombination
	}
	for _, c := range cases {
		if got := len(e.search(t, c.q)); got != c.want {
			t.Errorf("Suche %q: %d Treffer, erwartet %d", c.q, got, c.want)
		}
	}

	m := e.search(t, "hochzeit")[0]
	if m.Subject != "Anfrage Hochzeit im März" || m.FromName != "Jürgen Schröder" {
		t.Errorf("Kopfzeilen falsch dekodiert: %q / %q", m.Subject, m.FromName)
	}
	if !strings.Contains(m.Snippet, "Hochzeit mit 80 Gästen") || strings.Contains(m.Snippet, "alert") || strings.Contains(m.Snippet, "color") {
		t.Errorf("Vorschau falsch: %q", m.Snippet)
	}
	if r := e.search(t, "rechnung")[0]; r.AttachNames != "Rechnung-2024-12.pdf" || !r.HasAttach {
		t.Errorf("Anhang nicht erkannt: %+v", r)
	}
}

func TestSyncChanges(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	appendMsg(t, e.admin, "INBOX", mailPlain)
	appendMsg(t, e.admin, "INBOX", mailHTML)
	e.sync(t)

	// Flag auf dem Server ändern + eine Mail löschen + eine neue dazu
	if _, err := e.admin.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	if err := e.admin.Store(imap.UIDSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagSeen, imap.FlagFlagged}}, nil).Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.admin.Store(imap.UIDSetNum(2), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.admin.Expunge().Close(); err != nil {
		t.Fatal(err)
	}
	appendMsg(t, e.admin, "INBOX", mailAttach)
	e.sync(t)

	f, _ := e.st.FolderByName(ctx, e.acc.ID, "INBOX")
	if f.Total != 2 || f.Unread != 1 {
		t.Fatalf("nach Änderung: total=%d unread=%d", f.Total, f.Unread)
	}
	if len(e.search(t, "hochzeit")) != 0 {
		t.Error("gelöschte Mail noch im Suchindex")
	}
	if r := e.search(t, "ist:markiert"); len(r) != 1 || !r[0].Seen {
		t.Errorf("Flags nicht übernommen: %+v", r)
	}

	// Aktionen über den Pool
	pool := NewPool(e.st, e.box, true)
	defer pool.Close()
	m := e.search(t, "rechnung")[0]
	raw, err := pool.FetchRaw(ctx, e.acc.ID, "INBOX", m.UID)
	if err != nil || !strings.Contains(string(raw), "Rechnung-2024-12.pdf") {
		t.Fatalf("FetchRaw: %v", err)
	}
	if err := pool.SetFlag(ctx, e.acc.ID, "INBOX", m.UID, "seen", true); err != nil {
		t.Fatal(err)
	}
	if err := pool.Move(ctx, e.acc.ID, "INBOX", m.UID, "Archiv"); err != nil {
		t.Fatal(err)
	}
	if err := pool.Append(ctx, e.acc.ID, "Gesendet", []byte(mailPlain), []imap.Flag{imap.FlagSeen}); err != nil {
		t.Fatal(err)
	}
	e.sync(t)
	a, _ := e.st.FolderByName(ctx, e.acc.ID, "Archiv")
	g, _ := e.st.FolderByName(ctx, e.acc.ID, "Gesendet")
	if a.Total != 1 || a.Unread != 0 || g.Total != 1 {
		t.Fatalf("nach Verschieben/Ablegen: Archiv=%d/%d Gesendet=%d", a.Total, a.Unread, g.Total)
	}

	// Ein zweiter Lauf ohne Änderungen darf nichts ändern
	e.sync(t)
	if n, _ := e.st.CountFolder(ctx, a.ID); n != 1 {
		t.Fatal("zweiter Lauf hat Daten verändert")
	}
	_ = time.Now
}

func TestHeaderInfo(t *testing.T) {
	cases := []struct {
		raw  string
		refs string
		imp  int
	}{
		{"References: <a@x>\r\n <b@x>\r\nX-Priority: 1 (Highest)\r\n", "<a@x> <b@x>", 1},
		{"Importance: low\r\n", "", -1},
		{"Priority: non-urgent\r\n", "", -1},
		{"Priority: urgent\r\nReferences: <c@x>\r\n", "<c@x>", 1},
		{"X-Priority: 3\r\nImportance: normal\r\n", "", 0},
	}
	for _, c := range cases {
		refs, imp, _, _ := headerInfo([]byte(c.raw))
		if refs != c.refs || imp != c.imp {
			t.Errorf("%q: %q %d", c.raw, refs, imp)
		}
	}
}

// Eingangsdatum kommt vom Server (INTERNALDATE), nicht aus dem Date-Header –
// auch für Mails, die schon vor dem Update im Index waren.
func TestReceivedDate(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	got := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	cmd := e.admin.Append("INBOX", int64(len(mailPlain)), &imap.AppendOptions{Time: got})
	io.WriteString(cmd, mailPlain)
	cmd.Close()
	if _, err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	e.sync(t)
	f, _ := e.st.FolderByName(ctx, e.acc.ID, "INBOX")
	list, _, _ := e.st.ListFolder(ctx, f.ID, store.Sort{}, "", 10)
	if len(list) != 1 || list[0].Received != got.Unix() || list[0].Date == got.Unix() {
		t.Fatalf("Eingang: %+v", list)
	}
	// Stand direkt nach Migration 7 nachstellen
	e.st.DB.Exec(`UPDATE messages SET received = date`)
	e.st.DB.Exec(`UPDATE folders SET need_received = 1`)
	e.sync(t)
	list, _, _ = e.st.ListFolder(ctx, f.ID, store.Sort{}, "", 10)
	if list[0].Received != got.Unix() || e.st.NeedsReceived(ctx, f.ID) {
		t.Fatalf("nachgeholt: %d", list[0].Received)
	}
}

// Regeln greifen nur für neu eintreffende Mails im Posteingang.
func TestRulesOnNewMail(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	appendMsg(t, e.admin, "INBOX", mailAttach) // schon vor der Regel da
	e.sync(t)
	inbox, _ := e.st.FolderByName(ctx, e.acc.ID, "INBOX")
	archiv, _ := e.st.FolderByName(ctx, e.acc.ID, "Archiv")
	if _, err := e.st.SaveRule(ctx, &store.Rule{AccountID: e.acc.ID, Name: "Lieferant", Enabled: true, MarkRead: true, FolderID: archiv.ID,
		Conds: []store.RuleCond{{Field: "from", Value: "getraenke-mayer.de"}, {Field: "subject", Value: "rechnung"}}}, 0); err != nil {
		t.Fatal(err)
	}
	// zweite Rechnung kommt neu an, dazu eine Mail, die nicht passt
	appendMsg(t, e.admin, "INBOX", strings.Replace(mailAttach, "<c3@", "<c4@", 1))
	appendMsg(t, e.admin, "INBOX", mailPlain)
	e.sync(t)
	inbox, _ = e.st.FolderByName(ctx, e.acc.ID, "INBOX")
	archiv, _ = e.st.FolderByName(ctx, e.acc.ID, "Archiv")
	if inbox.Total != 2 || archiv.Total != 1 || archiv.Unread != 0 {
		t.Fatalf("Posteingang %d, Archiv %d/%d ungelesen", inbox.Total, archiv.Total, archiv.Unread)
	}
	list, _, _ := e.st.ListFolder(ctx, archiv.ID, store.Sort{}, "", 10)
	if len(list) != 1 || list[0].MessageID != "c4@getraenke-mayer.de" || !list[0].Seen {
		t.Fatalf("Archiv: %+v", list)
	}
	rules, _ := e.st.Rules(ctx, e.acc.ID)
	if rules[0].Hits != 1 {
		t.Fatalf("Treffer: %d", rules[0].Hits)
	}
	// Auf dem Server wirklich verschoben
	if d, err := e.admin.Status("INBOX", &imap.StatusOptions{NumMessages: true}).Wait(); err != nil || *d.NumMessages != 2 {
		t.Fatalf("Server-Posteingang: %v %v", d, err)
	}
}

// Die Spam-/Phishing-Einschätzung entsteht schon beim Abruf.
func TestRiskOnSync(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	phish := "From: Booking.com <service@booking-guest-verify.com>\r\nTo: info@hotel-test.de\r\nSubject: Reservierung\r\n" +
		"Authentication-Results: mx.hotel-test.de; spf=fail smtp.mailfrom=booking-guest-verify.com; dmarc=fail\r\n" +
		"X-Spam-Status: No, score=2.1\r\nMessage-ID: <p1@x>\r\nContent-Type: text/plain\r\n\r\nBitte bestaetigen.\r\n"
	appendMsg(t, e.admin, "INBOX", phish)
	appendMsg(t, e.admin, "INBOX", mailPlain)
	e.sync(t)
	inbox, _ := e.st.FolderByName(ctx, e.acc.ID, "INBOX")
	list, _, _ := e.st.ListFolder(ctx, inbox.ID, store.Sort{}, "", 10)
	for _, m := range list {
		switch m.MessageID {
		case "p1@x":
			if m.Phish < 60 {
				t.Errorf("Phishing nicht erkannt: %d", m.Phish)
			}
		default:
			if m.Phish != 0 || m.Spam != 0 {
				t.Errorf("echte Booking-Mail markiert: %d/%d", m.Phish, m.Spam)
			}
		}
	}
}

func TestAuthGuardPauses(t *testing.T) {
	e := setup(t)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	e.syncer.Guard.now = func() time.Time { return now }
	e.acc.IMAPPass = e.box.Seal("falsch")
	ctx := context.Background()

	var ae *AuthError
	if err := e.syncer.SyncAccount(ctx, e.acc); !errors.As(err, &ae) {
		t.Fatalf("erwartet AuthError, bekam %v", err)
	}
	var wait *AuthWaitError
	if err := e.syncer.SyncAccount(ctx, e.acc); !errors.As(err, &wait) || wait.Paused {
		t.Fatalf("erwartet Wartezeit, bekam %v", err)
	}
	// Pausen 5, 15, 60 Minuten – danach ganz pausiert
	for i, d := range authPauses {
		now = now.Add(d)
		if err := e.syncer.SyncAccount(ctx, e.acc); !errors.As(err, &ae) {
			t.Fatalf("Versuch %d: erwartet AuthError, bekam %v", i+2, err)
		}
	}
	now = now.Add(24 * time.Hour)
	if err := e.syncer.SyncAccount(ctx, e.acc); !errors.As(err, &wait) || !wait.Paused {
		t.Fatalf("erwartet Pausiert, bekam %v", err)
	}
	if !strings.Contains(wait.Error(), "pausiert") {
		t.Fatalf("Meldung: %v", wait)
	}
	// Pool (Mail öffnen) respektiert die Pause ebenfalls
	pool := NewPool(e.st, e.box, true)
	pool.Guard = e.syncer.Guard
	e.st.UpdateAccount(ctx, e.acc)
	if err := pool.Do(ctx, e.acc.ID, "INBOX", func(*imapclient.Client) error { return nil }); !errors.As(err, &wait) {
		t.Fatalf("Pool: erwartet Pause, bekam %v", err)
	}

	// „Abrufen“ von Hand: ein Versuch, schlägt er fehl, sofort wieder pausiert
	e.syncer.Guard.Retry()
	if err := e.syncer.SyncAccount(ctx, e.acc); !errors.As(err, &ae) {
		t.Fatalf("nach Retry: erwartet AuthError, bekam %v", err)
	}
	if err := e.syncer.SyncAccount(ctx, e.acc); !errors.As(err, &wait) || !wait.Paused {
		t.Fatalf("nach Retry: erwartet Pausiert, bekam %v", err)
	}

	// Neues (richtiges) Passwort: sofort neuer Versuch, Erfolg löscht den Zustand
	e.acc.IMAPPass = e.box.Seal("geheim-passwort")
	if err := e.syncer.SyncAccount(ctx, e.acc); err != nil {
		t.Fatalf("mit richtigem Passwort: %v", err)
	}
	if len(e.syncer.Guard.m) != 0 {
		t.Fatal("Zustand nicht gelöscht")
	}
}

func TestAuthGuardIgnoresNetworkErrors(t *testing.T) {
	g := NewAuthGuard()
	a := &store.Account{ID: 1}
	g.Result(a, errors.New("dial tcp: i/o timeout"))
	if err := g.Check(a); err != nil {
		t.Fatalf("Netzwerkfehler darf nicht pausieren: %v", err)
	}
}
