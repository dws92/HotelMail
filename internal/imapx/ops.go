package imapx

import (
	"context"
	"errors"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

const maxMessageSize = 60 << 20

// FetchRaw lädt die komplette Nachricht (inkl. Anhänge) vom Server, ohne sie
// als gelesen zu markieren.
func (p *Pool) FetchRaw(ctx context.Context, accountID int64, folder string, uid uint32) ([]byte, error) {
	var raw []byte
	err := p.Do(ctx, accountID, folder, func(c *imapclient.Client) error {
		sec := &imap.FetchItemBodySection{Peek: true}
		msgs, err := c.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{UID: true, RFC822Size: true, BodySection: []*imap.FetchItemBodySection{sec}}).Collect()
		if err != nil {
			return err
		}
		if len(msgs) == 0 {
			return errors.New("Nachricht nicht mehr auf dem Server")
		}
		if msgs[0].RFC822Size > maxMessageSize {
			return errors.New("Nachricht zu groß")
		}
		raw = msgs[0].FindBodySection(sec)
		return nil
	})
	return raw, err
}

var flagMap = map[string]imap.Flag{"seen": imap.FlagSeen, "flagged": imap.FlagFlagged, "answered": imap.FlagAnswered}

func (p *Pool) SetFlag(ctx context.Context, accountID int64, folder string, uid uint32, flag string, value bool) error {
	f, ok := flagMap[flag]
	if !ok {
		return errors.New("unbekanntes Flag")
	}
	op := imap.StoreFlagsAdd
	if !value {
		op = imap.StoreFlagsDel
	}
	return p.Do(ctx, accountID, folder, func(c *imapclient.Client) error {
		return c.Store(imap.UIDSetNum(imap.UID(uid)), &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{f}}, nil).Close()
	})
}

// Move verschiebt eine Nachricht. Ohne MOVE-Unterstützung: COPY + löschen.
func (p *Pool) Move(ctx context.Context, accountID int64, folder string, uid uint32, dest string) error {
	return p.Do(ctx, accountID, folder, func(c *imapclient.Client) error {
		set := imap.UIDSetNum(imap.UID(uid))
		if c.Caps().Has(imap.CapMove) {
			_, err := c.Move(set, dest).Wait()
			return err
		}
		if _, err := c.Copy(set, dest).Wait(); err != nil {
			return err
		}
		return expunge(c, set)
	})
}

// MoveMany verschiebt mehrere Nachrichten in einem Befehl (für Regeln),
// optional vorher als gelesen markiert.
func (p *Pool) MoveMany(ctx context.Context, accountID int64, folder string, uids []uint32, dest string, markRead bool) error {
	if len(uids) == 0 {
		return nil
	}
	set := imap.UIDSet{}
	for _, u := range uids {
		set.AddNum(imap.UID(u))
	}
	return p.Do(ctx, accountID, folder, func(c *imapclient.Client) error {
		if markRead {
			if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}, nil).Close(); err != nil {
				return err
			}
		}
		if c.Caps().Has(imap.CapMove) {
			_, err := c.Move(set, dest).Wait()
			return err
		}
		if _, err := c.Copy(set, dest).Wait(); err != nil {
			return err
		}
		return expunge(c, set)
	})
}

// Delete löscht eine Nachricht endgültig (nur im Papierkorb verwenden).
func (p *Pool) Delete(ctx context.Context, accountID int64, folder string, uid uint32) error {
	return p.Do(ctx, accountID, folder, func(c *imapclient.Client) error {
		return expunge(c, imap.UIDSetNum(imap.UID(uid)))
	})
}

func expunge(c *imapclient.Client, set imap.UIDSet) error {
	if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
		return err
	}
	if c.Caps().Has(imap.CapUIDPlus) {
		return c.UIDExpunge(set).Close()
	}
	return c.Expunge().Close()
}

// Append legt eine Nachricht in einem Ordner ab (z. B. "Gesendet").
func (p *Pool) Append(ctx context.Context, accountID int64, folder string, raw []byte, flags []imap.Flag) error {
	return p.Do(ctx, accountID, "", func(c *imapclient.Client) error {
		cmd := c.Append(folder, int64(len(raw)), &imap.AppendOptions{Flags: flags, Time: time.Now()})
		if _, err := cmd.Write(raw); err != nil {
			return err
		}
		if err := cmd.Close(); err != nil {
			return err
		}
		_, err := cmd.Wait()
		return err
	})
}

// DeleteByMessageID löscht alle Nachrichten mit dieser Message-ID aus einem
// Ordner – für die alte Kopie eines Entwurfs, auch wenn sie noch nicht im
// Index steht.
func (p *Pool) DeleteByMessageID(ctx context.Context, accountID int64, folder, msgID string) error {
	if msgID == "" {
		return nil
	}
	return p.Do(ctx, accountID, folder, func(c *imapclient.Client) error {
		res, err := c.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: msgID}}}, nil).Wait()
		if err != nil {
			return err
		}
		uids := res.AllUIDs()
		if len(uids) == 0 {
			return nil
		}
		return expunge(c, imap.UIDSetNum(uids...))
	})
}

// MarkAllRead setzt in einem Ordner alle Nachrichten auf gelesen (ein Befehl).
func (p *Pool) MarkAllRead(ctx context.Context, accountID int64, folder string) error {
	return p.Do(ctx, accountID, folder, func(c *imapclient.Client) error {
		all := imap.SeqSet{imap.SeqRange{Start: 1, Stop: 0}} // 1:*
		return c.Store(all, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}, nil).Close()
	})
}

// Ordner anlegen, umbenennen und löschen. Dabei ist immer der Posteingang
// ausgewählt, nie der betroffene Ordner (manche Server lehnen das sonst ab).

func (p *Pool) CreateFolder(ctx context.Context, accountID int64, name string) error {
	return p.Do(ctx, accountID, "INBOX", func(c *imapclient.Client) error {
		if err := c.Create(name, nil).Wait(); err != nil {
			return err
		}
		_ = c.Subscribe(name).Wait() // damit ihn auch Outlook und das Handy anzeigen
		return nil
	})
}

func (p *Pool) RenameFolder(ctx context.Context, accountID int64, from, to string) error {
	return p.Do(ctx, accountID, "INBOX", func(c *imapclient.Client) error {
		if err := c.Rename(from, to, nil).Wait(); err != nil {
			return err
		}
		_ = c.Unsubscribe(from).Wait()
		_ = c.Subscribe(to).Wait()
		return nil
	})
}

func (p *Pool) DeleteFolder(ctx context.Context, accountID int64, name string) error {
	return p.Do(ctx, accountID, "INBOX", func(c *imapclient.Client) error {
		if err := c.Delete(name).Wait(); err != nil {
			return err
		}
		_ = c.Unsubscribe(name).Wait()
		return nil
	})
}
