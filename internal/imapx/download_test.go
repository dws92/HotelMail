package imapx

import (
	"context"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"hotelmail/internal/archive"
	"hotelmail/internal/store"
)

const mailDraft = "From: info@hotel-test.de\r\nTo: gast@example.com\r\nSubject: Entwurf Angebot\r\nMessage-ID: <d4@hotel-test.de>\r\nContent-Type: text/plain\r\n\r\nnoch nicht fertig\r\n"

func countArchive(t *testing.T, e *env) int {
	t.Helper()
	var n int
	e.st.DB.QueryRow(`SELECT count(*) FROM archive`).Scan(&n)
	return n
}

func TestDownloadIntoArchive(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	arc, err := archive.Open(t.TempDir(), e.box, e.st)
	if err != nil {
		t.Fatal(err)
	}
	e.syncer.Archive = arc
	if err := e.admin.Create("Entwürfe", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	appendMsg(t, e.admin, "INBOX", mailPlain)
	appendMsg(t, e.admin, "INBOX", mailHTML)
	appendMsg(t, e.admin, "Archiv/2024", mailAttach)
	appendMsg(t, e.admin, "Entwürfe", mailDraft, imap.FlagDraft)

	// Erster Durchlauf mit sehr kleinem Budget: nicht alles auf einmal, aber „weiter“ vermerkt
	old := syncBudget
	syncBudget = func() *budget { return newBudget(1, time.Minute) }
	e.syncer.dlMore.Store(false)
	e.sync(t)
	syncBudget = old
	if n := countArchive(t, e); n != 2 || !e.syncer.dlMore.Load() {
		t.Fatalf("nach dem ersten Durchlauf: %d archiviert, weiter=%v", n, e.syncer.dlMore.Load())
	}
	e.syncer.dlMore.Store(false)
	e.sync(t)
	if n := countArchive(t, e); n != 3 || e.syncer.dlMore.Load() {
		t.Fatalf("nach dem zweiten Durchlauf: %d archiviert, weiter=%v", n, e.syncer.dlMore.Load())
	}
	// Entwurf nicht archiviert, alle anderen mit Archivkopie
	rows, _ := e.st.DB.Query(`SELECT m.subject, m.archive_id, f.name FROM messages m JOIN folders f ON f.id=m.folder_id`)
	seen := 0
	for rows.Next() {
		var subj, folder string
		var aid int64
		rows.Scan(&subj, &aid, &folder)
		seen++
		if (folder == "Entwürfe") != (aid == 0) {
			t.Errorf("%s in %s: archive_id=%d", subj, folder, aid)
		}
		if aid != 0 {
			ent, raw, err := arc.Entry(ctx, aid)
			if err != nil || ent.Subject != subj || len(raw) == 0 {
				t.Errorf("Archiv %d: %v %q", aid, err, ent.Subject)
			}
		}
	}
	rows.Close()
	if seen != 4 {
		t.Fatalf("%d Mails im Index", seen)
	}
	hit := e.search(t, "familie")[0]
	_, raw, _ := arc.Entry(ctx, hit.ArchiveID)
	if string(raw) != mailPlain {
		t.Fatal("Archivkopie ist nicht die Originalmail")
	}

	// In Outlook verschoben: kein neuer Download, gleicher Archiveintrag
	if _, err := e.admin.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.admin.Move(imap.UIDSetNum(imap.UID(hit.UID)), "Archiv").Wait(); err != nil {
		t.Fatal(err)
	}
	e.sync(t)
	moved := e.search(t, "familie")
	if len(moved) != 1 || moved[0].ArchiveID != hit.ArchiveID || countArchive(t, e) != 3 {
		t.Fatalf("nach Verschieben: %d Treffer, Archiv %d (vorher %d), %d Einträge", len(moved), moved[0].ArchiveID, hit.ArchiveID, countArchive(t, e))
	}

	// Woanders endgültig gelöscht: aus dem Postfach weg, im Archiv bleibt sie
	if _, err := e.admin.Select("Archiv", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	if err := e.admin.Store(imap.UIDSetNum(imap.UID(moved[0].UID)), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.admin.Expunge().Close(); err != nil {
		t.Fatal(err)
	}
	e.sync(t)
	if len(e.search(t, "familie")) != 0 {
		t.Fatal("gelöschte Mail noch im Postfach-Index")
	}
	list, _, _ := e.st.ListArchive(ctx, e.acc.ID, storeQuery("familie"), "", 10)
	if len(list) != 1 || list[0].MessageRef != 0 {
		t.Fatalf("Archiv nach dem Löschen: %+v", list)
	}
}

func storeQuery(q string) store.Query { return store.ParseQuery(q) }
