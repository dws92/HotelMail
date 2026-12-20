package web

import (
	"context"
	"strconv"
	"testing"

	"hotelmail/internal/testutil"
)

func TestReplyToList(t *testing.T) {
	cases := []struct {
		header, from string
		want         []replyAddr
	}{
		{"", "a@hotel.de", nil},
		{"a@hotel.de", "A@hotel.de", nil}, // nur der Absender selbst
		{`"Gerda Gast" <gerda@example.org>`, "noreply@booking.com",
			[]replyAddr{{Name: "Gerda Gast", Address: "gerda@example.org", Foreign: true}}},
		{"reservierung@hotel-test.de", "info@hotel-test.de",
			[]replyAddr{{Address: "reservierung@hotel-test.de"}}},
		{"x@mail.hotel-test.de", "info@hotel-test.de", []replyAddr{{Address: "x@mail.hotel-test.de"}}},
		{"=?utf-8?q?J=C3=BCrgen?= <j@example.org>, b@example.org", "info@x.de",
			[]replyAddr{{Name: "Jürgen", Address: "j@example.org", Foreign: true}, {Address: "b@example.org", Foreign: true}}},
		{"kaputt <<", "info@x.de", nil},
	}
	for _, c := range cases {
		got := replyToList(c.header, c.from)
		if len(got) != len(c.want) {
			t.Errorf("%q: %+v", c.header, got)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%q: %+v, erwartet %+v", c.header, got[i], c.want[i])
			}
		}
	}
}

func TestMessageReplyTo(t *testing.T) {
	e := newEnv(t)
	testutil.Append(t, e.admin, "INBOX", "From: Portal <noreply@portal.example>\r\nReply-To: Gerda Gast <gerda@example.org>\r\n"+
		"To: info@hotel-test.de\r\nSubject: Anfrage über Portal\r\nMessage-ID: <rt1@portal.example>\r\nMIME-Version: 1.0\r\n"+
		"Content-Type: text/plain; charset=utf-8\r\n\r\nHallo\r\n")
	acc, _ := e.st.Account(context.Background(), e.accID)
	if err := e.srv.syncer.SyncAccount(context.Background(), acc); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := e.st.DB.QueryRow(`SELECT id FROM messages WHERE message_id='rt1@portal.example'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	c := e.client(t)
	c.loginAs("anna")
	var d struct {
		ReplyTo []replyAddr `json:"replyTo"`
	}
	c.json("GET", "/api/messages/"+strconv.FormatInt(id, 10), "", &d)
	if len(d.ReplyTo) != 1 || d.ReplyTo[0].Address != "gerda@example.org" || d.ReplyTo[0].Name != "Gerda Gast" || !d.ReplyTo[0].Foreign {
		t.Fatalf("Reply-To: %+v", d.ReplyTo)
	}
}
