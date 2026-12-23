package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"hotelmail/internal/auth"
	"hotelmail/internal/store"
)

type meResp struct {
	User     store.User
	Accounts []store.Account
	Idle     idleInfo
}

// Neuer Mitarbeiter (z. B. aus Authelia) sieht nichts, bis er freigeschaltet ist.
func TestMailboxAccess(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hash, _ := auth.HashPassword("richtig-langes-passwort")
	neuID, _ := e.st.CreateUser(ctx, "neu", "Neu Mitarbeiter", hash, "user")
	anna := e.client(t)
	anna.loginAs("anna")
	neu := e.client(t)
	neu.loginAs("neu")

	id := firstMessageID(t, anna)
	acc := strconv.FormatInt(e.accID, 10)
	inbox, _ := e.st.FolderByName(ctx, e.accID, "INBOX")
	archiv, _ := e.st.FolderByName(ctx, e.accID, "Archiv")
	var ident store.Identity
	anna.json("POST", "/api/identities", `{"accountId":`+acc+`,"name":"Hotel","email":"info@hotel.de"}`, &ident)

	var me meResp
	neu.json("GET", "/api/me", "", &me)
	if len(me.Accounts) != 0 {
		t.Fatalf("ohne Freischaltung Postfächer sichtbar: %+v", me.Accounts)
	}
	for _, p := range []string{"/api/messages/" + id, "/api/messages/" + id + "/body", "/api/messages/" + id + "/thread", "/api/messages/" + id + "/drucken",
		"/api/messages/" + id + "/team", "/api/messages/" + id + "/attachments/0", "/api/accounts/" + acc + "/folders",
		"/api/accounts/" + acc + "/changes",
		fmt.Sprintf("/api/folders/%d/messages", inbox.ID), "/api/rules?account=" + acc} {
		if code := neu.json("GET", p, "", nil); code != 404 {
			t.Errorf("GET %s ohne Freischaltung: %d", p, code)
		}
	}
	for p, body := range map[string]string{
		"/api/messages/" + id + "/flag":     `{"flag":"seen","value":true}`,
		"/api/messages/" + id + "/move":     fmt.Sprintf(`{"folderId":%d}`, archiv.ID),
		"/api/messages/" + id + "/delete":   ``,
		"/api/messages/" + id + "/comments": `{"body":"x"}`,
		"/api/messages/" + id + "/priority": `{"level":1}`,
		"/api/messages/" + id + "/assign":   `{"userId":0}`,
	} {
		if code := neu.json("POST", p, body, nil); code != 404 {
			t.Errorf("POST %s ohne Freischaltung: %d", p, code)
		}
	}
	var sr struct{ Messages []store.Message }
	for _, q := range []string{"/api/search?q=buchung", "/api/search?q=buchung&account=" + acc, fmt.Sprintf("/api/search?q=buchung&folder=%d", inbox.ID)} {
		neu.json("GET", q, "", &sr)
		if len(sr.Messages) != 0 {
			t.Fatalf("Suche findet fremde Mails: %s", q)
		}
	}
	var ids []store.Identity
	neu.json("GET", "/api/identities", "", &ids)
	if len(ids) != 0 {
		t.Fatalf("Absender eines gesperrten Postfachs sichtbar: %+v", ids)
	}
	send := fmt.Sprintf(`{"identityId":%d,"to":"gast@example.org","subject":"x","body":"x"}`, ident.ID)
	if code := neu.json("POST", "/api/send", send, nil); code != 400 {
		t.Fatalf("Senden über fremdes Postfach: %d", code)
	}
	var users []store.AdminUser
	anna.json("GET", "/api/admin/users", "", &users)
	for _, u := range users {
		if u.ID == neuID && u.Accounts != 0 {
			t.Fatalf("neuer Benutzer hat Zugriff: %+v", u)
		}
	}

	// Administrator schaltet frei
	if code := anna.json("POST", fmt.Sprintf("/api/admin/users/%d", neuID), `{"displayName":"Neu Mitarbeiter","role":"user","accountIds":[`+acc+`]}`, nil); code != 200 {
		t.Fatalf("freischalten: %d", code)
	}
	neu.json("GET", "/api/me", "", &me)
	if len(me.Accounts) != 1 {
		t.Fatalf("nach Freischaltung: %+v", me.Accounts)
	}
	if code := neu.json("GET", "/api/messages/"+id, "", nil); code != 200 {
		t.Fatalf("Mail nach Freischaltung: %d", code)
	}
	// und über das Postfach wieder entziehen
	var accs struct{ Accounts []accountView }
	anna.json("GET", "/api/admin/accounts", "", &accs)
	if len(accs.Accounts) != 1 || !contains(accs.Accounts[0].UserIDs, neuID) {
		t.Fatalf("Zugriffsliste: %+v", accs)
	}
	if err := e.st.SetAccountUsers(ctx, e.accID, nil); err != nil {
		t.Fatal(err)
	}
	if code := neu.json("GET", "/api/messages/"+id, "", nil); code != 404 {
		t.Fatalf("nach Entzug noch lesbar: %d", code)
	}
}

