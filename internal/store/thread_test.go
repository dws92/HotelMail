package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestThreadAcrossFolders(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	acc, _ := st.CreateAccount(ctx, &Account{Name: "H", IMAPHost: "x", IMAPPort: 993, IMAPSecurity: "tls", IMAPUser: "u", IMAPPass: []byte{1}, SMTPSecurity: "tls", SMTPPort: 465})
	inbox, _ := st.UpsertFolder(ctx, acc, "INBOX", "/", "", false)
	sent, _ := st.UpsertFolder(ctx, acc, "Gesendet", "/", `\Sent`, false)
	archiv, _ := st.UpsertFolder(ctx, acc, "Archiv/2024", "/", "", false)

	ins := func(folder int64, uid uint32, id, irt, refs, subj string, date int64) {
		t.Helper()
		m := &Message{FolderID: folder, UID: uid, MessageID: id, InReplyTo: irt, References: refs, Subject: subj, Date: date}
		if err := st.InsertMessages(ctx, []*Message{m}, []IndexDoc{{}}); err != nil {
			t.Fatal(err)
		}
	}
	// Anfrage liegt inzwischen im Archiv, Antwort in Gesendet, Rückfrage im Posteingang
	ins(archiv, 1, "a@gast", "", "", "Hochzeit", 100)
	ins(sent, 1, "b@hotel", "a@gast", "<a@gast>", "AW: Hochzeit", 200)
	// Gast-Programm schickt nur In-Reply-To, keine References
	ins(inbox, 1, "c@gast", "b@hotel", "", "AW: AW: Hochzeit", 300)
	// Kopie derselben Mail in zwei Ordnern
	ins(inbox, 2, "b@hotel", "a@gast", "<a@gast>", "AW: Hochzeit", 200)
	// fremdes Gespräch
	ins(inbox, 3, "z@other", "", "", "Newsletter", 250)

	last, _ := st.MessageByKey(ctx, "c@gast")
	if last.ThreadID != "a@gast" {
		t.Fatalf("Gesprächs-ID über In-Reply-To: %q", last.ThreadID)
	}
	th, err := st.Thread(ctx, last)
	if err != nil {
		t.Fatal(err)
	}
	var subj []string
	for _, m := range th {
		subj = append(subj, m.MessageID)
	}
	if len(th) != 3 || th[0].MessageID != "a@gast" || th[2].MessageID != "c@gast" {
		t.Fatalf("Verlauf: %v", subj)
	}
	if th[0].FolderID != archiv || th[0].ThreadSize != 3 {
		t.Fatalf("Archiv-Mail: folder=%d size=%d", th[0].FolderID, th[0].ThreadSize)
	}

	// Notizen aus dem Verlauf
	u := &User{ID: 0, Username: "x"}
	hash := "x"
	uid, _ := st.CreateUser(ctx, "anna", "Anna", hash, "admin")
	u.ID = uid
	if _, err := st.AddComment(ctx, "a@gast", u, "Festsaal ist frei"); err != nil {
		t.Fatal(err)
	}
	th, _ = st.Thread(ctx, last)
	tc, err := st.ThreadComments(ctx, th, last)
	if err != nil || len(tc) != 1 || tc[0].Subject != "Hochzeit" {
		t.Fatalf("Verlaufsnotizen: %v %+v", err, tc)
	}

	// Priorität
	if err := st.SetPriority(ctx, "c@gast", PrioUrgent, uid); err != nil {
		t.Fatal(err)
	}
	st.SetPriority(ctx, "z@other", PrioLow, uid)
	imp, _ := st.Important(ctx, 0, nil)
	if len(imp) != 1 || imp[0].MessageID != "c@gast" || imp[0].Priority != PrioUrgent {
		t.Fatalf("Wichtig: %+v", imp)
	}
	if res, _, _ := st.Search(ctx, ParseQuery("prio:hoch"), Sort{}, "", 50); len(res) != 1 {
		t.Fatalf("prio:hoch: %d", len(res))
	}
	if res, _, _ := st.Search(ctx, ParseQuery("prio:niedrig"), Sort{}, "", 50); len(res) != 1 || res[0].MessageID != "z@other" {
		t.Fatalf("prio:niedrig: %+v", res)
	}
	// erledigt -> nicht mehr unter „Wichtig“
	st.Assign(ctx, "c@gast", uid, "erledigt", u)
	if n := st.CountImportant(ctx); n != 0 {
		t.Fatalf("erledigte Mail zählt noch: %d", n)
	}
	st.SetPriority(ctx, "c@gast", 0, uid)
	if p := st.Priority(ctx, "c@gast"); p != 0 {
		t.Fatal("Priorität nicht entfernt")
	}
}

// Bestehende Datenbanken: die Migration berechnet die Gesprächs-ID nachträglich.
func TestThreadMigrationBackfill(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	acc, _ := st.CreateAccount(ctx, &Account{Name: "H", IMAPHost: "x", IMAPPort: 993, IMAPSecurity: "tls", IMAPUser: "u", IMAPPass: []byte{1}, SMTPSecurity: "tls", SMTPPort: 465})
	f, _ := st.UpsertFolder(ctx, acc, "INBOX", "/", "", false)
	st.DB.Exec(`INSERT INTO messages(folder_id,uid,message_id,in_reply_to,refs) VALUES(?,1,'r2@x','r1@x','<r0@x> <r1@x>')`, f)
	st.DB.Exec(`UPDATE messages SET thread_id=''`)
	rewind7(st)
	st.DB.Exec(`PRAGMA user_version=5`)
	st.DB.Exec(`DROP TABLE priorities`)
	st.DB.Exec(`DROP INDEX messages_thread`)
	st.DB.Exec(`ALTER TABLE messages DROP COLUMN thread_id`)
	st.DB.Exec(`ALTER TABLE messages DROP COLUMN importance`)
	st.Close()
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var tid string
	st.DB.QueryRow(`SELECT thread_id FROM messages`).Scan(&tid)
	if tid != "r0@x" {
		t.Fatalf("nachberechnet: %q", tid)
	}
}
