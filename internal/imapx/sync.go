package imapx

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/textproto"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"hotelmail/internal/archive"
	"hotelmail/internal/mailparse"
	"hotelmail/internal/risk"
	"hotelmail/internal/secret"
	"hotelmail/internal/store"
)

const (
	batchSize    = 100
	maxIndexText = 256 * 1024 // so viel Text pro Mail wird höchstens indexiert
)

// Syncer gleicht die IMAP-Postfächer regelmäßig mit dem lokalen Index ab.
//
// Ablauf pro Ordner:
//   - SELECT liefert UIDVALIDITY, UIDNEXT, Anzahl und (bei CONDSTORE) HIGHESTMODSEQ.
//   - Hat sich nichts geändert, wird der Ordner übersprungen (sehr billig).
//   - Sonst: UID-Liste holen, fehlende Mails nachladen (neueste zuerst, in
//     Paketen – ein Abbruch verliert nichts), gelöschte entfernen, Flags abgleichen.
//   - Von jeder Mail werden nur Kopfdaten und die Textteile geladen, nicht die
//     Anhänge. Dadurch ist der Erstabgleich auch bei 13 GB machbar.
type Syncer struct {
	st            *store.Store
	box           *secret.Box
	log           *slog.Logger
	Interval      time.Duration
	AllowInsecure bool
	trigger       chan struct{}
	running       sync.Mutex
	interval      atomic.Int64 // zur Laufzeit geändert (Einstellungen), 0 = Interval
	// Guard: Pause nach abgelehnten Anmeldungen (auch dem Pool zuweisen).
	Guard *AuthGuard
	// NoWatch schaltet die Sofort-Benachrichtigung (IDLE) aus, z. B. in Tests.
	NoWatch bool

	// Archive: vollständige Mails werden heruntergeladen und dort abgelegt (nil = aus).
	Archive *archive.Archive
	dlMore  atomic.Bool // Herunterladen ist noch nicht fertig -> bald weitermachen

	genMu sync.Mutex
	gens  map[int64]uint64 // Änderungszähler je Postfach – die Oberfläche lädt bei Änderung neu

	// OnNewMail wird mit den neu eingegangenen Mails des Posteingangs aufgerufen
	// (nicht beim ersten Einlesen), bevor Regeln sie verschieben. Darf nicht blockieren.
	OnNewMail func(f *store.Folder, msgs []*store.Message)
}

// Changes liefert den Änderungszähler eines Postfachs. Er steigt, wenn sich im
// Index etwas geändert hat (neue, entfernte, verschobene Mails, Flags).
func (s *Syncer) Changes(accountID int64) uint64 {
	s.genMu.Lock()
	defer s.genMu.Unlock()
	return s.gens[accountID]
}

// MarkChanged erhöht den Änderungszähler (auch für Aktionen aus der Oberfläche,
// damit die Listen der Kollegen sofort nachziehen).
func (s *Syncer) MarkChanged(accountID int64) {
	s.genMu.Lock()
	defer s.genMu.Unlock()
	if s.gens == nil {
		s.gens = map[int64]uint64{}
	}
	if s.gens[accountID] == 0 {
		s.gens[accountID] = uint64(time.Now().UnixMilli()) // nach Neustart sicher ein anderer Wert
	}
	s.gens[accountID]++
}

// SetInterval ändert den Abstand zwischen zwei Abgleichen ab dem nächsten Durchlauf.
func (s *Syncer) SetInterval(d time.Duration) { s.interval.Store(int64(d)) }

func (s *Syncer) CurrentInterval() time.Duration {
	if d := time.Duration(s.interval.Load()); d > 0 {
		return d
	}
	return s.Interval
}

func NewSyncer(st *store.Store, box *secret.Box, log *slog.Logger) *Syncer {
	return &Syncer{st: st, box: box, log: log, Interval: 2 * time.Minute, trigger: make(chan struct{}, 1),
		Guard: NewAuthGuard()}
}

// Trigger startet baldmöglichst einen Abgleich (z. B. nach dem Senden).
func (s *Syncer) Trigger() {
	select {
	case s.trigger <- struct{}{}:
	default:
	}
}

