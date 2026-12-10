package store

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseQuery(t *testing.T) {
	cases := map[string]string{
		"rechnung":                `"rechnung"*`,
		"Rechnung Mayer":          `"Rechnung"* AND "Mayer"*`,
		`"familie müller"`:        `"familie müller"`,
		"von:booking.com anreise": `sender:"booking.com"* AND "anreise"*`,
		"angebot -newsletter":     `"angebot"* NOT "newsletter"*`,
		`evil" OR x`:              `"evil"" OR x"*`, // offenes Anführungszeichen: sicher maskiert
		"hat:anhang":              ``,
		"-nur":                    ``,
	}
	for in, want := range cases {
		if got := ParseQuery(in).FTS; got != want {
			t.Errorf("ParseQuery(%q) = %q, erwartet %q", in, got, want)
		}
	}
	q := ParseQuery("ist:ungelesen nach:01.03.2024 vor:2024-12-31 hat:anhang")
	if !q.Unread || !q.HasAttach || q.After == 0 || q.Before == 0 {
		t.Errorf("Filter nicht erkannt: %+v", q)
	}
}

var words = strings.Fields(`zimmer buchung anfrage reservierung anreise abreise doppelzimmer einzelzimmer frühstück
halbpension hochzeit feier bankett tagung seminar rechnung angebot storno stornierung bestätigung gast gäste
familie kinder hund parkplatz garage sauna wellness massage restaurant tisch abendessen mittagessen menü allergie
glutenfrei vegetarisch lieferung getränke bier wein lieferant bewerbung koch kellner rezeption housekeeping
beschwerde lärm heizung dusche handtuch bewertung booking expedia hrs gutschein geburtstag jubiläum weihnachten
silvester ostern pfingsten sommer winter skiurlaub wanderung fahrrad elektroauto ladestation balkon seeblick
bergblick kurtaxe anzahlung überweisung kreditkarte paypal mahnung lieferschein bestellung angebot preisliste
müller schmidt schneider fischer weber meyer wagner becker schulz hoffmann schäfer koch bauer richter klein`)

// TestSearchPerformance erzeugt einen großen Index und misst Suchzeiten.
// Nur mit HM_PERF=1 (dauert etwa eine Minute):  HM_PERF=1 go test -run Perf -v ./internal/store
func TestSearchPerformance(t *testing.T) {
	if os.Getenv("HM_PERF") != "1" {
		t.Skip("nur mit HM_PERF=1")
	}
	n := 150000
	dir := t.TempDir()
	path := filepath.Join(dir, "perf.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	res, _ := st.DB.Exec(`INSERT INTO accounts(name,imap_host,imap_user,imap_pass,smtp_security) VALUES('x','x','x',x'00','tls')`)
	accID, _ := res.LastInsertId()
	var folders []int64
	for _, name := range []string{"INBOX", "Archiv/2022", "Archiv/2023", "Archiv/2024", "Gesendet"} {
		id, _ := st.UpsertFolder(ctx, accID, name, "/", "", false)
		folders = append(folders, id)
	}
	rnd := rand.New(rand.NewSource(1))
	text := func(k int) string {
		var b strings.Builder
		for i := 0; i < k; i++ {
			b.WriteString(words[rnd.Intn(len(words))])
			b.WriteByte(' ')
		}
		return b.String()
	}
	start := time.Now()
	base := time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	for i := 0; i < n; i += 1000 {
		msgs := make([]*Message, 0, 1000)
		docs := make([]IndexDoc, 0, 1000)
		for j := 0; j < 1000; j++ {
			body := text(250) // ~1.700 Zeichen Text pro Mail
			msgs = append(msgs, &Message{
				FolderID: folders[rnd.Intn(len(folders))], UID: uint32(i + j + 1),
				Subject: text(5), FromName: "Absender " + fmt.Sprint(rnd.Intn(3000)), FromAddr: fmt.Sprintf("kunde%d@example%d.de", rnd.Intn(3000), rnd.Intn(50)),
				To: "info@hotel.de", Date: base + int64(rnd.Intn(6*365*86400)), Seen: rnd.Intn(10) > 0,
				HasAttach: rnd.Intn(5) == 0, Snippet: body[:150],
			})
			docs = append(docs, IndexDoc{Body: body})
		}
		if err := st.InsertMessages(ctx, msgs, docs); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d Mails indexiert in %v", n, time.Since(start).Round(time.Second))
	st.DB.Exec(`INSERT INTO messages_fts(messages_fts) VALUES('optimize')`)
	st.DB.Exec(`VACUUM`)
	if fi, err := os.Stat(path); err == nil {
		t.Logf("Datenbankgröße: %.0f MB", float64(fi.Size())/1e6)
	}
	for _, q := range []string{
		"rechnung",                          // sehr häufiges Wort
		"hochzeit bankett müller",           // mehrere Wörter
		`"hochzeit bankett"`,                // Phrase
		"von:kunde123",                      // Absender
		"stornierung nach:2024-01-01",       // + Datum
		"glutenfrei hund sauna -booking",    // mit Ausschluss
		"hat:anhang ist:ungelesen",          // nur Filter
		"schäfer vor:2020-01-01 hat:anhang", // seltene Kombination
		"xyzgibtsnicht",                     // kein Treffer
	} {
		pq := ParseQuery(q)
		t0 := time.Now()
		res, _, err := st.Search(ctx, pq, Sort{}, "", 60)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%-38s %3d Treffer (1. Seite)  %6.1f ms", q, len(res), float64(time.Since(t0).Microseconds())/1000)
	}
	t0 := time.Now()
	st.ListFolder(ctx, folders[0], Sort{}, "", 60)
	t.Logf("%-38s              %6.1f ms", "Ordnerliste (erste Seite)", float64(time.Since(t0).Microseconds())/1000)
}
