package web

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"hotelmail/internal/auth"
	"hotelmail/internal/store"
)

type archiveList struct {
	Entries []store.ArchiveEntry `json:"entries"`
	Done    int64                `json:"done"`
	Total   int64                `json:"total"`
}

func (e *testEnv) resync(t *testing.T) {
	t.Helper()
	acc, _ := e.st.Account(context.Background(), e.accID)
	if err := e.srv.syncer.SyncAccount(context.Background(), acc); err != nil {
		t.Fatal(err)
	}
}

func messagesIn(t *testing.T, e *testEnv, folder string) []*store.Message {
	t.Helper()
	f, err := e.st.FolderByName(context.Background(), e.accID, folder)
	if err != nil {
		t.Fatal(err)
	}
	list, _, _ := e.st.ListFolder(context.Background(), f.ID, store.Sort{}, "", 100)
	return list
}

// Löschen im Papierkorb entfernt die Mail aus dem Postfach – im Archiv bleibt sie vollständig erhalten.
func TestTrashKeepsArchive(t *testing.T) {
	e := newEnv(t)
	anna := e.client(t)
	anna.loginAs("anna")
	acc := strconv.FormatInt(e.accID, 10)

	var al archiveList
	anna.json("GET", "/api/accounts/"+acc+"/archive", "", &al)
	if len(al.Entries) != 1 || al.Done != al.Total || al.Total != 1 {
		t.Fatalf("nach dem Abgleich muss die Mail im Archiv liegen: %+v", al)
	}
	aid := strconv.FormatInt(al.Entries[0].ID, 10)
	if al.Entries[0].MessageRef == 0 || al.Entries[0].InFolder != "INBOX" {
		t.Fatalf("Mail liegt noch im Posteingang: %+v", al.Entries[0])
	}

	// 1. Löschen: in den Papierkorb
	id := firstMessageID(t, anna)
	if code := anna.json("POST", "/api/messages/"+id+"/delete", "", nil); code != 200 {
		t.Fatalf("in den Papierkorb: %d", code)
	}
	e.resync(t)
	trash := messagesIn(t, e, "Papierkorb")
	if len(trash) != 1 || trash[0].ArchiveID != al.Entries[0].ID {
		t.Fatalf("im Papierkorb mit gleicher Archivkopie erwartet: %+v", trash)
	}

	// Ohne Archiv wird nichts endgültig gelöscht
	arc := e.srv.syncer.Archive
	e.srv.syncer.Archive = nil
	tid := strconv.FormatInt(trash[0].ID, 10)
	if code := anna.json("POST", "/api/messages/"+tid+"/delete", "", nil); code != 409 {
		t.Fatalf("Löschen ohne Archiv: %d", code)
	}
	e.srv.syncer.Archive = arc
	if len(messagesIn(t, e, "Papierkorb")) != 1 {
		t.Fatal("Mail ohne Archiv gelöscht")
	}

	// 2. Löschen im Papierkorb: weg vom Mailserver …
	var dr struct{ Archived bool }
	if code := anna.json("POST", "/api/messages/"+tid+"/delete", "", &dr); code != 200 || !dr.Archived {
		t.Fatalf("endgültig löschen: %d %+v", code, dr)
	}
	e.resync(t)
	if n := len(messagesIn(t, e, "Papierkorb")) + len(messagesIn(t, e, "INBOX")); n != 0 {
		t.Fatalf("Mail noch auf dem Server: %d", n)
	}
	// … aber im Archiv vollständig vorhanden
	anna.json("GET", "/api/accounts/"+acc+"/archive?q=buchung", "", &al)
	if len(al.Entries) != 1 || al.Entries[0].MessageRef != 0 {
		t.Fatalf("Archiv nach endgültigem Löschen: %+v", al)
	}
	res, raw := anna.do("GET", "/api/archive/"+aid+"/eml", "", false)
	if res.StatusCode != 200 || raw != evilMail || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf(".eml: %d %q", res.StatusCode, res.Header.Get("Content-Disposition"))
	}
	res, html := anna.do("GET", "/api/archive/"+aid+"/body", "", false)
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") || strings.Contains(html, "<script") || !strings.Contains(html, "Hallo") {
		t.Fatalf("Anzeige aus dem Archiv: %s", html)
	}
	var ent struct {
		Entry       store.ArchiveEntry
		Attachments []map[string]any
	}
	if code := anna.json("GET", "/api/archive/"+aid, "", &ent); code != 200 || len(ent.Attachments) != 1 {
		t.Fatalf("Archiveintrag: %d %+v", code, ent)
	}
	if res, _ := anna.do("GET", "/api/archive/"+aid+"/attachments/0", "", false); res.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatal("Anhang aus dem Archiv")
	}

	// Ein Kollege ohne Zugriff sieht nichts
	hash, _ := auth.HashPassword("richtig-langes-passwort")
	e.st.CreateUser(context.Background(), "neu", "Neu", hash, "user")
	neu := e.client(t)
	neu.loginAs("neu")
	for _, p := range []string{"/api/archive/" + aid, "/api/archive/" + aid + "/eml", "/api/archive/" + aid + "/body",
		"/api/archive/" + aid + "/attachments/0", "/api/accounts/" + acc + "/archive"} {
		if code := neu.json("GET", p, "", nil); code != 404 {
			t.Errorf("GET %s ohne Zugriff: %d", p, code)
		}
	}
	if code := neu.json("POST", "/api/archive/"+aid+"/restore", "", nil); code != 404 {
		t.Errorf("Wiederherstellen ohne Zugriff: %d", code)
	}
	for _, p := range []string{"/api/admin/archive", "/api/admin/archive/export?account=" + acc} {
		if code := neu.json("GET", p, "", nil); code != 403 {
			t.Errorf("GET %s als Mitarbeiter: %d", p, code)
		}
	}

	// Wiederherstellen legt die Originalmail wieder in den Posteingang
	if code := anna.json("POST", "/api/archive/"+aid+"/restore", "", nil); code != 200 {
		t.Fatalf("wiederherstellen: %d", code)
	}
	e.resync(t)
	back := messagesIn(t, e, "INBOX")
	if len(back) != 1 || back[0].ArchiveID != al.Entries[0].ID {
		t.Fatalf("nach dem Wiederherstellen: %+v", back)
	}
	var n int
	e.st.DB.QueryRow(`SELECT count(*) FROM archive`).Scan(&n)
	if n != 1 {
		t.Fatalf("Wiederherstellen darf keinen zweiten Eintrag anlegen: %d", n)
	}
}