func contains(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// Eigene Postfächer: nur der Besitzer sieht sie – auch der Administrator nicht.
func TestPersonalMailbox(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	maxID := e.addUser(t, "max", "Max Bankett", "user")
	company, _ := e.st.Account(ctx, e.accID)
	own := *company
	own.ID, own.Name, own.OwnerID = 0, "Max privat", maxID
	own.ID, _ = e.st.CreateAccount(ctx, &own)
	if err := e.srv.syncer.SyncAccount(ctx, &own); err != nil {
		t.Fatal(err)
	}
	max := e.client(t)
	max.loginAs("max")
	anna := e.client(t)
	anna.loginAs("anna")

	var me meResp
	max.json("GET", "/api/me", "", &me)
	if len(me.Accounts) != 2 || !me.Accounts[0].Personal && !me.Accounts[1].Personal {
		t.Fatalf("Max sieht: %+v", me.Accounts)
	}
	anna.json("GET", "/api/me", "", &me)
	if len(me.Accounts) != 1 || me.Accounts[0].ID != e.accID {
		t.Fatalf("Admin sieht privates Postfach: %+v", me.Accounts)
	}
	var accs struct{ Accounts []accountView }
	anna.json("GET", "/api/admin/accounts", "", &accs)
	if len(accs.Accounts) != 1 {
		t.Fatalf("Verwaltung zeigt private Postfächer: %+v", accs)
	}
	ownInbox, _ := e.st.FolderByName(ctx, own.ID, "INBOX")
	var list struct{ Messages []store.Message }
	max.json("GET", fmt.Sprintf("/api/folders/%d/messages", ownInbox.ID), "", &list)
	if len(list.Messages) == 0 {
		t.Fatal("keine Mails im eigenen Postfach")
	}
	privID := strconv.FormatInt(list.Messages[0].ID, 10)
	if code := anna.json("GET", "/api/messages/"+privID, "", nil); code != 404 {
		t.Fatalf("Admin liest private Mail: %d", code)
	}
	var sr struct{ Messages []store.Message }
	anna.json("GET", "/api/search?q=buchung", "", &sr)
	for _, m := range sr.Messages {
		if m.FolderID == ownInbox.ID {
			t.Fatal("Admin findet private Mail über die Suche")
		}
	}
	if code := anna.json("POST", "/api/admin/accounts", fmt.Sprintf(`{"id":%d,"name":"x","imapHost":"h","imapPort":993,"imapSecurity":"tls","imapUser":"u","smtpPort":465,"smtpSecurity":"tls"}`, own.ID), nil); code != 404 {
		t.Fatalf("Admin ändert privates Postfach: %d", code)
	}
	for _, c := range []*client{anna} {
		if code := c.json("DELETE", fmt.Sprintf("/api/admin/accounts/%d", own.ID), "", nil); code != 404 {
			t.Fatalf("Admin löscht privates Postfach: %d", code)
		}
		if code := c.json("DELETE", fmt.Sprintf("/api/my/accounts/%d", own.ID), "", nil); code != 404 {
			t.Fatalf("fremdes privates Postfach gelöscht: %d", code)
		}
	}
	if code := max.json("DELETE", fmt.Sprintf("/api/my/accounts/%d", e.accID), "", nil); code != 404 {
		t.Fatalf("Mitarbeiter löscht Firmenpostfach: %d", code)
	}

	// Notizen der Kollegen zur gleichen Mail (gleiche Message-ID) bleiben im Firmenpostfach
	compID := firstMessageID(t, anna)
	if code := anna.json("POST", "/api/messages/"+compID+"/comments", `{"body":"Geheime Notiz fürs Team"}`, nil); code != 200 {
		t.Fatalf("Notiz: %d", code)
	}
	_, body := max.do("GET", "/api/messages/"+privID+"/team", "", false)
	if strings.Contains(body, "Geheime Notiz") || !strings.Contains(body, `"personal":true`) {
		t.Fatalf("Team-Daten im privaten Postfach: %s", body)
	}
	max.json("GET", fmt.Sprintf("/api/folders/%d/messages", ownInbox.ID), "", &list)
	if list.Messages[0].Comments != 0 {
		t.Fatal("Notizzähler im privaten Postfach")
	}
	if code := max.json("POST", "/api/messages/"+privID+"/comments", `{"body":"x"}`, nil); code != 400 {
		t.Fatalf("Notiz im privaten Postfach: %d", code)
	}

	// Prüfungen beim Anlegen eigener Postfächer
	var my struct {
		Accounts []accountView
		Allowed  bool
	}
	max.json("GET", "/api/my/accounts", "", &my)
	if len(my.Accounts) != 1 || my.Accounts[0].ID != own.ID || !my.Allowed {
		t.Fatalf("Meine Postfächer: %+v", my)
	}
	base := `{"name":"Privat","email":"max@example.org","imapHost":"%s","imapPort":%d,"imapSecurity":"%s","imapUser":"max","imapPass":"pw","smtpPort":465,"smtpSecurity":"tls"}`
	for _, c := range []struct {
		host string
		port int
		sec  string
		want string
	}{
		{"127.0.0.1", 993, "tls", "nicht erlaubt"},
		{"localhost", 993, "tls", "nicht erlaubt"},
		{"169.254.169.254", 993, "tls", "nicht erlaubt"},
		{"mail.example.org", 8080, "tls", "Ports"},
		{"mail.example.org", 143, "none", "verschlüsselt"},
	} {
		res, b := max.do("POST", "/api/my/accounts/test", fmt.Sprintf(base, c.host, c.port, c.sec), true)
		if res.StatusCode != 400 || !strings.Contains(b, c.want) {
			t.Errorf("%s:%d %s: %d %s", c.host, c.port, c.sec, res.StatusCode, b)
		}
	}
	anna.json("POST", "/api/admin/ownaccounts", `{"allowed":false}`, nil)
	res, b := max.do("POST", "/api/my/accounts", fmt.Sprintf(base, "mail.example.org", 993, "tls"), true)
	if res.StatusCode != 400 || !strings.Contains(b, "abgeschaltet") {
		t.Fatalf("abgeschaltet: %d %s", res.StatusCode, b)
	}
}

func (c *client) bg(method, path string) (int, string) {
	req, _ := http.NewRequest(method, c.base+path, nil)
	req.Header.Set("X-Requested-With", "hotelmail")
	req.Header.Set("X-HM-Background", "1")
	res, err := c.hc.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := res.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return res.StatusCode, b.String()
}

func TestIdleTimeout(t *testing.T) {
	e := newEnv(t)
	e.addUser(t, "max", "Max", "user")
	anna := e.client(t)
	anna.loginAs("anna")
	max := e.client(t)
	max.loginAs("max")
	age := func(sec int) {
		e.st.DB.Exec(`UPDATE sessions SET last_seen=last_seen-? WHERE user_id=(SELECT id FROM users WHERE username='max')`, sec)
	}

	if code := anna.json("POST", "/api/admin/idle", `{"minutes":15,"allowLonger":false}`, nil); code != 200 {
		t.Fatalf("Firmenvorgabe: %d", code)
	}
	if code := max.json("POST", "/api/admin/idle", `{"minutes":600,"allowLonger":true}`, nil); code != 403 {
		t.Fatalf("Mitarbeiter ändert Firmenvorgabe: %d", code)
	}
	res, b := max.do("POST", "/api/idle", `{"minutes":60}`, true)
	if res.StatusCode != 400 || !strings.Contains(b, "15 Minuten") {
		t.Fatalf("länger als erlaubt: %d %s", res.StatusCode, b)
	}
	if code := max.json("POST", "/api/idle", `{"minutes":2}`, nil); code != 200 {
		t.Fatalf("kürzer: %d", code)
	}
	var me meResp
	max.json("GET", "/api/me", "", &me)
	if me.Idle.Minutes != 2 || me.Idle.Company != 15 {
		t.Fatalf("idle: %+v", me.Idle)
	}

	// Hintergrund-Abfragen verlängern die Sitzung nicht
	age(100)
	for i := 0; i < 3; i++ {
		if code, _ := max.bg("GET", "/api/counts"); code != 200 {
			t.Fatalf("counts: %d", code)
		}
	}
	_, body := max.bg("GET", "/api/session")
	var sess struct{ Remaining int }
	json.Unmarshal([]byte(body), &sess)
	if sess.Remaining > 25 || sess.Remaining < 10 {
		t.Fatalf("Restzeit nach Hintergrund-Abfragen: %s", body)
	}
	// echte Aktivität verlängert
	max.json("POST", "/api/ping", "", nil)
	_, body = max.bg("GET", "/api/session")
	json.Unmarshal([]byte(body), &sess)
	if sess.Remaining < 110 {
		t.Fatalf("Ping verlängert nicht: %s", body)
	}
	// nach Ablauf abgemeldet
	age(121)
	if code := max.json("GET", "/api/me", "", nil); code != 401 {
		t.Fatalf("nach 2 Minuten noch angemeldet: %d", code)
	}
	// Anna (Firmenvorgabe 15 min) ist nach 3 Minuten noch da
	e.st.DB.Exec(`UPDATE sessions SET last_seen=last_seen-180 WHERE user_id=(SELECT id FROM users WHERE username='anna')`)
	if code := anna.json("GET", "/api/me", "", nil); code != 200 {
		t.Fatalf("Firmenvorgabe nicht beachtet: %d", code)
	}

	// Firma erlaubt längere Zeiten
	max.loginAs("max")
	anna.json("POST", "/api/admin/idle", `{"minutes":15,"allowLonger":true}`, nil)
	if code := max.json("POST", "/api/idle", `{"minutes":60}`, nil); code != 200 {
		t.Fatalf("länger erlaubt: %d", code)
	}
	max.json("GET", "/api/me", "", &me)
	if me.Idle.Minutes != 60 {
		t.Fatalf("eigene längere Zeit: %+v", me.Idle)
	}
	// … und verbietet es wieder: die eigene Zeit wird auf die Vorgabe gekürzt
	anna.json("POST", "/api/admin/idle", `{"minutes":5,"allowLonger":false}`, nil)
	max.json("GET", "/api/me", "", &me)
	if me.Idle.Minutes != 5 {
		t.Fatalf("nicht auf Firmenvorgabe gekürzt: %+v", me.Idle)
	}
	age(6 * 60)
	if code := max.json("GET", "/api/me", "", nil); code != 401 {
		t.Fatalf("Firmenvorgabe nicht durchgesetzt: %d", code)
	}
	_ = time.Second
}

func TestCompanySignature(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.loginAs("anna")
	acc := strconv.FormatInt(e.accID, 10)
	var plain, own store.Identity
	c.json("POST", "/api/identities", `{"accountId":`+acc+`,"name":"Hotel","email":"info@hotel.de","signatureHtml":""}`, &plain)
	c.json("POST", "/api/identities", `{"accountId":`+acc+`,"name":"Bankett","email":"bankett@hotel.de","signatureHtml":"<p>Eigene Bankett-Signatur</p>"}`, &own)
	if code := c.json("POST", "/api/admin/signature", `{"html":"<p>Herzliche Grüße<br>{{name}}</p><script>x</script>","force":false}`, nil); code != 200 {
		t.Fatalf("speichern: %d", code)
	}
	var sig struct {
		HTML  string
		Force bool
	}
	c.json("GET", "/api/admin/signature", "", &sig)
	if strings.Contains(sig.HTML, "script") || !strings.Contains(sig.HTML, "{{name}}") {
		t.Fatalf("nicht bereinigt: %s", sig.HTML)
	}
	sendBody := func(id int64) string {
		t.Helper()
		if code := c.json("POST", "/api/send", fmt.Sprintf(`{"identityId":%d,"to":"gast@example.org","subject":"Test","body":"Hallo"}`, id), nil); code != 200 {
			t.Fatalf("senden: %d", code)
		}
		return string(e.sink.Last().Data)
	}
	if d := sendBody(plain.ID); !strings.Contains(d, "Anna Rezeption") || !strings.Contains(d, "Herzliche Gr") {
		t.Fatalf("Firmensignatur fehlt:\n%s", d)
	}
	if d := sendBody(own.ID); !strings.Contains(d, "Eigene Bankett-Signatur") {
		t.Fatal("eigene Signatur überschrieben, obwohl nicht erzwungen")
	}
	c.json("POST", "/api/admin/signature", `{"html":"<p>Herzliche Grüße<br>{{name}}</p>","force":true}`, nil)
	if d := sendBody(own.ID); strings.Contains(d, "Eigene Bankett-Signatur") || !strings.Contains(d, "Herzliche Gr") {
		t.Fatal("erzwungene Firmensignatur nicht verwendet")
	}
	_, prev := c.do("GET", fmt.Sprintf("/api/identities/%d/preview", own.ID), "", false)
	if !strings.Contains(prev, "Anna Rezeption") {
		t.Fatalf("Vorschau: %s", prev)
	}
}
