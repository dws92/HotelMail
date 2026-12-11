package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func withKey(t *testing.T) string {
	t.Helper()
	priv, pub, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	old := TrustedKeys
	TrustedKeys = []string{pub}
	t.Cleanup(func() { TrustedKeys = old })
	return priv
}

func sums(ver string, files map[string][]byte) []byte {
	var b strings.Builder
	b.WriteString("hotelmail " + ver + "\n")
	for name, data := range files {
		h := sha256.Sum256(data)
		b.WriteString(hex.EncodeToString(h[:]) + "  " + name + "\n")
	}
	return []byte(b.String())
}

func TestSignVerify(t *testing.T) {
	priv := withKey(t)
	s := sums("v1.2.0", map[string][]byte{Platform(): []byte("prog")})
	sig, err := Sign(priv, s)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(s, sig); err != nil {
		t.Fatalf("gültige Signatur abgelehnt: %v", err)
	}
	// Eine Zeile geändert (z. B. andere Prüfsumme oder Version) -> ungültig
	if err := Verify([]byte(strings.Replace(string(s), "v1.2.0", "v9.9.9", 1)), sig); err != ErrBadSignature {
		t.Fatalf("manipulierte Datei: %v", err)
	}
	// Fremder Schlüssel
	other, _, _ := GenerateKey()
	sig2, _ := Sign(other, s)
	if err := Verify(s, sig2); err != ErrBadSignature {
		t.Fatalf("fremder Schlüssel: %v", err)
	}
	if err := Verify(s, []byte("Müll")); err != ErrBadSignature {
		t.Fatalf("Unsinn: %v", err)
	}
	TrustedKeys = nil
	if err := Verify(s, sig); err != ErrNoKeys {
		t.Fatalf("ohne Schlüssel: %v", err)
	}
}

func TestNewer(t *testing.T) {
	cases := []struct {
		cand, cur string
		want      bool
	}{
		{"v1.2.0", "v1.1.9", true},
		{"v1.10.0", "v1.9.0", true},
		{"v2.0.0", "v1.99.99", true},
		{"v1.1.0", "v1.1.0", false},
		{"v1.0.9", "v1.1.0", false},
		{"v1.2.0", "dev", false},         // eigene Builds nie ersetzen
		{"v1.2.0-rc1", "v1.1.0", false},  // keine Vorabversionen
		{"1.2.0", "v1.1.0", false},       // ohne v
		{"v1.02.0", "v1.1.0", false},     // keine führenden Nullen
		{"v1.2.0/../x", "v1.1.0", false}, // kein Pfad
	}
	for _, c := range cases {
		if got := Newer(c.cand, c.cur); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.cand, c.cur, got)
		}
	}
}

// fakeGitHub liefert ein Release wie api.github.com und github.com.
type fakeGitHub struct {
	tag   string
	files map[string][]byte
}