// RetryNow: „Abrufen“ von Hand – erlaubt auch pausierten Postfächern einen
// neuen Anmeldeversuch und startet den Abgleich.
func (s *Syncer) RetryNow() {
	s.Guard.Retry()
	s.Trigger()
}

func (s *Syncer) Run(ctx context.Context) {
	if !s.NoWatch {
		go s.watchAll(ctx)
	}
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.trigger:
		}
		s.dlMore.Store(false)
		s.SyncAll(ctx)
		if s.dlMore.Load() {
			t.Reset(3 * time.Second) // Bestand weiter herunterladen
		} else {
			t.Reset(s.CurrentInterval())
		}
	}
}

func (s *Syncer) SyncAll(ctx context.Context) {
	s.running.Lock()
	defer s.running.Unlock()
	accs, err := s.st.Accounts(ctx)
	if err != nil {
		s.log.Error("Konten laden", "err", err)
		return
	}
	for _, a := range accs {
		start := time.Now()
		if err := s.SyncAccount(ctx, a); err != nil {
			var wait *AuthWaitError
			if errors.As(err, &wait) {
				s.log.Debug("Abgleich ausgesetzt", "konto", a.Name, "err", err)
			} else {
				s.log.Error("Abgleich fehlgeschlagen", "konto", a.Name, "err", err)
			}
			s.st.SetAccountSyncState(ctx, a.ID, err.Error())
			continue
		}
		s.st.SetAccountSyncState(ctx, a.ID, "")
		s.log.Debug("Abgleich fertig", "konto", a.Name, "dauer", time.Since(start))
	}
}

func (s *Syncer) SyncAccount(ctx context.Context, a *store.Account) error {
	c, err := s.Guard.Dial(a, s.box, s.AllowInsecure)
	if err != nil {
		return err
	}
	defer func() {
		_ = c.Logout().Wait()
		c.Close()
	}()

	folders, err := s.syncFolderList(ctx, c, a)
	if err != nil {
		return err
	}
	// Posteingang zuerst, damit neue Mails schnell sichtbar sind.
	sort.SliceStable(folders, func(i, j int) bool {
		return strings.EqualFold(folders[i].Name, "INBOX") && !strings.EqualFold(folders[j].Name, "INBOX")
	})
	condstore := c.Caps().Has(imap.CapCondStore)
	b := syncBudget()
	for _, f := range folders {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if f.NoSelect {
			continue
		}
		if err := s.syncFolder(ctx, c, f, condstore, b); err != nil {
			if isConnErr(err) {
				return fmt.Errorf("Ordner %s: %w", f.Name, err)
			}
			s.log.Warn("Ordner übersprungen", "ordner", f.Name, "err", err)
		}
	}
	return nil
}

