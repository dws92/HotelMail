package imapx

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"hotelmail/internal/store"
)

// Sofort-Abgleich des Posteingangs: pro Postfach eine dauerhafte Verbindung,
// die per IMAP IDLE auf Änderungen wartet. Wird eine Mail in Outlook, auf dem
// Handy oder in einem anderen Programm gelesen, verschoben oder gelöscht, meldet
// der Server das sofort, und der Posteingang wird neu abgeglichen. Die übrigen
// Ordner gleicht weiterhin der regelmäßige Abgleich ab.
//
// Kann der Server kein IDLE, wird der Posteingang alle watchPoll abgefragt.

var (
	watchRefresh = 10 * time.Minute // IDLE spätestens so oft beenden und abgleichen
	watchPoll    = 30 * time.Second // ohne IDLE
	watchSettle  = 700 * time.Millisecond
	watchRescan  = time.Minute // Liste der Postfächer neu lesen
)

func (s *Syncer) watchAll(ctx context.Context) {
	running := map[int64]context.CancelFunc{}
	defer func() {
		for _, stop := range running {
			stop()
		}
	}()
	for {
		accs, err := s.st.Accounts(ctx)
		if err == nil {
			seen := map[int64]bool{}
			for _, a := range accs {
				seen[a.ID] = true
				if running[a.ID] == nil {
					wctx, stop := context.WithCancel(ctx)
					running[a.ID] = stop
					go s.watchAccount(wctx, a.ID)
				}
			}
			for id, stop := range running {
				if !seen[id] { // Postfach entfernt
					stop()
					delete(running, id)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(watchRescan):
		}
	}
}

func (s *Syncer) watchAccount(ctx context.Context, accountID int64) {
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		a, err := s.st.Account(ctx, accountID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return
			}
		} else {
			start := time.Now()
			err = s.watchSession(ctx, a)
			if time.Since(start) > 5*time.Minute {
				backoff = 5 * time.Second // lief eine Weile: sofort neu verbinden
			}
			if err != nil && ctx.Err() == nil {
				var wait *AuthWaitError
				if !errors.As(err, &wait) {
					s.log.Debug("Sofort-Abgleich unterbrochen", "konto", a.Name, "err", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 5*time.Minute)
	}
}

func (s *Syncer) watchSession(ctx context.Context, a *store.Account) error {
	notify := make(chan struct{}, 1)
	poke := func() {
		select {
		case notify <- struct{}{}:
		default:
		}
	}
	uh := &imapclient.UnilateralDataHandler{
		Expunge: func(uint32) { poke() },
		Mailbox: func(d *imapclient.UnilateralDataMailbox) {
			if d.NumMessages != nil {
				poke()
			}
		},
		Fetch: func(m *imapclient.FetchMessageData) {
			_, _ = m.Collect() // Daten abholen, sonst blockiert die Verbindung
			poke()
		},
	}
	c, err := s.Guard.dial(a, s.box, s.AllowInsecure, uh)
	if err != nil {
		return err
	}
	defer func() {
		_ = c.Logout().Wait()
		c.Close()
	}()
	canIdle := c.Caps().Has(imap.CapIdle) || c.Caps().Has(imap.CapIMAP4rev2)
	condstore := c.Caps().Has(imap.CapCondStore)

	for {
		if err := s.syncInbox(ctx, c, a.ID, condstore); err != nil {
			return err
		}
		select { // Meldungen aus dem eigenen Abgleich verwerfen
		case <-notify:
		default:
		}
		if !canIdle {
			select {
			case <-ctx.Done():
				return nil
			case <-c.Closed():
				return errors.New("Verbindung getrennt")
			case <-time.After(watchPoll):
			}
			continue
		}
		idle, err := c.Idle()
		if err != nil {
			return err
		}
		select {
		case <-notify:
		case <-time.After(watchRefresh):
		case <-ctx.Done():
		case <-c.Closed():
		}
		if err := idle.Close(); err != nil {
			return err
		}
		if err := idle.Wait(); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		// kurz warten: Outlook verschiebt mehrere Mails oft in mehreren Schritten
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(watchSettle):
		}
	}
}

// syncInbox gleicht nur den Posteingang ab – auf der IDLE-Verbindung.
func (s *Syncer) syncInbox(ctx context.Context, c *imapclient.Client, accountID int64, condstore bool) error {
	s.running.Lock()
	defer s.running.Unlock()
	fs, err := s.st.Folders(ctx, accountID)
	if err != nil {
		return err
	}
	for _, f := range fs {
		if strings.EqualFold(f.Name, "INBOX") && !f.NoSelect {
			return s.syncFolder(ctx, c, f, condstore, watchBudget())
		}
	}
	return errNoInbox
}

// errNoInbox: Posteingang noch nicht eingelesen – der regelmäßige Abgleich legt ihn an.
var errNoInbox = errors.New("Posteingang noch nicht eingelesen")
