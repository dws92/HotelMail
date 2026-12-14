package imapx

import (
	"context"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"hotelmail/internal/archive"
	"hotelmail/internal/store"
)

// Herunterladen ins Archiv: Von jeder Mail wird die vollständige
// Originalnachricht (mit Anhängen) geladen und im Archiv abgelegt. Neue Mails
// sofort beim Abgleich, der vorhandene Bestand nach und nach in Portionen –
// so bleibt der Abgleich auch beim ersten Mal mit vielen GB bedienbar.

const (
	dlBatchBytes = 24 << 20 // so viel pro FETCH-Befehl
	dlBatchMax   = 50
)

// budget begrenzt, wie viel ein Abgleichdurchlauf herunterlädt.
type budget struct {
	bytes int64
	until time.Time
}

func newBudget(bytes int64, d time.Duration) *budget {
	return &budget{bytes: bytes, until: time.Now().Add(d)}
}

func (b *budget) left() bool { return b.bytes > 0 && time.Now().Before(b.until) }

// Budgets: ein normaler Durchlauf und die Sofort-Benachrichtigung (IDLE).
var (
	syncBudget  = func() *budget { return newBudget(512<<20, 45*time.Second) }
	watchBudget = func() *budget { return newBudget(64<<20, 15*time.Second) }
)

// archivable: Entwürfe werden nicht archiviert (sie ändern sich ständig und
// sind noch keine Korrespondenz).
func archivable(f *store.Folder) bool { return f.SpecialUse != string(imap.MailboxAttrDrafts) }

// download lädt noch nicht archivierte Mails des (ausgewählten) Ordners.
func (s *Syncer) download(ctx context.Context, c *imapclient.Client, f *store.Folder, b *budget) error {
	if s.Archive == nil || b == nil || !archivable(f) || !s.st.HasUnarchived(ctx, f.ID) {
		return nil
	}
	acc, err := s.st.Account(ctx, f.AccountID)
	if err != nil {
		return err
	}
	tried := map[int64]bool{}
	for b.left() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pend, err := s.st.Unarchived(ctx, f.ID, 200)
		if err != nil {
			return err
		}
		var need []store.Pending
		progress := false
		for _, p := range pend {
			if tried[p.ID] {
				continue
			}
			// gleiche Mail schon im Archiv (z. B. nur verschoben)? Dann nicht erneut laden.
			if id := s.st.ArchiveMatch(ctx, f.AccountID, p.MessageID, p.Size); id > 0 {
				if err := s.st.LinkArchive(ctx, p.ID, id); err != nil {
					return err
				}
				progress = true
				continue
			}
			need = append(need, p)
		}
		if len(need) == 0 {
			if !progress {
				return nil // nichts mehr zu tun (oder nur Mails, die gerade verschwunden sind)
			}
			continue
		}
		// eine Portion zusammenstellen
		var batch []store.Pending
		var size int64
		for _, p := range need {
			if len(batch) > 0 && (size+p.Size > dlBatchBytes || len(batch) >= dlBatchMax) {
				break
			}
			batch = append(batch, p)
			size += p.Size
		}
		if err := s.fetchArchive(ctx, c, f, acc, batch); err != nil {
			return err
		}
		for _, p := range batch {
			tried[p.ID] = true
		}
		b.bytes -= size
	}
	if s.st.HasUnarchived(ctx, f.ID) {
		s.dlMore.Store(true) // im nächsten Durchlauf (gleich) weiter
	}
	return nil
}

func (s *Syncer) fetchArchive(ctx context.Context, c *imapclient.Client, f *store.Folder, acc *store.Account, batch []store.Pending) error {
	byUID := make(map[uint32]store.Pending, len(batch))
	var set imap.UIDSet
	for _, p := range batch {
		byUID[p.UID] = p
		set.AddNum(imap.UID(p.UID))
	}
	sec := &imap.FetchItemBodySection{Peek: true}
	msgs, err := c.Fetch(set, &imap.FetchOptions{UID: true, InternalDate: true, BodySection: []*imap.FetchItemBodySection{sec}}).Collect()
	if err != nil {
		return err
	}
	for _, m := range msgs {
		p, ok := byUID[uint32(m.UID)]
		if !ok {
			continue
		}
		raw := m.FindBodySection(sec)
		if len(raw) == 0 {
			continue
		}
		meta := archive.Meta{AccountID: acc.ID, AccountName: acc.Name, OwnerID: acc.OwnerID, Folder: f.Name, Source: "abgleich"}
		if !m.InternalDate.IsZero() {
			meta.Received = m.InternalDate.Unix()
		}
		if msg, err := s.st.Message(ctx, p.ID); err == nil {
			meta.Msg = msg
		}
		id, err := s.Archive.Put(ctx, raw, meta)
		if err != nil {
			return err
		}
		if err := s.st.LinkArchive(ctx, p.ID, id); err != nil {
			return err
		}
	}
	return nil
}