func (s *Syncer) syncFolderList(ctx context.Context, c *imapclient.Client, a *store.Account) ([]*store.Folder, error) {
	var opts *imap.ListOptions
	if c.Caps().Has(imap.CapSpecialUse) {
		opts = &imap.ListOptions{ReturnSpecialUse: true}
	}
	list, err := c.List("", "*", opts).Collect()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, l := range list {
		special := ""
		noselect := false
		for _, attr := range l.Attrs {
			switch attr {
			case imap.MailboxAttrSent, imap.MailboxAttrTrash, imap.MailboxAttrDrafts, imap.MailboxAttrJunk, imap.MailboxAttrArchive:
				special = string(attr)
			case imap.MailboxAttrNoSelect, imap.MailboxAttrNonExistent:
				noselect = true
			}
		}
		if special == "" {
			special = guessSpecial(l.Mailbox)
		}
		delim := "/"
		if l.Delim != 0 {
			delim = string(l.Delim)
		}
		if _, err := s.st.UpsertFolder(ctx, a.ID, l.Mailbox, delim, special, noselect); err != nil {
			return nil, err
		}
		seen[l.Mailbox] = true
	}
	existing, err := s.st.Folders(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	var out []*store.Folder
	for _, f := range existing {
		if !seen[f.Name] {
			if err := s.st.DeleteFolder(ctx, f.ID); err != nil {
				return nil, err
			}
			continue
		}
		out = append(out, f)
	}
	return out, nil
}

// guessSpecial erkennt typische Ordnernamen, falls der Server kein SPECIAL-USE meldet.
func guessSpecial(name string) string {
	n := strings.ToLower(name)
	if i := strings.LastIndexAny(n, "./"); i >= 0 {
		n = n[i+1:]
	}
	switch n {
	case "sent", "gesendet", "gesendete elemente", "sent items", "sent messages":
		return string(imap.MailboxAttrSent)
	case "trash", "papierkorb", "deleted items", "gelöschte elemente", "deleted messages":
		return string(imap.MailboxAttrTrash)
	case "drafts", "entwürfe":
		return string(imap.MailboxAttrDrafts)
	case "junk", "spam", "junk-e-mail":
		return string(imap.MailboxAttrJunk)
	case "archive", "archiv":
		return string(imap.MailboxAttrArchive)
	}
	return ""
}

func (s *Syncer) syncFolder(ctx context.Context, c *imapclient.Client, f *store.Folder, condstore bool, b *budget) error {
	// Regeln nur für Mails, die nach dem ersten Einlesen neu ankommen –
	// sonst würde der erste Start den ganzen alten Posteingang umsortieren.
	applyRules := strings.EqualFold(f.Name, "INBOX") && f.UIDNext != 0
	var fresh []*store.Message
	changed := false
	defer func() {
		if changed {
			s.MarkChanged(f.AccountID)
		}
	}()
	sel, err := c.Select(f.Name, &imap.SelectOptions{ReadOnly: true, CondStore: condstore}).Wait()
	if err != nil {
		return err
	}
	localCount, err := s.st.CountFolder(ctx, f.ID)
	if err != nil {
		return err
	}
	if f.UIDValidity != 0 && f.UIDValidity != sel.UIDValidity {
		// Server hat die UIDs neu vergeben -> Ordner komplett neu einlesen.
		s.log.Info("UIDVALIDITY geändert, Ordner wird neu eingelesen", "ordner", f.Name)
		if err := s.st.ClearFolderMessages(ctx, f.ID); err != nil {
			return err
		}
		changed = true
		localCount = 0
		f.HighestModSeq = 0
	}
	unchanged := f.UIDValidity == sel.UIDValidity && uint32(f.UIDNext) == uint32(sel.UIDNext) &&
		int(sel.NumMessages) == localCount && (!condstore || f.HighestModSeq == sel.HighestModSeq)
	if unchanged && condstore && (s.Archive == nil || !archivable(f) || !s.st.HasUnarchived(ctx, f.ID)) {
		return nil // nichts zu tun
	}

	if !unchanged || localCount != int(sel.NumMessages) {
		// UID-Liste vom Server holen und mit dem Index vergleichen.
		var serverUIDs []imap.UID
		if sel.NumMessages > 0 {
			// Zum Löschen markierte Mails (Outlook: „Als gelöscht markieren“) gelten als weg.
			data, err := c.UIDSearch(&imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagDeleted}}, nil).Wait()
			if err != nil {
				return err
			}
			serverUIDs = data.AllUIDs()
		}
		local, err := s.st.FolderUIDs(ctx, f.ID)
		if err != nil {
			return err
		}
		onServer := make(map[uint32]bool, len(serverUIDs))
		var missing []imap.UID
		for _, u := range serverUIDs {
			onServer[uint32(u)] = true
			if _, ok := local[uint32(u)]; !ok {
				missing = append(missing, u)
			}
		}
		var gone []int64
		for uid, id := range local {
			if !onServer[uid] {
				gone = append(gone, id)
			}
		}
		if err := s.st.DeleteMessages(ctx, gone); err != nil {
			return err
		}
		if len(gone) > 0 || len(missing) > 0 {
			changed = true
		}
		// Neueste zuerst laden
		sort.Slice(missing, func(i, j int) bool { return missing[i] > missing[j] })
		for i := 0; i < len(missing); i += batchSize {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			end := min(i+batchSize, len(missing))
			got, err := s.fetchBatch(ctx, c, f, missing[i:end])
			if err != nil {
				return err
			}
			if applyRules {
				fresh = append(fresh, got...)
			}
			if err := s.st.RecountFolder(ctx, f.ID); err != nil {
				return err
			}
		}
		if len(missing) > 0 {
			s.log.Info("Ordner abgeglichen", "ordner", f.Name, "neu", len(missing), "entfernt", len(gone))
		}
	}

	// Vollständige Mails ins Archiv – vor den Regeln, damit nichts verloren geht.
	if err := s.download(ctx, c, f, b); err != nil {
		if isConnErr(err) || ctx.Err() != nil {
			return err
		}
		s.log.Warn("Herunterladen ins Archiv fehlgeschlagen", "ordner", f.Name, "fehler", err)
	}

	if len(fresh) > 0 && s.OnNewMail != nil {
		cp := make([]*store.Message, len(fresh))
		for i, m := range fresh {
			x := *m
			cp[i] = &x
		}
		s.OnNewMail(f, cp)
	}
	if len(fresh) > 0 {
		if err := s.runRules(ctx, c, f, fresh); err != nil {
			s.log.Warn("Regeln konnten nicht angewendet werden", "fehler", err)
		}
	}

	// Nach dem Update einmalig: echtes Eingangsdatum für bereits bekannte Mails holen.
	if sel.NumMessages > 0 && s.st.NeedsReceived(ctx, f.ID) {
		var all imap.UIDSet
		all.AddRange(1, 0)
		msgs, err := c.Fetch(all, &imap.FetchOptions{UID: true, InternalDate: true}).Collect()
		if err != nil {
			return err
		}
		dates := make(map[uint32]int64, len(msgs))
		for _, m := range msgs {
			if !m.InternalDate.IsZero() {
				dates[uint32(m.UID)] = m.InternalDate.Unix()
			}
		}
		if err := s.st.SetReceived(ctx, f.ID, dates); err != nil {
			return err
		}
	}

	// Flags (gelesen, markiert, beantwortet) abgleichen.
	if sel.NumMessages > 0 {
		opts := &imap.FetchOptions{UID: true, Flags: true}
		if condstore && f.HighestModSeq > 0 {
			opts.ChangedSince = f.HighestModSeq
		}
		if !condstore || f.HighestModSeq != sel.HighestModSeq {
			var all imap.UIDSet
			all.AddRange(1, 0) // 1:*
			msgs, err := c.Fetch(all, opts).Collect()
			if err != nil {
				return err
			}
			ups := make([]store.FlagUpdate, 0, len(msgs))
			var deleted []uint32
			for _, m := range msgs {
				if slices.Contains(m.Flags, imap.FlagDeleted) {
					deleted = append(deleted, uint32(m.UID))
					continue
				}
				ups = append(ups, flagUpdate(uint32(m.UID), m.Flags))
			}
			n, err := s.st.UpdateFlags(ctx, f.ID, ups)
			if err != nil {
				return err
			}
			if n > 0 {
				changed = true
			}
			if len(deleted) > 0 {
				local, err := s.st.FolderUIDs(ctx, f.ID)
				if err != nil {
					return err
				}
				var ids []int64
				for _, u := range deleted {
					if id, ok := local[u]; ok {
						ids = append(ids, id)
					}
				}
				if len(ids) > 0 {
					if err := s.st.DeleteMessages(ctx, ids); err != nil {
						return err
					}
					changed = true
				}
			}
		}
	}

	f.UIDValidity = sel.UIDValidity
	f.UIDNext = uint32(sel.UIDNext)
	f.HighestModSeq = sel.HighestModSeq
	if err := s.st.SetFolderState(ctx, f); err != nil {
		return err
	}
	return s.st.RecountFolder(ctx, f.ID)
}

