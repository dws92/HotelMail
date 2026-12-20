package web

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"hotelmail/internal/auth"
	"hotelmail/internal/store"
)

func (e *testEnv) addUser(t *testing.T, name, display, role string) int64 {
	hash, _ := auth.HashPassword("richtig-langes-passwort")
	id, err := e.st.CreateUser(context.Background(), name, display, hash, role)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.GrantAllAccounts(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (c *client) loginAs(user string) {
	res, _ := c.do("POST", "/api/login", `{"username":"`+user+`","password":"richtig-langes-passwort"}`, true)
	if res.StatusCode != 200 {
		c.t.Fatalf("Login %s: %d", user, res.StatusCode)
	}
}

func (c *client) json(method, path, body string, out any) int {
	c.t.Helper()
	res, b := c.do(method, path, body, method != "GET")
	if out != nil {
		json.Unmarshal([]byte(b), out)
	}
	return res.StatusCode
}

func firstMessageID(t *testing.T, c *client) string {
	var sr struct {
		Messages []store.Message `json:"messages"`
	}
	c.json("GET", "/api/search?q=buchung", "", &sr)
	if len(sr.Messages) == 0 {
		t.Fatal("keine Mail gefunden")
	}
	return strconv.FormatInt(sr.Messages[0].ID, 10)
}

type teamResp struct {
	Comments   []store.Comment   `json:"comments"`
	Assignment *store.Assignment `json:"assignment"`
	Replying   []string          `json:"replying"`
}

func TestTeamCommunication(t *testing.T) {
	e := newEnv(t)
	maxID := e.addUser(t, "max", "Max Bankett", "user")
	anna := e.client(t)
	anna.loginAs("anna")
	max := e.client(t)
	max.loginAs("max")
	id := firstMessageID(t, anna)

	// Anna schreibt mit @max – Max bekommt einen Hinweis
	var tr teamResp
	if code := anna.json("POST", "/api/messages/"+id+"/comments", `{"body":"@max bitte übernehmen <script>x</script>"}`, &tr); code != 200 || len(tr.Comments) != 1 {
		t.Fatalf("Kommentar: %d %+v", code, tr)
	}
	var counts struct{ Unread, Open int }
	max.json("GET", "/api/counts", "", &counts)
	if counts.Unread != 1 {
		t.Fatalf("Max sollte 1 Hinweis haben: %+v", counts)
	}
	var fm struct {
		Messages []store.Message `json:"messages"`
	}
	max.json("GET", "/api/forme", "", &fm)
	if len(fm.Messages) != 1 || fm.Messages[0].Comments != 1 {
		t.Fatalf("Für mich: %+v", fm.Messages)
	}
	// Öffnen markiert als gelesen
	max.json("GET", "/api/messages/"+id+"/team", "", &tr)
	max.json("GET", "/api/counts", "", &counts)
	if counts.Unread != 0 {
		t.Errorf("Hinweis nicht als gelesen markiert: %+v", counts)
	}
	// Zuweisen an Max -> offene Aufgabe + Hinweis
	anna.json("POST", "/api/messages/"+id+"/assign", `{"userId":`+strconv.FormatInt(maxID, 10)+`,"status":"offen"}`, &tr)
	if tr.Assignment == nil || tr.Assignment.Name != "Max Bankett" {
		t.Fatalf("Zuweisung: %+v", tr.Assignment)
	}
	max.json("GET", "/api/counts", "", &counts)
	if counts.Open != 1 || counts.Unread != 1 {
		t.Errorf("Zähler nach Zuweisung: %+v", counts)
	}
	// In der Ordnerliste sichtbar
	var list struct {
		Messages []store.Message `json:"messages"`
	}
	anna.json("GET", "/api/search?q=buchung", "", &list)
	if list.Messages[0].Assignee != "Max Bankett" || list.Messages[0].Comments != 1 {
		t.Errorf("Liste ohne Team-Infos: %+v", list.Messages[0])
	}
	// Kollisionswarnung
	max.json("POST", "/api/messages/"+id+"/presence", `{"replying":true}`, nil)
	anna.json("GET", "/api/messages/"+id+"/team", "", &tr)
	if len(tr.Replying) != 1 || tr.Replying[0] != "Max Bankett" {
		t.Errorf("Kollisionswarnung fehlt: %+v", tr.Replying)
	}
	// Erledigt
	max.json("POST", "/api/messages/"+id+"/assign", `{"userId":`+strconv.FormatInt(maxID, 10)+`,"status":"erledigt"}`, &tr)
	max.json("GET", "/api/counts", "", &counts)
	if counts.Open != 0 {
		t.Errorf("erledigt zählt noch als offen: %+v", counts)
	}
	// Fremden Kommentar darf Max nicht löschen
	cid := strconv.FormatInt(tr.Comments[0].ID, 10)
	if code := max.json("DELETE", "/api/comments/"+cid, "", nil); code != 403 {
		t.Errorf("fremden Kommentar gelöscht: %d", code)
	}
	if code := anna.json("DELETE", "/api/comments/"+cid, "", nil); code != 200 {
		t.Errorf("eigenen Kommentar löschen: %d", code)
	}
	// Kommentare bleiben beim Verschieben erhalten (Schlüssel = Message-ID)
	anna.json("POST", "/api/messages/"+id+"/comments", `{"body":"bleibt erhalten"}`, nil)
	f, _ := e.st.FolderByName(context.Background(), e.accID, "Archiv")
	var gen0, gen1 struct{ Gen string }
	anna.json("GET", "/api/accounts/"+strconv.FormatInt(e.accID, 10)+"/changes", "", &gen0)
	anna.json("POST", "/api/messages/"+id+"/move", `{"folderId":`+strconv.FormatInt(f.ID, 10)+`}`, nil)
	anna.json("GET", "/api/accounts/"+strconv.FormatInt(e.accID, 10)+"/changes", "", &gen1)
	if gen1.Gen == gen0.Gen { // die Listen der Kollegen sollen sofort nachziehen
		t.Fatalf("Änderungszähler nach Verschieben unverändert: %q", gen1.Gen)
	}
	m, _ := e.st.Message(context.Background(), mustInt(id))
	if m != nil {
		t.Fatal("Mail sollte aus dem Index verschoben sein")
	}
	cs, _ := e.st.Comments(context.Background(), "evil1@example.com")
	if len(cs) != 1 || cs[0].Body != "bleibt erhalten" {
		t.Errorf("Kommentare nach Verschieben: %+v", cs)
	}
}

func mustInt(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }

func TestTemplatesPermissions(t *testing.T) {
	e := newEnv(t)
	e.addUser(t, "max", "Max", "user")
	e.addUser(t, "lena", "Lena", "user")
	max := e.client(t)
	max.loginAs("max")
	lena := e.client(t)
	lena.loginAs("lena")
	var tpl store.Template
	if code := max.json("POST", "/api/templates", `{"name":"Angebot","category":"Reservierung","body":"Hallo {{gast}}, Anreise {{anreise}}"}`, &tpl); code != 200 || tpl.ID == 0 {
		t.Fatalf("Vorlage anlegen: %d", code)
	}
	var all []store.Template
	lena.json("GET", "/api/templates", "", &all)
	if len(all) != 1 || all[0].Author != "Max" {
		t.Fatalf("Vorlagen für alle sichtbar: %+v", all)
	}
	id := strconv.FormatInt(tpl.ID, 10)
	if code := lena.json("POST", "/api/templates", `{"id":`+id+`,"name":"x","body":"y"}`, nil); code != 403 {
		t.Errorf("fremde Vorlage geändert: %d", code)
	}
	if code := lena.json("DELETE", "/api/templates/"+id, "", nil); code != 403 {
		t.Errorf("fremde Vorlage gelöscht: %d", code)
	}
	admin := e.client(t)
	admin.loginAs("anna")
	if code := admin.json("DELETE", "/api/templates/"+id, "", nil); code != 200 {
		t.Errorf("Admin darf löschen: %d", code)
	}
	// Formatierte Vorlage: HTML wird bereinigt, Textfassung kommt vom Server
	var ft store.Template
	if code := max.json("POST", "/api/templates", `{"name":"Formatiert","body":"",`+
		`"bodyHtml":"<div>Hallo <b>{{gast}}</b><script>alert(1)</script><img src=x onerror=alert(2)></div><ul><li>Seeblick</li></ul>"}`, &ft); code != 200 {
		t.Fatalf("formatierte Vorlage: %d", code)
	}
	if !strings.Contains(ft.BodyHTML, "<b>{{gast}}</b>") || strings.Contains(ft.BodyHTML, "script") || strings.Contains(ft.BodyHTML, "onerror") {
		t.Errorf("Vorlagen-HTML nicht richtig bereinigt: %s", ft.BodyHTML)
	}
	if ft.Body != "Hallo {{gast}}\n- Seeblick" {
		t.Errorf("Textfassung der Vorlage: %q", ft.Body)
	}
	if code := max.json("POST", "/api/templates", `{"name":"","body":""}`, nil); code != 400 {
		t.Errorf("leere Vorlage angenommen: %d", code)
	}

	// Persönliche Vorlage: nur der Ersteller sieht und verwendet sie – auch kein Admin
	var own store.Template
	if code := max.json("POST", "/api/templates", `{"name":"Meine","body":"privat","shared":false}`, &own); code != 200 || own.Shared {
		t.Fatalf("persönliche Vorlage: %d %+v", code, own)
	}
	oid := strconv.FormatInt(own.ID, 10)
	for _, c := range []*client{lena, admin} {
		var l []store.Template
		c.json("GET", "/api/templates", "", &l)
		for _, x := range l {
			if x.ID == own.ID {
				t.Errorf("persönliche Vorlage für andere sichtbar")
			}
		}
		if code := c.json("DELETE", "/api/templates/"+oid, "", nil); code != 404 {
			t.Errorf("fremde persönliche Vorlage löschbar: %d", code)
		}
		if code := c.json("POST", "/api/templates", `{"id":`+oid+`,"name":"x","body":"y"}`, nil); code != 404 {
			t.Errorf("fremde persönliche Vorlage änderbar: %d", code)
		}
	}
	var mine []store.Template
	max.json("GET", "/api/templates", "", &mine)
	found := false
	for _, x := range mine {
		found = found || x.ID == own.ID
	}
	if !found {
		t.Errorf("eigene persönliche Vorlage fehlt")
	}
	// Ersteller macht sie zur globalen Vorlage
	if code := max.json("POST", "/api/templates", `{"id":`+oid+`,"name":"Meine","body":"privat","shared":true}`, nil); code != 200 {
		t.Fatalf("freigeben: %d", code)
	}
	var l2 []store.Template
	lena.json("GET", "/api/templates", "", &l2)
	found = false
	for _, x := range l2 {
		found = found || (x.ID == own.ID && x.Shared)
	}
	if !found {
		t.Errorf("globale Vorlage nicht für alle sichtbar")
	}
}

func TestSafeSendersAndTextMode(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.loginAs("anna")
	id := firstMessageID(t, c)
	res, _ := c.do("GET", "/api/messages/"+id+"/body", "", false)
	if strings.Contains(res.Header.Get("Content-Security-Policy"), "https:") {
		t.Fatal("Bilder ohne Freigabe erlaubt")
	}
	for _, bad := range []string{"", "kein-at", "@x", "a@b.de, c@d.de", "@evil.de <script>"} {
		if code := c.json("POST", "/api/safesenders", `{"pattern":"`+bad+`"}`, nil); code != 400 {
			t.Errorf("ungültiges Muster %q angenommen: %d", bad, code)
		}
	}
	if code := c.json("POST", "/api/safesenders", `{"pattern":"@Example.com"}`, nil); code != 200 {
		t.Fatalf("Domain hinzufügen: %d", code)
	}
	res, _ = c.do("GET", "/api/messages/"+id+"/body", "", false)
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "img-src data: https:") {
		t.Errorf("sicherer Absender: Bilder nicht freigegeben: %s", res.Header.Get("Content-Security-Policy"))
	}
	var msg struct{ Trusted bool }
	c.json("GET", "/api/messages/"+id, "", &msg)
	if !msg.Trusted {
		t.Error("trusted-Flag fehlt")
	}
	_, body := c.do("GET", "/api/messages/"+id+"/body?mode=text", "", false)
	if !strings.Contains(body, "hm-plain") || strings.Contains(body, "<p ") || strings.Contains(body, "<p>") {
		t.Errorf("Textmodus liefert HTML: %s", body)
	}
}

func TestSignaturePlaceholdersAndProfile(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.loginAs("anna")
	if code := c.json("POST", "/api/profile", `{"displayName":"Anna Muster","position":"Empfangsleitung","phone":"0123-45","email":""}`, nil); code != 200 {
		t.Fatalf("Profil: %d", code)
	}
	sig := `<table><tr><td><img src="data:image/png;base64,iVBORw0KGgo="></td><td><b>{{name}}</b><br>{{position}}<br><font color="#1f6f6b">Tel. {{telefon}}</font><br><a href="javascript:alert(1)">x</a></td></tr></table>`
	sj, _ := json.Marshal(sig)
	var ident store.Identity
	c.json("POST", "/api/identities", `{"accountId":`+strconv.FormatInt(e.accID, 10)+`,"name":"Hotel","email":"info@hotel.de","signatureHtml":`+string(sj)+`}`, &ident)
	if strings.Contains(ident.SignatureHTML, "javascript") || !strings.Contains(ident.SignatureHTML, "<table>") || !strings.Contains(ident.SignatureHTML, "data:image/png") {
		t.Fatalf("Signatur falsch bereinigt: %s", ident.SignatureHTML)
	}
	_, prev := c.do("GET", "/api/identities/"+strconv.FormatInt(ident.ID, 10)+"/preview", "", false)
	for _, want := range []string{"Anna Muster", "Empfangsleitung", "Tel. 0123-45"} {
		if !strings.Contains(prev, want) {
			t.Errorf("Vorschau ohne %q: %s", want, prev)
		}
	}
	rb, _ := json.Marshal(map[string]any{"identityId": ident.ID, "to": "gast@example.org", "subject": "Test", "body": "Hallo"})
	if res, b := c.do("POST", "/api/send", string(rb), true); res.StatusCode != 200 {
		t.Fatalf("Senden: %s", b)
	}
	data := string(e.sink.Last().Data)
	if !strings.Contains(data, "multipart/related") || !strings.Contains(data, "Empfangsleitung") {
		t.Errorf("gesendete Mail ohne Inline-Bild/Profil:\n%s", data)
	}
}
