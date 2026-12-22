package web

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"hotelmail/internal/store"
	"hotelmail/internal/testutil"
)

func mailFrom(from, id, subject, body string) string {
	return "From: " + from + "\r\nTo: info@hotel-test.de\r\nSubject: " + subject + "\r\nDate: " + time.Now().Format(time.RFC1123Z) +
		"\r\nMessage-ID: <" + id + "@x.example>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + body + "\r\n"
}

func TestAIBlockedSenders(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fo := &fakeOllama{}
	ol := fo.start(t)
	e.srv.ai.http = ol.Client()

	testutil.Append(t, e.admin, "INBOX", guestMail("gast1", "Zimmer im Juli", "Haben Sie im Juli ein Zimmer frei?"))
	testutil.Append(t, e.admin, "INBOX", mailFrom("Lieferant <news@shop.lieferant.de>", "lief1", "Preisliste", "Unsere neue Preisliste Geheimwort42."))
	testutil.Append(t, e.admin, "INBOX", mailFrom("Max <max.muster@gmail.com>", "gm1", "Frage", "Kurze Frage zum Parken."))
	e.resync(t)
	anna := e.client(t)
	anna.loginAs("anna")

	base := `"enabled":true,"auto":true,"url":"` + ol.URL + `","model":"qwen2.5:3b","maxAgeDays":3`
	if code := anna.json("POST", "/api/admin/ai", `{`+base+`,"blocked":["kein eintrag"]}`, nil); code != 400 {
		t.Fatalf("ungültiger Eintrag angenommen: %d", code)
	}
	var set struct{ Blocked []string }
	if code := anna.json("POST", "/api/admin/ai", `{`+base+`,"blocked":["Lieferant.DE","  ","Büro <Chef@Firma.de>","@lieferant.de"]}`, &set); code != 200 {
		t.Fatalf("Einstellungen: %d", code)
	}
	if strings.Join(set.Blocked, ",") != "@lieferant.de,chef@firma.de" {
		t.Fatalf("Liste: %q", set.Blocked)
	}
	// ohne „blocked“ bleibt die Liste
	anna.json("POST", "/api/admin/ai", `{`+base+`}`, &set)
	if len(set.Blocked) != 2 {
		t.Fatalf("Liste ohne Feld verloren: %q", set.Blocked)
	}

	c := e.srv.aiConfig(ctx)
	for i := 0; i < 10; i++ {
		if did, err := e.srv.aiStep(ctx, c); err != nil {
			t.Fatal(err)
		} else if !did {
			break
		}
	}
	for _, p := range fo.seen {
		if strings.Contains(p, "Geheimwort42") {
			t.Fatal("Mail eines gesperrten Absenders ging an das Modell")
		}
	}
	id := func(subject string) string {
		for _, m := range messagesIn(t, e, "INBOX") {
			if m.Subject == subject {
				return strconv.FormatInt(m.ID, 10)
			}
		}
		t.Fatalf("Mail %q fehlt", subject)
		return ""
	}
	type view struct {
		Status, Note, Blocked, Domain, Draft string
	}
	var v view
	anna.json("GET", "/api/messages/"+id("Preisliste")+"/ai", "", &v)
	if v.Status != store.AISkipped || v.Blocked != "@lieferant.de" || !strings.Contains(v.Note, "abgeschaltet") {
		t.Fatalf("gesperrter Absender: %+v", v)
	}
	// von Hand geht es trotzdem
	anna.json("POST", "/api/messages/"+id("Preisliste")+"/ai", "", nil)
	e.srv.aiStep(ctx, c)
	anna.json("GET", "/api/messages/"+id("Preisliste")+"/ai", "", &v)
	if v.Status != store.AIDone || v.Draft == "" {
		t.Fatalf("Handauftrag bei gesperrtem Absender: %+v", v)
	}

	// Mitarbeiter sperrt aus dem KI-Feld heraus
	e.addUser(t, "ben", "Ben", "user")
	ben := e.client(t)
	ben.loginAs("ben")
	gast := id("Zimmer im Juli")
	if code := ben.json("POST", "/api/messages/"+gast+"/ai/block", `{"scope":"address"}`, &v); code != 200 || v.Blocked != "gerda@example.org" || v.Status != "" {
		t.Fatalf("Adresse sperren: %d %+v", code, v)
	}
	if code := ben.json("POST", "/api/messages/"+gast+"/ai/block", `{"scope":"address","extra":1}`, nil); code != 400 {
		t.Fatalf("unbekanntes Feld: %d", code)
	}
	gm := id("Frage")
	v = view{}
	anna.json("GET", "/api/messages/"+gm+"/ai", "", &v)
	if v.Domain != "" {
		t.Fatalf("Freemail-Domain angeboten: %+v", v)
	}
	if code := ben.json("POST", "/api/messages/"+gm+"/ai/block", `{"scope":"domain"}`, nil); code != 400 {
		t.Fatalf("gmail.com ganz gesperrt: %d", code)
	}
	if code := ben.json("POST", "/api/messages/"+gm+"/ai/block", `{"scope":"alles"}`, nil); code != 400 {
		t.Fatalf("ungültiger Bereich: %d", code)
	}
	// wieder freigeben
	if code := ben.json("POST", "/api/messages/"+gast+"/ai/block", `{"off":true}`, &v); code != 200 || v.Blocked != "" {
		t.Fatalf("freigeben: %d %+v", code, v)
	}
	anna.json("GET", "/api/admin/ai", "", &set)
	if strings.Join(set.Blocked, ",") != "@lieferant.de,chef@firma.de" {
		t.Fatalf("Liste nach Freigabe: %q", set.Blocked)
	}
	if code := ben.json("GET", "/api/admin/ai", "", nil); code != 403 {
		t.Fatalf("Mitarbeiter liest KI-Einstellungen: %d", code)
	}
}

func TestBlockedBy(t *testing.T) {
	list := []string{"@lieferant.de", "chef@firma.de"}
	for from, want := range map[string]string{
		"a@lieferant.de": "@lieferant.de", "a@shop.lieferant.de": "@lieferant.de", "a@nichtlieferant.de": "",
		"CHEF@firma.de": "chef@firma.de", "andere@firma.de": "", "kaputt": "",
	} {
		if got := blockedBy(list, from); got != want {
			t.Errorf("%s: %q, erwartet %q", from, got, want)
		}
	}
}