func flagUpdate(uid uint32, flags []imap.Flag) store.FlagUpdate {
	u := store.FlagUpdate{UID: uid}
	for _, fl := range flags {
		switch fl {
		case imap.FlagSeen:
			u.Seen = true
		case imap.FlagFlagged:
			u.Flagged = true
		case imap.FlagAnswered:
			u.Answered = true
		}
	}
	return u
}

// textPart beschreibt den Teil einer Mail, dessen Text indexiert wird.
type textPart struct {
	path     []int
	encoding string
	charset  string
	html     bool
}

func (t textPart) key() string { return fmt.Sprint(t.path) }

// autoHeaderNames: Kopfzeilen, an denen automatische Mails und Verteiler zu erkennen sind
// (darauf antwortet die automatische Antwort nie – RFC 3834).
var autoHeaderNames = []string{"Auto-Submitted", "Precedence", "List-Id", "List-Unsubscribe", "List-Post",
	"X-Auto-Response-Suppress", "X-Autoreply", "X-Autorespond", "Return-Path", "X-Loop", "Feedback-ID"}

var refsSection = &imap.FetchItemBodySection{Specifier: imap.PartSpecifierHeader,
	HeaderFields: append(append([]string{"References", "X-Priority", "Importance", "Priority"}, risk.HeaderNames...), autoHeaderNames...), Peek: true}