func (f *fakeGitHub) server(t *testing.T) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/x/y/releases/latest" {
			var assets []map[string]string
			for name := range f.files {
				assets = append(assets, map[string]string{"name": name, "browser_download_url": srv.URL + "/releases/download/" + f.tag + "/" + name})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": f.tag, "name": f.tag, "body": "Neu: alles besser",
				"html_url": "https://github.com/x/y", "published_at": time.Now().UTC().Format(time.RFC3339), "assets": assets})
			return
		}
		name := filepath.Base(r.URL.Path)
		if data, ok := f.files[name]; ok {
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func release(t *testing.T, priv, ver, sumsVer string, prog []byte) *fakeGitHub {
	s := sums(sumsVer, map[string][]byte{Platform(): prog})
	sig, _ := Sign(priv, s)
	return &fakeGitHub{tag: ver, files: map[string][]byte{Platform(): prog, "SHA256SUMS": s, "SHA256SUMS.sig": sig}}
}

func TestInstall(t *testing.T) {
	priv := withKey(t)
	ctx := context.Background()
	data := t.TempDir()

	gh := release(t, priv, "v1.3.0", "v1.3.0", []byte("neues Programm"))
	c := &Client{Repo: "x/y", APIBase: gh.server(t).URL}
	rel, err := c.Latest(ctx)
	if err != nil || rel.Tag != "v1.3.0" || !rel.Ready() || rel.Notes != "Neu: alles besser" {
		t.Fatalf("Latest: %+v %v", rel, err)
	}
	if err := c.Install(ctx, rel, data, "v1.2.0"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	best := Best(data, "v1.2.0")
	if best == nil || best.Version != "v1.3.0" {
		t.Fatalf("Best: %+v", best)
	}
	if got, _ := os.ReadFile(best.Path); string(got) != "neues Programm" {
		t.Fatalf("Programm: %q", got)
	}
	if Best(data, "v1.3.0") != nil {
		t.Fatal("gleiche Version darf nicht erneut gestartet werden")
	}
	// Nachträglich manipulierte Datei auf der Platte wird beim Start nicht genommen
	_ = os.WriteFile(best.Path, []byte("böse"), 0o700)
	if Best(data, "v1.2.0") != nil {
		t.Fatal("manipuliertes Programm gestartet")
	}
	// Abgestürzte Version wird gesperrt
	_ = c.Install(ctx, rel, data, "v1.2.0")
	MarkBad(data, "v1.3.0", "Test")
	if Best(data, "v1.2.0") != nil || !IsBad(data, "v1.3.0") {
		t.Fatal("gesperrte Version gestartet")
	}
	// Kein Update auf gleiche/ältere Version
	if err := c.Install(ctx, rel, data, "v1.3.0"); err == nil {
		t.Fatal("gleiche Version installiert")
	}
}

func TestInstallRejectsTampering(t *testing.T) {
	priv := withKey(t)
	ctx := context.Background()
	cases := map[string]func(*fakeGitHub){
		// Programm ausgetauscht, Prüfsummen unverändert
		"Programm getauscht": func(f *fakeGitHub) { f.files[Platform()] = []byte("Schadcode") },
		// Prüfsummen passend zum Schadcode, aber ohne gültige Signatur
		"Prüfsummen getauscht": func(f *fakeGitHub) {
			f.files[Platform()] = []byte("Schadcode")
			f.files["SHA256SUMS"] = sums("v2.0.0", map[string][]byte{Platform(): []byte("Schadcode")})
		},
		// mit fremdem Schlüssel unterschrieben
		"fremde Signatur": func(f *fakeGitHub) {
			other, _, _ := GenerateKey()
			f.files["SHA256SUMS.sig"], _ = Sign(other, f.files["SHA256SUMS"])
		},
		"Signatur fehlt": func(f *fakeGitHub) { delete(f.files, "SHA256SUMS.sig") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			gh := release(t, priv, "v2.0.0", "v2.0.0", []byte("echtes Programm"))
			mutate(gh)
			c := &Client{Repo: "x/y", APIBase: gh.server(t).URL}
			rel, err := c.Latest(ctx)
			if err != nil {
				t.Fatal(err)
			}
			data := t.TempDir()
			if err := c.Install(ctx, rel, data, "v1.0.0"); err == nil {
				t.Fatal("manipuliertes Update installiert")
			}
			if Best(data, "v1.0.0") != nil {
				t.Fatal("Reste eines abgelehnten Updates werden gestartet")
			}
		})
	}
	// Alte, echt signierte Version mit Lücke als „v9.0.0“ ausgegeben
	t.Run("alte Version als neu ausgegeben", func(t *testing.T) {
		gh := release(t, priv, "v9.0.0", "v1.0.1", []byte("alte Version"))
		c := &Client{Repo: "x/y", APIBase: gh.server(t).URL}
		rel, _ := c.Latest(ctx)
		if err := c.Install(ctx, rel, t.TempDir(), "v1.5.0"); err == nil || !strings.Contains(err.Error(), "passt nicht") {
			t.Fatalf("Downgrade nicht erkannt: %v", err)
		}
	})
}

func TestPrune(t *testing.T) {
	priv := withKey(t)
	ctx := context.Background()
	data := t.TempDir()
	for _, v := range []string{"v1.1.0", "v1.2.0", "v1.3.0"} {
		gh := release(t, priv, v, v, []byte("p"+v))
		c := &Client{Repo: "x/y", APIBase: gh.server(t).URL}
		rel, _ := c.Latest(ctx)
		if err := c.Install(ctx, rel, data, "v1.0.0"); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(Dir(data))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "v1.3.0" {
		t.Fatalf("alte Versionen nicht aufgeräumt: %v", names)
	}
}

// Ein Tippfehler im eingebauten Schlüssel würde alle Updates blockieren.
func TestTrustedKeysValid(t *testing.T) {
	if len(TrustedKeys) == 0 {
		t.Fatal("kein Signaturschlüssel eingebaut")
	}
	for _, k := range TrustedKeys {
		raw, err := base64.StdEncoding.DecodeString(k)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			t.Errorf("ungültiger Schlüssel %q", k)
		}
	}
}
