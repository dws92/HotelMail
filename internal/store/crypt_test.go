package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"hotelmail/internal/secret"
)

func newKey(t testing.TB) *secret.Box {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	b, err := secret.New(k)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Auf der Festplatte (Datenbank + WAL) darf von Vorschau und Notizen nichts im
// Klartext stehen – lesbar sind sie nur über den Store mit dem richtigen Schlüssel.
func TestFieldEncryption(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "t.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	box := newKey(t)
	st.SetCipher(box)
	acc, _ := st.CreateAccount(ctx, &Account{Name: "H", IMAPHost: "x", IMAPPort: 993, IMAPSecurity: "tls", IMAPUser: "u", IMAPPass: []byte{1}, SMTPSecurity: "tls", SMTPPort: 465})
	f, _ := st.UpsertFolder(ctx, acc, "INBOX", "/", "", false)
	uid, _ := st.CreateUser(ctx, "anna", "Anna", "x", "admin")
	mid, _ := st.CreateUser(ctx, "max", "Max", "x", "user")
	anna, _ := st.UserByID(ctx, uid)

	m := &Message{FolderID: f, UID: 1, MessageID: "a@gast", Subject: "Anfrage", Date: 1,
		Snippet: "Kreditkarte 4111-VORSCHAU-GEHEIM des Gastes"}
	if err := st.InsertMessages(ctx, []*Message{m}, []IndexDoc{{Body: "x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddComment(ctx, "a@gast", anna, "@max Gast hat NOTIZ-GEHEIM Allergie"); err != nil {
		t.Fatal(err)
	}

	got, _ := st.MessageByKey(ctx, "a@gast")
	if got.Snippet != m.Snippet {
		t.Fatalf("Vorschau entschlüsselt: %q", got.Snippet)
	}
	cs, _ := st.Comments(ctx, "a@gast")
	if len(cs) != 1 || cs[0].Body != "@max Gast hat NOTIZ-GEHEIM Allergie" {
		t.Fatalf("Notiz: %+v", cs)
	}
	_, notes, _ := st.ForMe(ctx, mid, nil)
	if n := notes["a@gast"]; n == nil || n.Text != "@max Gast hat NOTIZ-GEHEIM Allergie" {
		t.Fatalf("Benachrichtigung: %+v", n)
	}
	// Liste/Sortierung nutzt einen eigenen Abfrageweg
	list, _, _ := st.ListFolder(ctx, f, Sort{}, "", 10)
	if len(list) != 1 || list[0].Snippet != m.Snippet {
		t.Fatalf("Liste: %+v", list)
	}

	if _, err := st.DB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	assertNoPlaintext(t, dir, "VORSCHAU-GEHEIM", "NOTIZ-GEHEIM")

	// Falscher Schlüssel: nichts lesbar, aber auch kein Absturz
	st2, _ := Open(path)
	defer st2.Close()
	st2.SetCipher(newKey(t))
	got, _ = st2.MessageByKey(ctx, "a@gast")
	cs, _ = st2.Comments(ctx, "a@gast")
	if got.Snippet != "" || cs[0].Body != "" {
		t.Fatalf("mit falschem Schlüssel lesbar: %q %q", got.Snippet, cs[0].Body)
	}
}

// Datenbanken älterer Versionen enthalten Klartext; der wird einmalig
// nachverschlüsselt, ohne etwas zu verlieren.
func TestEncryptExisting(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "t.db")
	st, _ := Open(path) // ohne Schlüssel = wie eine ältere Version
	acc, _ := st.CreateAccount(ctx, &Account{Name: "H", IMAPHost: "x", IMAPPort: 993, IMAPSecurity: "tls", IMAPUser: "u", IMAPPass: []byte{1}, SMTPSecurity: "tls", SMTPPort: 465})
	f, _ := st.UpsertFolder(ctx, acc, "INBOX", "/", "", false)
	uid, _ := st.CreateUser(ctx, "anna", "Anna", "x", "admin")
	anna, _ := st.UserByID(ctx, uid)
	var msgs []*Message
	for i := range 1234 { // mehr als eine Portion
		msgs = append(msgs, &Message{FolderID: f, UID: uint32(i + 1), MessageID: fmt.Sprintf("m%d@x", i), Date: int64(i),
			Snippet: fmt.Sprintf("ALT-KLARTEXT Nummer %d", i)})
	}
	if err := st.InsertMessages(ctx, msgs, make([]IndexDoc, len(msgs))); err != nil {
		t.Fatal(err)
	}
	_, _ = st.AddComment(ctx, "m5@x", anna, "ALT-NOTIZ zur Mail")
	empty := &Message{FolderID: f, UID: 99999, MessageID: "leer@x"}
	_ = st.InsertMessages(ctx, []*Message{empty}, []IndexDoc{{}})

	box := newKey(t)
	st.SetCipher(box)
	n, err := st.EncryptExisting(ctx)
	if err != nil || n != 1235 {
		t.Fatalf("nachverschlüsselt: %d %v", n, err)
	}
	if n, _ := st.EncryptExisting(ctx); n != 0 {
		t.Fatalf("zweiter Lauf: %d", n)
	}
	m, _ := st.MessageByKey(ctx, "m1000@x")
	cs, _ := st.Comments(ctx, "m5@x")
	if m.Snippet != "ALT-KLARTEXT Nummer 1000" || cs[0].Body != "ALT-NOTIZ zur Mail" {
		t.Fatalf("nach Umstellung: %q %+v", m.Snippet, cs)
	}
	if m, _ := st.MessageByKey(ctx, "leer@x"); m.Snippet != "" {
		t.Fatalf("leere Vorschau: %q", m.Snippet)
	}
	var plain int
	_ = st.DB.QueryRow(`SELECT count(*) FROM messages WHERE typeof(snippet)='text' AND snippet<>''`).Scan(&plain)
	if plain != 0 {
		t.Fatalf("%d Klartext-Vorschauen übrig", plain)
	}
	_, _ = st.DB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	st.Close()
	// VACUUM hat auch die alten Seiten überschrieben
	assertNoPlaintext(t, dir, "ALT-KLARTEXT", "ALT-NOTIZ")
}

func assertNoPlaintext(t *testing.T, dir string, needles ...string) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "t.db*"))
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		for _, n := range needles {
			if bytes.Contains(raw, []byte(n)) {
				t.Errorf("%s enthält Klartext %q", filepath.Base(f), n)
			}
		}
	}
}

