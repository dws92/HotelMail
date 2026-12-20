package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"hotelmail/internal/store"
	"hotelmail/internal/testutil"
)

// fakeOllama beantwortet /api/chat: Einordnung (format json) oder Vorschlag.
type fakeOllama struct {
	mu      sync.Mutex
	prompts []string // Prompts der Vorschläge
	class   string   // feste Antwort auf die Einordnung ("" = nach Inhalt)
	seen    []string // alle Anfragen an das Modell
	down    bool
}

func (f *fakeOllama) start(t *testing.T) *httptest.Server {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.down {
			http.Error(w, "weg", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/api/tags":
			io.WriteString(w, `{"models":[{"name":"qwen2.5:3b"}]}`)
		case "/api/chat":
			var in struct {
				Format   string `json:"format"`
				Messages []struct{ Role, Content string }
			}
			json.NewDecoder(r.Body).Decode(&in)
			var all []string
			for _, m := range in.Messages {
				all = append(all, m.Content)
			}
			answer := f.class
			joined := strings.Join(all, "\n")
			f.seen = append(f.seen, joined)
			if f.class == "" { // nach Inhalt einordnen
				answer = `{"kategorie":"anfrage","sprache":"de","themen":["Babybett","Zimmer"]}`
				if strings.Contains(joined, "Servietten") {
					answer = `{"kategorie":"werbung","themen":[]}`
				}
			}
			if in.Format != "json" {
				f.prompts = append(f.prompts, strings.Join(all, "\n"))
				answer = "Betreff: Ihre Anfrage\n\nSehr geehrte Frau Gast,\n\nvielen Dank für Ihre Anfrage. Ein Babybett stellen wir gern für 15 € pro Nacht bereit. Ob im Juli ein Zimmer frei ist, [bitte prüfen: Verfügbarkeit].\n\nHerzliche Grüße\nIhr Team"
			}
			b, _ := json.Marshal(map[string]any{"message": map[string]string{"role": "assistant", "content": answer}, "done": true})
			w.Write(b)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func guestMail(id, subject, body string) string {
	return "From: Gerda Gast <gerda@example.org>\r\nTo: info@hotel-test.de\r\nSubject: " + subject +
		"\r\nDate: " + time.Now().Format(time.RFC1123Z) + "\r\nMessage-ID: <" + id + "@example.org>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + body + "\r\n"
}

func TestAIDrafts(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fo := &fakeOllama{}
	ol := fo.start(t)
	e.srv.ai.http = ol.Client()

	testutil.Append(t, e.admin, "INBOX", guestMail("anfrage1", "Babybett im Juli", "Hallo, haben Sie im Juli ein Zimmer frei und kostet ein Babybett extra?"))
	testutil.Append(t, e.admin, "INBOX", guestMail("werbung1", "Tolle Angebote", "Kaufen Sie jetzt unsere Servietten."))
	testutil.Append(t, e.admin, "INBOX", "From: Booking Support <security@b00king-verify.example>\r\nTo: info@hotel-test.de\r\nSubject: Ihr Konto wird gesperrt\r\nDate: "+
		time.Now().Format(time.RFC1123Z)+"\r\nMessage-ID: <phish1@b00king-verify.example>\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\n\r\n"+
		`<p>Bitte bestätigen Sie sofort Ihr Passwort: <a href="http://192.0.2.7/login">https://booking.com/login</a></p>`+"\r\n")
	e.resync(t)

	anna := e.client(t)
	anna.loginAs("anna")

	// Hotel-Infos anlegen
	var saved struct{ ID int64 }
	if code := anna.json("POST", "/api/admin/facts", `{"category":"Zimmer","title":"Babybett","content":"Babybett 15 € pro Nacht, bitte vorher anmelden."}`, &saved); code != 200 || saved.ID == 0 {
		t.Fatalf("Hotel-Info: %d", code)
	}
	anna.json("POST", "/api/admin/facts", `{"category":"Parken","title":"Ladesäule","content":"Zwei Ladesäulen am Parkplatz."}`, nil)
	if code := anna.json("POST", "/api/admin/facts", `{"title":"","content":"x"}`, nil); code != 400 {
		t.Fatalf("leere Hotel-Info: %d", code)
	}

	// Einstellungen prüfen
	if code := anna.json("POST", "/api/admin/ai", `{"enabled":true,"url":"ftp://x","model":"qwen2.5:3b","maxAgeDays":3}`, nil); code != 400 {
		t.Fatalf("falsche Adresse angenommen: %d", code)
	}
	if code := anna.json("POST", "/api/admin/ai", `{"enabled":true,"url":"`+ol.URL+`","model":"qwen; rm","maxAgeDays":3}`, nil); code != 400 {
		t.Fatalf("falsches Modell angenommen: %d", code)
	}
	var test struct {
		OK       bool
		HasModel bool
	}
	if code := anna.json("POST", "/api/admin/ai/test", `{"url":"`+ol.URL+`","model":"qwen2.5:3b"}`, &test); code != 200 || !test.OK || !test.HasModel {
		t.Fatalf("Verbindungstest: %d %+v", code, test)
	}

	// Ausgeschaltet: nichts passiert, Anfordern geht nicht
	if did, err := e.srv.aiStep(ctx, e.srv.aiConfig(ctx)); did || err != nil {
		t.Fatalf("ausgeschaltet gearbeitet: %v %v", did, err)
	}
	if code := anna.json("POST", "/api/admin/ai", `{"enabled":true,"auto":true,"url":"`+ol.URL+`","model":"qwen2.5:3b","address":"Sie","maxAgeDays":3}`, nil); code != 200 {
		t.Fatalf("Einstellungen: %d", code)
	}
	c := e.srv.aiConfig(ctx)

	byKey := func(subject string) string {
		for _, m := range messagesIn(t, e, "INBOX") {
			if m.Subject == subject {
				return strconv.FormatInt(m.ID, 10)
			}
		}
		t.Fatalf("Mail %q fehlt", subject)
		return ""
	}
	type view struct {
		Enabled  bool
		Status   string
		Category string
		Draft    string
		Gaps     int
		Note     string
		Info     struct {
			HotelInfos []string
		}
	}
	// Alles abarbeiten, bis nichts mehr zu tun ist
	for i := 0; ; i++ {
		did, err := e.srv.aiStep(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		if !did {
			break
		}
		if i > 10 {
			t.Fatal("Warteschlange endet nicht")
		}
	}
	for _, p := range fo.seen {
		if strings.Contains(p, "Passwort") {
			t.Fatal("Phishing-Mail wurde an das Modell gegeben")
		}
	}
	var ph view
	anna.json("GET", "/api/messages/"+byKey("Ihr Konto wird gesperrt")+"/ai", "", &ph)
	if ph.Draft != "" {
		t.Fatalf("Vorschlag für Phishing: %+v", ph)
	}
	if code := anna.json("POST", "/api/messages/"+byKey("Ihr Konto wird gesperrt")+"/ai", "", nil); code != 400 {
		t.Fatalf("Vorschlag für Phishing anforderbar: %d", code)
	}
	var v view
	anna.json("GET", "/api/messages/"+byKey("Tolle Angebote")+"/ai", "", &v)
	if v.Status != store.AISkipped || v.Category != "werbung" || v.Draft != "" {
		t.Fatalf("Werbung: %+v", v)
	}
	anna.json("GET", "/api/messages/"+byKey("Babybett im Juli")+"/ai", "", &v)
	if v.Status != store.AIDone || v.Category != "anfrage" || v.Gaps != 1 {
		t.Fatalf("Anfrage: %+v", v)
	}
	if strings.Contains(v.Draft, "Betreff") || strings.Contains(v.Draft, "Herzliche Grüße") || !strings.HasPrefix(v.Draft, "Sehr geehrte") {
		t.Fatalf("Vorschlag nicht bereinigt: %q", v.Draft)
	}
	if !strings.Contains(strings.Join(v.Info.HotelInfos, ","), "Babybett") {
		t.Fatalf("Quellen: %+v", v.Info)
	}
	ok := false
	for _, p := range fo.prompts {
		ok = ok || (strings.Contains(p, "15 € pro Nacht") && strings.Contains(p, "Babybett im Juli"))
	}
	if !ok {
		t.Fatalf("Prompt ohne Hotel-Info oder Mail: %q", fo.prompts)
	}

	// Verschlüsselt gespeichert
	var raw []byte
	e.st.DB.QueryRow(`SELECT draft FROM ai_drafts WHERE category='anfrage'`).Scan(&raw)
	if len(raw) == 0 || strings.Contains(string(raw), "Babybett") {
		t.Fatalf("Vorschlag nicht verschlüsselt: %q", raw)
	}

	// Von Hand für die Werbung anfordern → Vorschlag trotz Kategorie
	id := byKey("Tolle Angebote")
	anna.json("POST", "/api/messages/"+id+"/ai", "", &v)
	if v.Status != store.AIWaiting {
		t.Fatalf("Anfordern: %+v", v)
	}
	fo.class = `{"kategorie":"werbung"}`
	if did, err := e.srv.aiStep(ctx, c); !did || err != nil {
		t.Fatalf("Handauftrag: %v %v", did, err)
	}
	anna.json("GET", "/api/messages/"+id+"/ai", "", &v)
	if v.Status != store.AIDone || v.Draft == "" {
		t.Fatalf("Handauftrag: %+v", v)
	}

	// Ollama nicht erreichbar: Handauftrag → Fehlertext
	fo.mu.Lock()
	fo.down = true
	fo.mu.Unlock()
	anna.json("POST", "/api/messages/"+id+"/ai", "", nil)
	e.srv.aiStep(ctx, c)
	anna.json("GET", "/api/messages/"+id+"/ai", "", &v)
	if v.Status != store.AIFailed || v.Note == "" {
		t.Fatalf("Fehler: %+v", v)
	}

	// Mitarbeiter: Hotel-Infos lesen ja, ändern nein
	e.addUser(t, "ben", "Ben", "user")
	ben := e.client(t)
	ben.loginAs("ben")
	var facts []store.Fact
	if code := ben.json("GET", "/api/facts", "", &facts); code != 200 || len(facts) != 2 {
		t.Fatalf("Hotel-Infos lesen: %d %d", code, len(facts))
	}
	if code := ben.json("POST", "/api/admin/facts", `{"title":"x","content":"y"}`, nil); code != 403 {
		t.Fatalf("Mitarbeiter darf Hotel-Infos ändern: %d", code)
	}
	if code := ben.json("POST", "/api/admin/ai", `{}`, nil); code != 403 {
		t.Fatalf("Mitarbeiter darf KI einstellen: %d", code)
	}
	if code := anna.json("DELETE", "/api/admin/facts/"+strconv.FormatInt(saved.ID, 10), "", nil); code != 200 {
		t.Fatalf("Löschen: %d", code)
	}
}

func TestAISiteCrawl(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/":
			io.WriteString(w, `<html><head><title>Hotel Test</title></head><body><nav><a href="/fruehstueck">Frühstück</a></nav><p>Willkommen im Hotel Test direkt am Marktplatz der Altstadt.</p></body></html>`)
		case "/fruehstueck":
			io.WriteString(w, `<html><head><title>Frühstück</title></head><body><p>Frühstück gibt es von 7 bis 10:30 Uhr im Wintergarten.</p></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.Close)
	e.srv.ai.http = site.Client()
	e.srv.crawlSite(ctx, site.URL)
	r := e.srv.siteResult(ctx)
	if r.Error != "" || r.Pages != 2 {
		t.Fatalf("Einlesen: %+v", r)
	}
	found, err := e.st.SearchSite(ctx, []string{"Frühstück"}, 5)
	if err != nil || len(found) == 0 || !strings.Contains(found[0].Text, "Wintergarten") {
		t.Fatalf("Suche: %v %+v", err, found)
	}
}

// Der Vorschlag kennt den bisherigen Gesprächsverlauf (aus demselben Postfach).
func TestAIDraftUsesHistory(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fo := &fakeOllama{}
	ol := fo.start(t)
	e.srv.ai.http = ol.Client()
	first := "From: Maren Gast <maren@example.org>\r\nTo: info@hotel-test.de\r\nSubject: Tagungsraum\r\nDate: " +
		time.Now().Add(-48*time.Hour).Format(time.RFC1123Z) + "\r\nMessage-ID: <t1@example.org>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nIch frage einen Tagungsraum für 20 Personen am 14.01.2027 an.\r\n"
	answer := "From: Hotel <info@hotel-test.de>\r\nTo: maren@example.org\r\nSubject: AW: Tagungsraum\r\nDate: " +
		time.Now().Add(-24*time.Hour).Format(time.RFC1123Z) + "\r\nMessage-ID: <t2@hotel-test.de>\r\nIn-Reply-To: <t1@example.org>\r\nReferences: <t1@example.org>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nAnbei unser Angebot für den Seeblick-Saal.\r\n"
	update := "From: Maren Gast <maren@example.org>\r\nTo: info@hotel-test.de\r\nSubject: AW: AW: Tagungsraum\r\nDate: " +
		time.Now().Format(time.RFC1123Z) + "\r\nMessage-ID: <t3@example.org>\r\nIn-Reply-To: <t2@hotel-test.de>\r\nReferences: <t1@example.org> <t2@hotel-test.de>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nWir haben jetzt 15 Zusagen und melden uns im Januar.\r\n"
	testutil.Append(t, e.admin, "INBOX", first)
	testutil.Append(t, e.admin, "Gesendet", answer)
	testutil.Append(t, e.admin, "INBOX", update)
	e.resync(t)
	e.st.SetSetting(ctx, SettingAI, `{"enabled":true,"auto":false,"url":"`+ol.URL+`","model":"qwen2.5:3b","maxAgeDays":3}`)
	var id int64
	for _, m := range messagesIn(t, e, "INBOX") {
		if m.MessageID == "t3@example.org" || strings.Contains(m.MessageID, "t3@") {
			id = m.ID
		}
	}
	anna := e.client(t)
	anna.loginAs("anna")
	if code := anna.json("POST", "/api/messages/"+strconv.FormatInt(id, 10)+"/ai", "", nil); code != 200 {
		t.Fatalf("Anfordern: %d", code)
	}
	if did, err := e.srv.aiStep(ctx, e.srv.aiConfig(ctx)); !did || err != nil {
		t.Fatalf("Schritt: %v %v", did, err)
	}
	if len(fo.prompts) != 1 {
		t.Fatalf("Prompts: %d", len(fo.prompts))
	}
	p := fo.prompts[0]
	if !strings.Contains(p, "<verlauf>") || !strings.Contains(p, "14.01.2027") || !strings.Contains(p, "--- Hotel,") || !strings.Contains(p, "Seeblick-Saal") {
		t.Fatalf("Verlauf fehlt im Prompt:\n%s", p)
	}
}

// Cloud-Anbieter: Bestätigung nötig, Schlüssel verschlüsselt und nie in Antworten,
// Kontaktdaten werden vor dem Senden geschwärzt, Absenderadresse geht nicht mit.
func TestAICloudProvider(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var mu sync.Mutex
	var auths, prompts []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auths = append(auths, r.Header.Get("Authorization"))
		if r.URL.Path == "/v1/models" {
			io.WriteString(w, `{"data":[{"id":"cloud-modell"}]}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		prompts = append(prompts, string(b))
		answer := "Guten Tag Frau Gast,\n\nvielen Dank für Ihre Anfrage."
		if strings.Contains(string(b), "json_object") || strings.Contains(string(b), "kategorie") {
			answer = `{"kategorie":"anfrage","sprache":"de","themen":[]}`
		}
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer}}}})
		w.Write(out)
	}))
	t.Cleanup(ts.Close)
	e.srv.ai.http = ts.Client()
	testutil.Append(t, e.admin, "INBOX", guestMail("cloud1", "Zimmer im Mai", "Hallo, bitte rufen Sie mich an: 0171 2345678 oder schreiben Sie an privat@gast.example. Gerda"))
	e.resync(t)
	anna := e.client(t)
	anna.loginAs("anna")

	base := `"provider":"compat","url":"` + ts.URL + `/v1","model":"cloud-modell","maxAgeDays":3,"auto":true`
	if code := anna.json("POST", "/api/admin/ai", `{"enabled":true,`+base+`,"apiKey":"sk-geheim-123"}`, nil); code != 400 {
		t.Fatalf("Cloud ohne Bestätigung: %d", code)
	}
	if code := anna.json("POST", "/api/admin/ai", `{"enabled":true,"cloudConsent":true,`+base+`}`, nil); code != 400 {
		t.Fatalf("Cloud ohne Schlüssel: %d", code)
	}
	var test struct{ Models []string }
	if code := anna.json("POST", "/api/admin/ai/test", `{"provider":"compat","url":"`+ts.URL+`/v1","apiKey":"sk-geheim-123"}`, &test); code != 200 || len(test.Models) != 1 {
		t.Fatalf("Modelle laden: %d %+v", code, test)
	}
	_, raw := anna.do("POST", "/api/admin/ai", `{"enabled":true,"cloudConsent":true,`+base+`,"apiKey":"sk-geheim-123"}`, true)
	if !strings.Contains(raw, `"compat":true`) || strings.Contains(raw, "sk-geheim") {
		t.Fatalf("Schlüssel in der Antwort oder nicht gespeichert: %s", raw)
	}
	if v := e.st.Setting(ctx, SettingAIKeys); strings.Contains(v, "sk-geheim") {
		t.Fatal("Schlüssel im Klartext gespeichert")
	}
	// ohne neuen Schlüssel speichern: der alte bleibt
	if code := anna.json("POST", "/api/admin/ai", `{"enabled":true,"cloudConsent":true,`+base+`}`, nil); code != 200 {
		t.Fatalf("speichern ohne neuen Schlüssel: %d", code)
	}
	for i := 0; i < 10; i++ {
		did, err := e.srv.aiStep(ctx, e.srv.aiConfig(ctx))
		if err != nil {
			t.Fatal(err)
		}
		if !did {
			break
		}
	}
	mu.Lock()
	defer mu.Unlock()
	draft := ""
	for _, p := range prompts {
		if strings.Contains(p, "Zimmer im Mai") && strings.Contains(p, "ANTWORT DES HOTELS") {
			draft = p
		}
	}
	for _, a := range auths {
		if a != "Bearer sk-geheim-123" {
			t.Fatalf("Schlüssel nicht gesendet: %q", a)
		}
	}
	for _, p := range prompts {
		for _, leak := range []string{"2345678", "privat@gast", "gerda@example.org"} {
			if strings.Contains(p, leak) {
				t.Fatalf("%q an den Cloud-Dienst gesendet", leak)
			}
		}
	}
	if !strings.Contains(draft, "[Telefon]") || !strings.Contains(draft, "Gerda Gast") {
		t.Fatalf("geschwärzter Text oder Name fehlt: %s", draft)
	}
}
