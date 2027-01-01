package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// rewind7 setzt eine Datenbank auf den Stand vor Migration 7 zurück (inkl. 8 und 9).
func rewind7(st *Store) {
	for _, q := range []string{
		`DROP TABLE autoreply_log`, `DROP TABLE autoreplies`,
		`ALTER TABLE templates DROP COLUMN shared`, `ALTER TABLE users DROP COLUMN avatar`, `ALTER TABLE users DROP COLUMN avatar_ver`, `DROP TABLE compose_drafts`, `DROP TABLE hotel_facts`, `DROP TABLE ai_drafts`, `DROP TABLE site_pages`, `DROP TABLE site_chunks`,
		`ALTER TABLE sessions DROP COLUMN local`, `ALTER TABLE users DROP COLUMN pin_hash`,
		`DROP TABLE archive`, `DROP TABLE archive_fts`, `DROP INDEX messages_unarchived`, `DROP INDEX messages_archive`,
		`ALTER TABLE messages DROP COLUMN archive_id`,
		`ALTER TABLE templates DROP COLUMN body_html`,
		`DROP TABLE account_users`, `ALTER TABLE accounts DROP COLUMN owner_id`, `ALTER TABLE users DROP COLUMN idle_minutes`,
		`DROP INDEX users_oidc_sub`, `ALTER TABLE users DROP COLUMN oidc_sub`,
		`DROP TABLE rules`, `ALTER TABLE messages DROP COLUMN phish`, `ALTER TABLE messages DROP COLUMN spam`,
		`DROP INDEX messages_folder_received`, `DROP INDEX messages_folder_from`, `DROP INDEX messages_folder_to`,
		`ALTER TABLE messages DROP COLUMN received`, `ALTER TABLE messages DROP COLUMN sort_from`,
		`ALTER TABLE messages DROP COLUMN sort_to`, `ALTER TABLE folders DROP COLUMN need_received`,
		`PRAGMA user_version=6`,
	} {
		st.DB.Exec(q)
	}
}

func sortFixture(t *testing.T) (*Store, int64) {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	acc, _ := st.CreateAccount(ctx, &Account{Name: "H", IMAPHost: "x", IMAPPort: 993, IMAPSecurity: "tls", IMAPUser: "u", IMAPPass: []byte{1}, SMTPSecurity: "tls", SMTPPort: 465})
	f, _ := st.UpsertFolder(ctx, acc, "INBOX", "/", "", false)
	// Date = Absenderdatum, Received = Eingang (bei "spät" absichtlich verschieden)
	msgs := []*Message{
		{FolderID: f, UID: 1, MessageID: "a@x", FromName: "Zimmermann", FromAddr: "z@x", To: "max@hotel", Date: 100, Received: 100},
		{FolderID: f, UID: 2, MessageID: "b@x", FromName: "Ärztekammer", FromAddr: "a@x", To: "anna@hotel", Date: 200, Received: 200},
		{FolderID: f, UID: 3, MessageID: "c@x", FromName: "", FromAddr: "booking@x", To: "Lena <lena@hotel>", Date: 300, Received: 300},
		{FolderID: f, UID: 4, MessageID: "d@x", FromName: "Bauer", FromAddr: "b@x", To: "", Date: 50, Received: 400}, // Datum gefälscht/alt
		{FolderID: f, UID: 5, MessageID: "e@x", FromName: "\"Müller\"", FromAddr: "m@x", To: "berta@hotel", Date: 500, Received: 500},
	}
	if err := st.InsertMessages(ctx, msgs, make([]IndexDoc, len(msgs))); err != nil {
		t.Fatal(err)
	}
	return st, f
}

func ids(ms []*Message) string {
	var out []string
	for _, m := range ms {
		out = append(out, strings.TrimSuffix(m.MessageID, "@x"))
	}
	return strings.Join(out, "")
}

