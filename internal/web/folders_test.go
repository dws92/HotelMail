package web

import (
	"context"
	"strconv"
	"testing"

	"hotelmail/internal/store"
)

func TestFolderManagement(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	anna := e.client(t)
	anna.loginAs("anna")
	e.addUser(t, "max", "Max", "user")
	max := e.client(t)
	max.loginAs("max")
	acc := strconv.FormatInt(e.accID, 10)

	folders := func() map[string]*store.Folder {
		fs, _ := e.st.Folders(ctx, e.accID)
		m := map[string]*store.Folder{}
		for _, f := range fs {
			m[f.Name] = f
		}
		return m
	}
	inbox := folders()["INBOX"]
	if inbox == nil || inbox.Unread == 0 {
		t.Fatalf("Posteingang ohne ungelesene Mails: %+v", inbox)
	}
	iid := strconv.FormatInt(inbox.ID, 10)

	// Alles gelesen – auch für Mitarbeiter erlaubt
	if code := max.json("POST", "/api/folders/"+iid+"/read-all", `{}`, nil); code != 200 {
		t.Fatalf("alles gelesen: %d", code)
	}
	if f := folders()["INBOX"]; f.Unread != 0 {
		t.Errorf("noch ungelesen: %d", f.Unread)
	}
	// Auch auf dem Server: nach neuem Abgleich bleibt es gelesen
	a, _ := e.st.Account(ctx, e.accID)
	if err := e.srv.syncer.SyncAccount(ctx, a); err != nil {
		t.Fatal(err)
	}
	if f := folders()["INBOX"]; f.Unread != 0 {
		t.Errorf("Server nicht aktualisiert: %d ungelesen", f.Unread)
	}

	// Mitarbeiter dürfen in Firmenpostfächern keine Ordner anlegen
	if code := max.json("POST", "/api/accounts/"+acc+"/folders", `{"name":"Gruppen"}`, nil); code != 403 {
		t.Errorf("Mitarbeiter legt Ordner an: %d", code)
	}
	for _, bad := range []string{`{"name":""}`, `{"name":"a/b"}`, `{"name":"INBOX"}`, `{"name":"x*"}`} {
		if code := anna.json("POST", "/api/accounts/"+acc+"/folders", bad, nil); code != 400 {
			t.Errorf("%s angenommen: %d", bad, code)
		}
	}
	var made struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if code := anna.json("POST", "/api/accounts/"+acc+"/folders", `{"name":"Gruppen"}`, &made); code != 200 || made.Name != "Gruppen" {
		t.Fatalf("anlegen: %d %+v", code, made)
	}
	if code := anna.json("POST", "/api/accounts/"+acc+"/folders", `{"name":"gruppen"}`, nil); code != 409 {
		t.Errorf("doppelt angelegt: %d", code)
	}
	var sub struct {
		Name string `json:"name"`
	}
	if code := anna.json("POST", "/api/accounts/"+acc+"/folders", `{"name":"Hochzeiten 2025","parentId":`+strconv.FormatInt(made.ID, 10)+`}`, &sub); code != 200 || sub.Name != "Gruppen/Hochzeiten 2025" {
		t.Fatalf("Unterordner: %d %+v", code, sub)
	}
	gid := strconv.FormatInt(made.ID, 10)
	// Löschen mit Unterordner verweigert
	if code := anna.json("POST", "/api/folders/"+gid+"/delete", `{}`, nil); code != 400 {
		t.Errorf("Ordner mit Unterordner gelöscht: %d", code)
	}
	// Umbenennen (der Test-Server benennt Unterordner nicht mit um, daher ein Ordner ohne Kinder)
	subID := strconv.FormatInt(folders()["Gruppen/Hochzeiten 2025"].ID, 10)
	if code := anna.json("POST", "/api/folders/"+subID+"/rename", `{"name":"Hochzeiten"}`, nil); code != 200 {
		t.Fatalf("umbenennen: %d", code)
	}
	if fs := folders(); fs["Gruppen/Hochzeiten"] == nil || fs["Gruppen/Hochzeiten 2025"] != nil {
		t.Fatalf("nach Umbenennen: %v", folderNames(fs))
	}
	if err := e.srv.syncer.SyncAccount(ctx, a); err != nil {
		t.Fatal(err)
	}
	fs2 := folders()
	if fs2["Gruppen/Hochzeiten"] == nil || fs2["Gruppen/Hochzeiten"].ID != mustAtoi(subID) || fs2["Gruppen/Hochzeiten 2025"] != nil {
		t.Fatalf("Server-Stand: %v", folderNames(fs2))
	}
	// Index: Unterordner werden beim Umbenennen des Elternordners mit umbenannt
	if err := e.st.RenameFolderTree(ctx, e.accID, "Gruppen", "Gruppenreisen", "/"); err != nil {
		t.Fatal(err)
	}
	if fs := folders(); fs["Gruppenreisen/Hochzeiten"] == nil || fs["Gruppenreisen"] == nil {
		t.Fatalf("Index-Umbenennung: %v", folderNames(fs))
	}
	if err := e.st.RenameFolderTree(ctx, e.accID, "Gruppenreisen", "Gruppen", "/"); err != nil {
		t.Fatal(err)
	}
	// Posteingang ist geschützt
	if code := anna.json("POST", "/api/folders/"+iid+"/rename", `{"name":"Eingang"}`, nil); code != 400 {
		t.Errorf("Posteingang umbenannt: %d", code)
	}
	if code := anna.json("POST", "/api/folders/"+iid+"/delete", `{}`, nil); code != 400 {
		t.Errorf("Posteingang gelöscht: %d", code)
	}
	// Leere Ordner löschen
	if code := anna.json("POST", "/api/folders/"+subID+"/delete", `{}`, nil); code != 200 {
		t.Fatalf("löschen: %d", code)
	}
	if code := anna.json("POST", "/api/folders/"+gid+"/delete", `{}`, nil); code != 200 {
		t.Fatalf("löschen: %d", code)
	}
	if err := e.srv.syncer.SyncAccount(ctx, a); err != nil {
		t.Fatal(err)
	}
	if fs := folders(); fs["Gruppen"] != nil || fs["Gruppen/Hochzeiten"] != nil {
		t.Errorf("Ordner noch da: %v", folderNames(fs))
	}
	// Ordner mit Mails wird nicht gelöscht
	if code := anna.json("POST", "/api/folders/"+strconv.FormatInt(folders()["Archiv"].ID, 10)+"/delete", `{}`, nil); code == 200 && folders()["Archiv"].Total > 0 {
		t.Errorf("Ordner mit Mails gelöscht")
	}
}

func folderNames(m map[string]*store.Folder) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	return out
}

func mustAtoi(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}