// NoAutoReply prüft die Kopfzeilen einer Mail: automatisch erzeugt, Verteiler,
// Newsletter oder Unzustellbarkeitsmeldung – dann keine automatische Antwort.
func NoAutoReply(get func(string) string) bool {
	if as := strings.ToLower(strings.TrimSpace(get("Auto-Submitted"))); as != "" && as != "no" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(get("Precedence"))) {
	case "bulk", "list", "junk", "auto_reply":
		return true
	}
	for _, k := range []string{"List-Id", "List-Unsubscribe", "List-Post", "X-Autoreply", "X-Autorespond", "X-Loop", "Feedback-ID"} {
		if strings.TrimSpace(get(k)) != "" {
			return true
		}
	}
	if sup := strings.ToLower(get("X-Auto-Response-Suppress")); strings.Contains(sup, "all") || strings.Contains(sup, "oof") || strings.Contains(sup, "autoreply") {
		return true
	}
	return strings.TrimSpace(get("Return-Path")) == "<>"
}

// headerInfo liest References, die vom Absender gesetzte Wichtigkeit und
// die Kopfzeilen für die Spam-/Phishing-Einschätzung.
func headerInfo(raw []byte) (refs string, importance int, rh risk.Headers, noAuto bool) {
	tp := textproto.NewReader(bufio.NewReader(bytes.NewReader(append(raw, '\r', '\n'))))
	h, _ := tp.ReadMIMEHeader() // Teilergebnis genügt auch bei Fehlern
	rh = risk.HeadersFrom(func(k string) []string { return h.Values(k) })
	noAuto = NoAutoReply(func(k string) string { return strings.Join(h.Values(k), " ") })
	refs = strings.Join(strings.Fields(h.Get("References")), " ")
	xp := strings.TrimSpace(h.Get("X-Priority"))
	imp := strings.ToLower(h.Get("Importance") + " " + h.Get("Priority"))
	switch {
	// "non-urgent" zuerst prüfen – es enthält "urgent"
	case strings.HasPrefix(xp, "4"), strings.HasPrefix(xp, "5"), strings.Contains(imp, "low"), strings.Contains(imp, "non-urgent"):
		importance = -1
	case strings.HasPrefix(xp, "1"), strings.HasPrefix(xp, "2"), strings.Contains(imp, "high"), strings.Contains(imp, "urgent"):
		importance = 1
	}
	return
}