func TestSortOrders(t *testing.T) {
	st, f := sortFixture(t)
	ctx := context.Background()
	st.SetPriority(ctx, "c@x", PrioUrgent, 0)
	st.SetPriority(ctx, "a@x", PrioHigh, 0)
	st.SetPriority(ctx, "e@x", PrioLow, 0)

	cases := []struct{ key, dir, want string }{
		{"", "", "edcba"},           // Eingang, neueste zuerst (d kam als 2. neueste an)
		{"eingang", "auf", "abcde"}, // älteste zuerst
		{"prio", "", "cadbe"},       // dringend, hoch, normal (neueste zuerst), niedrig
		{"prio", "ab", "ebdac"},
		{"absender", "", "bdcea"},   // Ärztekammer, Bauer, booking, Müller, Zimmermann
		{"empfaenger", "", "becad"}, // anna, berta, lena, max, ohne Empfänger zuletzt
		{"unsinn", "x", "edcba"},
	}
	for _, c := range cases {
		res, _, err := st.ListFolder(ctx, f, ParseSort(c.key, c.dir), "", 50)
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(res); got != c.want {
			t.Errorf("%s/%s: %s, erwartet %s", c.key, c.dir, got, c.want)
		}
	}
}

// Blättern mit Cursor ergibt dieselbe Reihenfolge wie alles auf einmal.
func TestSortPaging(t *testing.T) {
	st, f := sortFixture(t)
	ctx := context.Background()
	st.SetPriority(ctx, "b@x", PrioHigh, 0)
	for _, key := range []string{"eingang", "prio", "absender", "empfaenger"} {
		for _, dir := range []string{"auf", "ab"} {
			so := ParseSort(key, dir)
			all, _, _ := st.ListFolder(ctx, f, so, "", 50)
			var paged []*Message
			cur := ""
			for i := 0; i < 10; i++ {
				page, next, err := st.ListFolder(ctx, f, so, cur, 2)
				if err != nil {
					t.Fatal(err)
				}
				paged = append(paged, page...)
				if next == "" {
					break
				}
				cur = next
			}
			if ids(all) != ids(paged) {
				t.Errorf("%s/%s: seitenweise %s, am Stück %s", key, dir, ids(paged), ids(all))
			}
			// Suche nutzt dieselbe Sortierung
			res, _, _ := st.Search(ctx, Query{FolderID: f, After: 1}, so, "", 50)
			if ids(res) != ids(all) {
				t.Errorf("Suche %s/%s: %s, erwartet %s", key, dir, ids(res), ids(all))
			}
		}
	}
	// manipulierter Cursor: einfach von vorn, kein Fehler
	for _, bad := range []string{"xx", "W10", "WyJhIl0", "WzEsMiwzLDRd", strings.Repeat("A", 5000)} {
		if res, _, err := st.ListFolder(ctx, f, Sort{}, bad, 50); err != nil || len(res) != 5 {
			t.Errorf("Cursor %q: %v %d", bad, err, len(res))
		}
	}
}

func TestSortKey(t *testing.T) {
	for in, want := range map[string]string{
		"Ärztekammer": "arztekammer", `"Müller, Hans"`: "muller, hans", "  Straße": "strasse", "": "~", "Élodie": "elodie",
	} {
		if got := SortKey(in); got != want {
			t.Errorf("SortKey(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

// Bestehende Datenbanken: Migration 7 füllt Eingang und Sortierschlüssel nach.
func TestSortMigrationBackfill(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	acc, _ := st.CreateAccount(ctx, &Account{Name: "H", IMAPHost: "x", IMAPPort: 993, IMAPSecurity: "tls", IMAPUser: "u", IMAPPass: []byte{1}, SMTPSecurity: "tls", SMTPPort: 465})
	f, _ := st.UpsertFolder(ctx, acc, "INBOX", "/", "", false)
	empty, _ := st.UpsertFolder(ctx, acc, "Leer", "/", "", false)
	rewind7(st)
	st.DB.Exec(`INSERT INTO messages(folder_id,uid,message_id,from_name,from_addr,to_list,date) VALUES(?,1,'m@x','Özdemir','o@x','Anna <a@x>',777)`, f)
	st.Close()
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var rec int64
	var sf, stt string
	st.DB.QueryRow(`SELECT received, sort_from, sort_to FROM messages`).Scan(&rec, &sf, &stt)
	if rec != 777 || sf != "ozdemir" || stt != "anna <a@x>" {
		t.Fatalf("nachberechnet: %d %q %q", rec, sf, stt)
	}
	if !st.NeedsReceived(ctx, f) || st.NeedsReceived(ctx, empty) {
		t.Fatal("need_received falsch gesetzt")
	}
	if err := st.SetReceived(ctx, f, map[uint32]int64{1: 900}); err != nil {
		t.Fatal(err)
	}
	st.DB.QueryRow(`SELECT received FROM messages`).Scan(&rec)
	if rec != 900 || st.NeedsReceived(ctx, f) {
		t.Fatalf("Eingang vom Server: %d", rec)
	}
}