// Liste mit 100 Mails – der Normalfall in der Oberfläche.
func BenchmarkListFolder(b *testing.B) {
	for _, enc := range []bool{false, true} {
		b.Run(fmt.Sprintf("verschluesselt=%v", enc), func(b *testing.B) {
			ctx := context.Background()
			st, _ := Open(filepath.Join(b.TempDir(), "t.db"))
			defer st.Close()
			if enc {
				st.SetCipher(newKey(b))
			}
			acc, _ := st.CreateAccount(ctx, &Account{Name: "H", IMAPHost: "x", IMAPPort: 993, IMAPSecurity: "tls", IMAPUser: "u", IMAPPass: []byte{1}, SMTPSecurity: "tls", SMTPPort: 465})
			f, _ := st.UpsertFolder(ctx, acc, "INBOX", "/", "", false)
			var msgs []*Message
			for i := range 2000 {
				msgs = append(msgs, &Message{FolderID: f, UID: uint32(i + 1), MessageID: fmt.Sprintf("m%d@x", i), Date: int64(i),
					Subject: "Anfrage Zimmer", Snippet: "Sehr geehrte Damen und Herren, wir möchten vom 12. bis 15. März ein Doppelzimmer mit Frühstück buchen und fragen nach …"})
			}
			if err := st.InsertMessages(ctx, msgs, make([]IndexDoc, len(msgs))); err != nil {
				b.Fatal(err)
			}
			b.ResetTimer()
			for b.Loop() {
				if _, _, err := st.ListFolder(ctx, f, Sort{}, "", 100); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