func TestArchiveAdminVerifyExportAndSend(t *testing.T) {
	e := newEnv(t)
	anna := e.client(t)
	anna.loginAs("anna")
	acc := strconv.FormatInt(e.accID, 10)

	// Gesendete Mails landen sofort im Archiv
	var ident store.Identity
	anna.json("POST", "/api/identities", `{"accountId":`+acc+`,"name":"Hotel","email":"info@hotel.de","isDefault":true}`, &ident)
	send := fmt.Sprintf(`{"identityId":%d,"to":"gast@example.org","subject":"Ihre Rechnung 2025","body":"Anbei die Rechnung."}`, ident.ID)
	if code := anna.json("POST", "/api/send", send, nil); code != 200 {
		t.Fatalf("senden: %d", code)
	}
	var al archiveList
	anna.json("GET", "/api/accounts/"+acc+"/archive?q=betreff:rechnung", "", &al)
	if len(al.Entries) != 1 || al.Entries[0].Source != "versand" || al.Entries[0].FromAddr != "info@hotel.de" {
		t.Fatalf("gesendete Mail im Archiv: %+v", al)
	}

	// Prüfung
	if code := anna.json("POST", "/api/admin/archive/verify", "", nil); code != 200 {
		t.Fatalf("Prüfung starten: %d", code)
	}
	var st struct {
		Accounts []store.ArchiveAccount
		Verify   struct {
			Running bool
			Report  *struct {
				Entries  int64
				Problems []string
			}
		}
	}
	for i := 0; i < 100; i++ {
		anna.json("GET", "/api/admin/archive", "", &st)
		if !st.Verify.Running && st.Verify.Report != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st.Verify.Report == nil || st.Verify.Report.Entries != 2 || len(st.Verify.Report.Problems) != 0 {
		t.Fatalf("Prüfung: %+v", st.Verify)
	}
	if len(st.Accounts) != 1 || st.Accounts[0].Count != 2 || !st.Accounts[0].Exists {
		t.Fatalf("Archiv-Übersicht: %+v", st.Accounts)
	}

	// Export als ZIP
	res, body := anna.do("GET", "/api/admin/archive/export?account="+acc, "", false)
	if res.StatusCode != 200 {
		t.Fatalf("Export: %d %s", res.StatusCode, body)
	}
	zr, err := zip.NewReader(bytes.NewReader([]byte(body)), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = string(b)
	}
	emls := 0
	for name, data := range files {
		if strings.HasSuffix(name, ".eml") {
			emls++
			if strings.Contains(name, "Ihre Buchung") && data != evilMail {
				t.Error("exportierte Mail ist nicht das Original")
			}
		}
	}
	if emls != 2 || !strings.Contains(files["verzeichnis.csv"], "Ihre Rechnung 2025") || strings.Count(files["pruefsummen.sha256"], "\n") != 2 {
		t.Fatalf("Export unvollständig: %d Mails, Dateien %v", emls, keys(files))
	}

	// Postfach in HotelMail löschen: das Archiv bleibt (für die Verwaltung)
	if code := anna.json("DELETE", "/api/admin/accounts/"+acc, "", nil); code != 200 {
		t.Fatalf("Postfach löschen: %d", code)
	}
	anna.json("GET", "/api/admin/archive", "", &st)
	if len(st.Accounts) != 1 || st.Accounts[0].Exists || st.Accounts[0].Count != 2 {
		t.Fatalf("Archiv nach Löschen des Postfachs: %+v", st.Accounts)
	}
	aid := strconv.FormatInt(al.Entries[0].ID, 10)
	if code := anna.json("GET", "/api/archive/"+aid, "", nil); code != 200 {
		t.Fatalf("Verwaltung sieht Archiv gelöschter Postfächer: %d", code)
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