// runRules verschiebt neue Mails gemäß den Regeln des Postfachs.
func (s *Syncer) runRules(ctx context.Context, c *imapclient.Client, f *store.Folder, fresh []*store.Message) error {
	rules, err := s.st.Rules(ctx, f.AccountID)
	if err != nil || len(rules) == 0 {
		return err
	}
	folders, err := s.st.Folders(ctx, f.AccountID)
	if err != nil {
		return err
	}
	byID := map[int64]*store.Folder{}
	for _, x := range folders {
		byID[x.ID] = x
	}
	type batch struct {
		rule *store.Rule
		dst  *store.Folder
		uids []imap.UID
		ids  []int64
	}
	var order []int64
	groups := map[int64]*batch{}
	for _, m := range fresh {
		r := store.FirstMatch(rules, m)
		if m.ID == 0 || r == nil {
			continue
		}
		dst := byID[r.FolderID]
		if dst == nil || dst.ID == f.ID || dst.NoSelect {
			continue
		}
		g := groups[r.ID]
		if g == nil {
			g = &batch{rule: r, dst: dst}
			groups[r.ID] = g
			order = append(order, r.ID)
		}
		g.uids = append(g.uids, imap.UID(m.UID))
		g.ids = append(g.ids, m.ID)
	}
	if len(order) == 0 {
		return nil
	}
	// Bis hier war der Ordner nur lesend geöffnet.
	if _, err := c.Select(f.Name, nil).Wait(); err != nil {
		return err
	}
	for _, id := range order {
		g := groups[id]
		set := imap.UIDSetNum(g.uids...)
		if g.rule.MarkRead {
			if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}, nil).Close(); err != nil {
				return err
			}
		}
		if _, err := c.Move(set, g.dst.Name).Wait(); err != nil {
			s.log.Warn("Regel: Verschieben fehlgeschlagen", "regel", g.rule.Name, "ziel", g.dst.Name, "fehler", err)
			continue
		}
		if err := s.st.DeleteMessages(ctx, g.ids); err != nil {
			return err
		}
		s.st.RuleHit(ctx, g.rule.ID, len(g.ids))
		s.log.Info("Regel angewendet", "regel", g.rule.Name, "ziel", g.dst.Name, "mails", len(g.ids))
	}
	return nil
}

func (s *Syncer) fetchBatch(ctx context.Context, c *imapclient.Client, f *store.Folder, uids []imap.UID) ([]*store.Message, error) {
	set := imap.UIDSetNum(uids...)
	msgs, err := c.Fetch(set, &imap.FetchOptions{
		UID: true, Flags: true, Envelope: true, InternalDate: true, RFC822Size: true,
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
		BodySection:   []*imap.FetchItemBodySection{refsSection},
	}).Collect()
	if err != nil {
		return nil, err
	}

	out := make([]*store.Message, 0, len(msgs))
	parts := make([]*textPart, 0, len(msgs))
	riskH := make([]risk.Headers, 0, len(msgs))
	attNames := make([][]string, 0, len(msgs))
	for _, m := range msgs {
		sm := &store.Message{FolderID: f.ID, UID: uint32(m.UID), Size: m.RFC822Size}
		fu := flagUpdate(uint32(m.UID), m.Flags)
		sm.Seen, sm.Flagged, sm.Answered = fu.Seen, fu.Flagged, fu.Answered
		if env := m.Envelope; env != nil {
			sm.Subject = env.Subject
			sm.MessageID = env.MessageID
			if len(env.InReplyTo) > 0 {
				sm.InReplyTo = env.InReplyTo[0]
			}
			if len(env.From) > 0 {
				sm.FromName = env.From[0].Name
				sm.FromAddr = strings.ToLower(env.From[0].Addr())
			}
			sm.To = formatAddrs(env.To)
			sm.Cc = formatAddrs(env.Cc)
			if !env.Date.IsZero() {
				sm.Date = env.Date.Unix()
			}
		}
		if sm.Date == 0 || sm.Date > time.Now().Add(48*time.Hour).Unix() {
			sm.Date = m.InternalDate.Unix() // fehlendes oder unplausibles Datum
		}
		if !m.InternalDate.IsZero() {
			sm.Received = m.InternalDate.Unix()
		}
		var rh risk.Headers
		if raw := m.FindBodySection(refsSection); raw != nil {
			sm.References, sm.Importance, rh, sm.NoAutoReply = headerInfo(raw)
		}
		var tp *textPart
		var names []string
		if m.BodyStructure != nil {
			tp, names = analyze(m.BodyStructure)
		}
		sm.HasAttach = len(names) > 0
		sm.AttachNames = strings.Join(names, ", ")
		out = append(out, sm)
		parts = append(parts, tp)
		riskH = append(riskH, rh)
		attNames = append(attNames, names)
	}

	// Textteile laden – gruppiert nach Teilpfad, damit es wenige Befehle sind.
	groups := map[string][]int{}
	for i, tp := range parts {
		if tp != nil {
			groups[tp.key()] = append(groups[tp.key()], i)
		}
	}
	texts := make([]string, len(out))
	htmls := make([]string, len(out)) // für die Link-Prüfung schon in der Liste (ohne Öffnen)
	for _, idxs := range groups {
		tp := parts[idxs[0]]
		sec := &imap.FetchItemBodySection{Part: tp.path, Peek: true, Partial: &imap.SectionPartial{Offset: 0, Size: maxIndexText}}
		var gset imap.UIDSet
		byUID := map[uint32]int{}
		for _, i := range idxs {
			gset.AddNum(imap.UID(out[i].UID))
			byUID[out[i].UID] = i
		}
		res, err := c.Fetch(gset, &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{sec}}).Collect()
		if err != nil {
			return nil, err
		}
		for _, r := range res {
			i, ok := byUID[uint32(r.UID)]
			if !ok {
				continue
			}
			var raw []byte
			for _, bs := range r.BodySection {
				raw = bs.Bytes
			}
			p := parts[i]
			txt := mailparse.DecodePart(raw, p.encoding, p.charset)
			if p.html {
				htmls[i] = txt
				txt = mailparse.HTMLToText(txt)
			} else {
				txt = mailparse.CollapseSpace(txt)
			}
			texts[i] = txt
		}
	}
	docs := make([]store.IndexDoc, len(out))
	safe := s.st.SafeSenderSet(ctx)
	for i, m := range out {
		m.Snippet = mailparse.Snippet(texts[i], 180)
		docs[i] = store.IndexDoc{Body: texts[i]}
		// Erste Einschätzung schon beim Abruf – mit den Links des Textteils, damit
		// verdächtige Mails in der Liste auffallen, ohne sie öffnen zu müssen.
		// Beim Öffnen wird sie mit der ganzen Mail verfeinert.
		r := risk.Analyze(risk.Input{FromName: m.FromName, FromAddr: m.FromAddr, Subject: m.Subject, Text: texts[i],
			HTML: htmls[i], Attachments: attNames[i], H: riskH[i]})
		m.Phish, m.Spam = r.Phish, r.Spam
		if m.Phish < risk.Suspicious && store.SafeIn(safe, m.FromAddr) {
			m.Spam = 0 // sicherer Absender: nie als Spam markieren (Phishing-Prüfung bleibt)
		}
	}
	return out, s.st.InsertMessages(ctx, out, docs)
}

