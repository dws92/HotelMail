package archive

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hotelmail/internal/secret"
	"hotelmail/internal/store"
)

const mail1 = "From: Gast <gast@example.com>\r\nTo: info@hotel.de\r\nSubject: Rechnung Zimmer 12\r\nMessage-ID: <r12@example.com>\r\nDate: Mon, 02 Dec 2024 10:00:00 +0100\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=B\r\n\r\n--B\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nAnbei die Stornogebühr.\r\n--B\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"rechnung.pdf\"\r\nContent-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQK\r\n--B--\r\n"

func setup(t *testing.T) (*Archive, *store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secret.New(bytes.Repeat([]byte{7}, 32))
	a, err := Open(dir, box, st)
	if err != nil {
		t.Fatal(err)
	}
	return a, st, dir
}

func TestPutRawDedupAndSearch(t *testing.T) {
	a, st, _ := setup(t)
	ctx := context.Background()
	id, err := a.Put(ctx, []byte(mail1), Meta{AccountID: 1, AccountName: "Hotel", Folder: "INBOX", Source: "abgleich"})
	if err != nil {
		t.Fatal(err)
	}
	id2, err := a.Put(ctx, []byte(mail1), Meta{AccountID: 1, AccountName: "Hotel", Folder: "Papierkorb", Source: "abgleich"})
	if err != nil || id2 != id {
		t.Fatalf("gleiche Mail muss denselben Eintrag liefern: %d %d %v", id, id2, err)
	}
	e, raw, err := a.Entry(ctx, id)
	if err != nil || string(raw) != mail1 {
		t.Fatalf("Originalmail nicht unverändert: %v", err)
	}
	if e.Subject != "Rechnung Zimmer 12" || e.FromAddr != "gast@example.com" || e.MessageID != "r12@example.com" || !e.HasAttach || e.AttachNames != "rechnung.pdf" {
		t.Fatalf("Kopfdaten: %+v", e)
	}
	// Datei ist verschlüsselt: kein Klartext auf der Platte
	data, _ := os.ReadFile(a.path(e.SHA256))
	if bytes.Contains(data, []byte("Stornogeb")) || bytes.Contains(data, []byte("Rechnung")) {
		t.Fatal("Archivdatei enthält Klartext")
	}
	for _, q := range []string{"stornogebühr", "rechnung", "von:gast", "anhang:rechnung"} {
		list, _, err := st.ListArchive(ctx, 1, store.ParseQuery(q), "", 10)
		if err != nil || len(list) != 1 {
			t.Errorf("Suche %q: %d Treffer, %v", q, len(list), err)
		}
	}
	if list, _, _ := st.ListArchive(ctx, 2, store.ParseQuery("rechnung"), "", 10); len(list) != 0 {
		t.Error("anderes Postfach darf nichts finden")
	}
	// anderes Postfach, gleiche Mail: eigener Eintrag
	if id3, _ := a.Put(ctx, []byte(mail1), Meta{AccountID: 2, AccountName: "Restaurant", Source: "abgleich"}); id3 == id {
		t.Error("je Postfach ein eigener Eintrag erwartet")
	}
}

func TestImmutableAndVerify(t *testing.T) {
	a, st, _ := setup(t)
	ctx := context.Background()
	var ids []int64
	for i, subj := range []string{"Eins", "Zwei", "Drei"} {
		raw := strings.Replace(mail1, "Rechnung Zimmer 12", subj, 1) + strings.Repeat(" ", i)
		id, err := a.Put(ctx, []byte(raw), Meta{AccountID: 1, AccountName: "Hotel", Source: "abgleich"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rep, err := a.Verify(ctx, nil)
	if err != nil || rep.Entries != 3 || len(rep.Problems) != 0 {
		t.Fatalf("Prüfung eines intakten Archivs: %+v %v", rep, err)
	}
	// Löschen und Ändern verweigert die Datenbank
	if _, err := st.DB.Exec(`DELETE FROM archive WHERE id=?`, ids[1]); err == nil {
		t.Fatal("Löschen aus dem Archiv muss scheitern")
	}
	if _, err := st.DB.Exec(`UPDATE archive SET subject='x' WHERE id=?`, ids[1]); err == nil {
		t.Fatal("Ändern im Archiv muss scheitern")
	}
	// Wer die Sperre umgeht, wird bei der Prüfung entdeckt
	st.DB.Exec(`DROP TRIGGER archive_no_update`)
	st.DB.Exec(`DROP TRIGGER archive_no_delete`)
	st.DB.Exec(`UPDATE archive SET subject='geändert' WHERE id=?`, ids[0])
	st.DB.Exec(`DELETE FROM archive WHERE id=?`, ids[1])
	e, _ := st.ArchiveEntry(ctx, ids[2])
	os.Chmod(a.path(e.SHA256), 0o600)
	data, _ := os.ReadFile(a.path(e.SHA256))
	data[len(data)-5] ^= 1
	os.WriteFile(a.path(e.SHA256), data, 0o600)
	rep, _ = a.Verify(ctx, nil)
	joined := strings.Join(rep.Problems, "\n")
	for _, want := range []string{"Eintrag 1: Daten wurden verändert", "Einträge 2 bis 2 fehlen", "Eintrag 3: Kette unterbrochen", "beschädigt"} {
		if !strings.Contains(joined, want) {
			t.Errorf("Prüfung meldet nicht %q:\n%s", want, joined)
		}
	}
	if _, err := a.Raw(e.SHA256); err == nil {
		t.Error("veränderte Datei darf nicht gelesen werden")
	}
}

// Mit anderem Schlüssel lässt sich nichts lesen.
func TestWrongKey(t *testing.T) {
	a, st, dir := setup(t)
	ctx := context.Background()
	id, _ := a.Put(ctx, []byte(mail1), Meta{AccountID: 1, AccountName: "Hotel", Source: "abgleich"})
	other, _ := secret.New(bytes.Repeat([]byte{8}, 32))
	b, _ := Open(dir, other, st)
	if _, _, err := b.Entry(ctx, id); err == nil {
		t.Fatal("falscher Schlüssel darf nicht entschlüsseln")
	}
}
