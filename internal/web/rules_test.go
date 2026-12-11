package web

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"hotelmail/internal/risk"
	"hotelmail/internal/store"
)

func TestRiskInMessage(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.loginAs("anna")
	id := firstMessageID(t, c)
	var res struct {
		Message store.Message
		Risk    risk.Result
	}
	c.json("GET", "/api/messages/"+id, "", &res)
	if res.Risk.Phish < 30 || !strings.Contains(strings.Join(res.Risk.Reasons, " "), "Webseite") {
		t.Fatalf("HTML-Anhang nicht erkannt: %+v", res.Risk)
	}
	if res.Message.Phish != res.Risk.Phish {
		t.Fatalf("Einschätzung nicht übernommen: %d vs %d", res.Message.Phish, res.Risk.Phish)
	}
}

func TestRulesAPI(t *testing.T) {
	e := newEnv(t)
	e.addUser(t, "max", "Max", "user")
	c := e.client(t)
	c.loginAs("max") // auch Mitarbeiter dürfen Regeln pflegen
	ctx := context.Background()
	archiv, _ := e.st.FolderByName(ctx, e.accID, "Archiv")
	inbox, _ := e.st.FolderByName(ctx, e.accID, "INBOX")

	for _, bad := range []string{
		fmt.Sprintf(`{"accountId":%d,"folderId":%d,"conds":[{"field":"from","value":"  "}]}`, e.accID, archiv.ID),
		fmt.Sprintf(`{"accountId":%d,"folderId":%d,"conds":[{"field":"body","value":"x"}]}`, e.accID, archiv.ID),
		fmt.Sprintf(`{"accountId":%d,"folderId":99999,"conds":[{"field":"from","value":"x"}]}`, e.accID),
		fmt.Sprintf(`{"accountId":99999,"folderId":%d,"conds":[{"field":"from","value":"x"}]}`, archiv.ID),
	} {
		if code := c.json("POST", "/api/rules", bad, nil); code != 400 {
			t.Fatalf("ungültige Regel angenommen (%d): %s", code, bad)
		}
	}
	var saved struct {
		ID    int64
		Moved int
	}
	body := fmt.Sprintf(`{"accountId":%d,"name":"Angreifer weg","enabled":true,"markRead":true,"folderId":%d,
		"conds":[{"field":"from","value":"EVIL@example.com"}],"applyNow":true}`, e.accID, archiv.ID)
	if code := c.json("POST", "/api/rules", body, &saved); code != 200 || saved.Moved != 1 {
		t.Fatalf("Regel anlegen + anwenden: %d %+v", code, saved)
	}
	if n, _ := e.st.CountFolder(ctx, inbox.ID); n != 0 {
		t.Fatalf("Posteingang noch %d", n)
	}
	var list struct{ Rules []store.Rule }
	c.json("GET", fmt.Sprintf("/api/rules?account=%d", e.accID), "", &list)
	if len(list.Rules) != 1 || list.Rules[0].Hits != 1 || list.Rules[0].CreatedBy != "Max" {
		t.Fatalf("Regeln: %+v", list.Rules)
	}
	// zweite Regel, Reihenfolge tauschen
	c.json("POST", "/api/rules", fmt.Sprintf(`{"accountId":%d,"name":"B","enabled":true,"folderId":%d,"conds":[{"field":"subject","value":"x"}]}`, e.accID, archiv.ID), nil)
	c.json("GET", fmt.Sprintf("/api/rules?account=%d", e.accID), "", &list)
	second := list.Rules[1].ID
	if code := c.json("POST", fmt.Sprintf("/api/rules/%d/move", second), `{"dir":-1}`, nil); code != 200 {
		t.Fatal(code)
	}
	c.json("GET", fmt.Sprintf("/api/rules?account=%d", e.accID), "", &list)
	if list.Rules[0].ID != second {
		t.Fatal("Reihenfolge nicht geändert")
	}
	if code := c.json("DELETE", fmt.Sprintf("/api/rules/%d", second), "", nil); code != 200 {
		t.Fatal(code)
	}
	if code := c.json("DELETE", "/api/rules/424242", "", nil); code != 404 {
		t.Fatalf("unbekannte Regel: %d", code)
	}
	var n int
	e.st.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action LIKE 'rule.%'`).Scan(&n)
	if n < 3 {
		t.Fatalf("Protokoll: %d Einträge", n)
	}
}

func TestRulePreview(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.loginAs("anna")
	var p struct {
		Count    int
		Examples []string
	}
	body := fmt.Sprintf(`{"id":0,"accountId":%d,"name":"x","folderId":0,"enabled":true,"applyNow":true,"conds":[{"field":"from","value":"evil@"}]}`, e.accID)
	if code := c.json("POST", "/api/rules/preview", body, &p); code != 200 || p.Count != 1 || p.Examples[0] != "Ihre Buchung" {
		t.Fatalf("Vorschau: %d %+v", code, p)
	}
}
