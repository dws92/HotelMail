package imapx

import (
	"context"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
)

func (e *env) inboxCount(t *testing.T) int {
	t.Helper()
	f, err := e.st.FolderByName(context.Background(), e.acc.ID, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	n, err := e.st.CountFolder(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Outlook „Als gelöscht markieren“: die Mail bleibt auf dem Server, ist aber weg.
func TestDeletedFlagHidesMessage(t *testing.T) {
	e := setup(t)
	appendMsg(t, e.admin, "INBOX", mailPlain)
	appendMsg(t, e.admin, "INBOX", mailAttach)
	e.sync(t)
	if n := e.inboxCount(t); n != 2 {
		t.Fatalf("vorher %d Mails", n)
	}
	gen := e.syncer.Changes(e.acc.ID)
	if _, err := e.admin.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	set := imap.SeqSetNum(1)
	flags := &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}
	if err := e.admin.Store(set, flags, nil).Close(); err != nil {
		t.Fatal(err)
	}
	e.sync(t)
	if n := e.inboxCount(t); n != 1 {
		t.Fatalf("zum Löschen markierte Mail noch sichtbar: %d", n)
	}
	if e.syncer.Changes(e.acc.ID) == gen {
		t.Fatal("Änderungszähler nicht erhöht")
	}
	e.sync(t) // bleibt weg, wird nicht neu geladen
	if n := e.inboxCount(t); n != 1 {
		t.Fatalf("nach zweitem Abgleich: %d", n)
	}
	flags.Op = imap.StoreFlagsDel
	if err := e.admin.Store(set, flags, nil).Close(); err != nil {
		t.Fatal(err)
	}
	e.sync(t)
	if n := e.inboxCount(t); n != 2 {
		t.Fatalf("Löschmarkierung entfernt, Mail fehlt: %d", n)
	}
}

// Wird eine Mail in einem anderen Programm verschoben, verschwindet sie per IDLE
// sofort aus dem Posteingang – ohne auf den regelmäßigen Abgleich zu warten.
func TestWatchInboxImmediate(t *testing.T) {
	old := watchSettle
	watchSettle = 50 * time.Millisecond
	t.Cleanup(func() { watchSettle = old })
	e := setup(t)
	appendMsg(t, e.admin, "INBOX", mailPlain)
	appendMsg(t, e.admin, "INBOX", mailHTML)
	e.syncer.Interval = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go e.syncer.Run(ctx)

	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("%s: nicht innerhalb von 5 s", what)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	waitFor("erster Abgleich", func() bool {
		f, err := e.st.FolderByName(context.Background(), e.acc.ID, "INBOX")
		if err != nil {
			return false
		}
		n, _ := e.st.CountFolder(context.Background(), f.ID)
		return n == 2
	})
	time.Sleep(300 * time.Millisecond) // IDLE-Verbindung steht

	gen := e.syncer.Changes(e.acc.ID)
	if _, err := e.admin.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.admin.Move(imap.SeqSetNum(1), "Archiv").Wait(); err != nil {
		t.Fatal(err)
	}
	waitFor("Verschieben in anderem Programm", func() bool { return e.inboxCount(t) == 1 })
	// der Zähler steigt erst nach dem Speichern im Index – kurz darauf warten
	waitFor("Änderungszähler erhöht", func() bool { return e.syncer.Changes(e.acc.ID) != gen })

	// gelesen in einem anderen Programm
	if err := e.admin.Store(imap.SeqSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}, nil).Close(); err != nil {
		t.Fatal(err)
	}
	waitFor("gelesen in anderem Programm", func() bool {
		f, _ := e.st.FolderByName(context.Background(), e.acc.ID, "INBOX")
		f, _ = e.st.Folder(context.Background(), f.ID)
		return f.Unread == 0
	})

	// neue Mail
	appendMsg(t, e.admin, "INBOX", mailAttach)
	waitFor("neue Mail", func() bool { return e.inboxCount(t) == 2 })
}