// analyze sucht den besten Textteil (text/plain bevorzugt) und die Namen der Anhänge.
func analyze(bs imap.BodyStructure) (*textPart, []string) {
	var plain, html *textPart
	var names []string
	bs.Walk(func(path []int, part imap.BodyStructure) bool {
		sp, ok := part.(*imap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		isAttach := false
		if d := sp.Disposition(); d != nil && strings.EqualFold(d.Value, "attachment") {
			isAttach = true
		}
		mt := sp.MediaType()
		if name := sp.Filename(); name != "" && (isAttach || !strings.HasPrefix(mt, "text/")) {
			names = append(names, mailparse.DecodeHeader(name))
			return true
		}
		if isAttach {
			names = append(names, mt)
			return true
		}
		p := &textPart{path: append([]int(nil), path...), encoding: sp.Encoding, charset: sp.Params["charset"]}
		switch mt {
		case "text/plain":
			if plain == nil {
				plain = p
			}
		case "text/html":
			if html == nil {
				p.html = true
				html = p
			}
		case "message/rfc822":
			names = append(names, "weitergeleitete-nachricht.eml")
		}
		return true
	})
	if plain != nil {
		return plain, names
	}
	return html, names
}

func formatAddrs(as []imap.Address) string {
	var out []string
	for i := range as {
		a := &as[i]
		if a.IsGroupStart() || a.IsGroupEnd() {
			continue
		}
		addr := strings.ToLower(a.Addr())
		if a.Name != "" {
			out = append(out, a.Name+" <"+addr+">")
		} else {
			out = append(out, addr)
		}
	}
	return strings.Join(out, ", ")
}
