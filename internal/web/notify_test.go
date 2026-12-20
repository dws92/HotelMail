package web

import (
	"context"
	"testing"

	"hotelmail/internal/testutil"
)

func TestNotify(t *testing.T) {
	e := newEnv(t)
	maxID := e.addUser(t, "max", "Max", "user")
	if _, err := e.st.DB.Exec(`DELETE FROM account_users WHERE user_id=?`, maxID); err != nil { // sieht kein Postfach
		t.Fatal(err)
	}
	anna := e.client(t)
	anna.loginAs("anna")
	max := e.client(t)
	max.loginAs("max")

	type resp struct {
		Cursor string `json:"cursor"`
		Mails  []struct {
			ID        int64  `json:"id"`
			AccountID int64  `json:"accountId"`
			FromName  string `json:"fromName"`
			Subject   string `json:"subject"`
		} `json:"mails"`
	}
	var r0, m0 resp
	if code := anna.json("GET", "/api/notify", "", &r0); code != 200 || r0.Cursor == "" || len(r0.Mails) != 0 {
		t.Fatalf("Start: %d %+v", code, r0)
	}
	max.json("GET", "/api/notify", "", &m0)

	testutil.Append(t, e.admin, "INBOX", "From: Gerda Gast <gerda@example.org>\r\nTo: info@hotel-test.de\r\n"+
		"Subject: Anfrage Doppelzimmer\r\nMessage-ID: <neu1@example.org>\r\nMIME-Version: 1.0\r\n"+
		"Content-Type: text/plain; charset=utf-8\r\n\r\nHaben Sie im Mai ein Zimmer frei?\r\n")
	acc, _ := e.st.Account(context.Background(), e.accID)
	if err := e.srv.syncer.SyncAccount(context.Background(), acc); err != nil {
		t.Fatal(err)
	}

	var r1 resp
	anna.json("GET", "/api/notify?after="+r0.Cursor, "", &r1)
	if len(r1.Mails) != 1 || r1.Mails[0].Subject != "Anfrage Doppelzimmer" || r1.Mails[0].FromName != "Gerda Gast" || r1.Mails[0].AccountID != e.accID {
		t.Fatalf("neue Mail: %+v", r1)
	}
	var r2 resp
	anna.json("GET", "/api/notify?after="+r1.Cursor, "", &r2)
	if len(r2.Mails) != 0 {
		t.Errorf("doppelt gemeldet: %+v", r2)
	}
	// Postfach abgewählt bzw. ohne Zugriff: keine Meldung
	var r3, m1 resp
	anna.json("GET", "/api/notify?after="+r0.Cursor+"&accounts=0", "", &r3)
	max.json("GET", "/api/notify?after="+m0.Cursor, "", &m1)
	if len(r3.Mails) != 0 || len(m1.Mails) != 0 {
		t.Errorf("Meldung ohne Auswahl/Zugriff: %+v %+v", r3, m1)
	}
}
