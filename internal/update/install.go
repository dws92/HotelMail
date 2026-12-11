package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultRepo ist das GitHub-Repository, aus dem Updates kommen.
const DefaultRepo = "dws92/HotelMail"

// Release ist ein veröffentlichtes Release auf GitHub.
type Release struct {
	Tag       string    `json:"tag"`
	Name      string    `json:"name"`
	Notes     string    `json:"notes"`
	URL       string    `json:"url"`
	Published time.Time `json:"published"`
	assets    map[string]string
}

// Client fragt GitHub nach dem neuesten Release.
type Client struct {
	Repo    string
	APIBase string // nur für Tests; leer = https://api.github.com
	HTTP    *http.Client
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 5 * time.Minute}
}

// Latest liefert das neueste veröffentlichte Release (keine Entwürfe, keine Vorabversionen).
func (c *Client) Latest(ctx context.Context) (*Release, error) {
	base := c.APIBase
	if base == "" {
		base = "https://api.github.com"
	}
	repo := c.Repo
	if repo == "" {
		repo = DefaultRepo
	}
	var gh struct {
		Tag       string    `json:"tag_name"`
		Name      string    `json:"name"`
		Body      string    `json:"body"`
		URL       string    `json:"html_url"`
		Published time.Time `json:"published_at"`
		Draft     bool      `json:"draft"`
		Pre       bool      `json:"prerelease"`
		Assets    []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	body, err := c.get(ctx, base+"/repos/"+repo+"/releases/latest", 1<<20)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, &gh); err != nil {
		return nil, fmt.Errorf("Antwort von GitHub unlesbar: %w", err)
	}
	if gh.Draft || gh.Pre {
		return nil, errors.New("kein veröffentlichtes Release")
	}
	r := &Release{Tag: gh.Tag, Name: gh.Name, Notes: gh.Body, URL: gh.URL, Published: gh.Published, assets: map[string]string{}}
	for _, a := range gh.Assets {
		r.assets[a.Name] = a.URL
	}
	return r, nil
}

// Ready meldet, ob das Release alle Dateien für diese Plattform enthält. Direkt
// nach dem Veröffentlichen baut GitHub Actions die Dateien erst noch.
func (r *Release) Ready() bool {
	return r.assets["SHA256SUMS"] != "" && r.assets["SHA256SUMS.sig"] != "" && r.assets[Platform()] != ""
}

func (c *Client) get(ctx context.Context, u string, limit int64) ([]byte, error) {
	var buf bytes.Buffer
	if err := c.download(ctx, u, limit, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (c *Client) download(ctx context.Context, u string, limit int64, w io.Writer) error {
	pu, err := url.Parse(u)
	if err != nil || (pu.Scheme != "https" && !strings.HasPrefix(u, "http://127.0.0.1")) {
		return fmt.Errorf("unsichere Adresse: %s", u)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "HotelMail-Updater")
	req.Header.Set("Accept", "application/vnd.github+json")
	if strings.Contains(u, "/releases/download/") {
		req.Header.Set("Accept", "application/octet-stream")
	}
	res, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("GitHub nicht erreichbar: %w", err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return errors.New("kein Release gefunden – entweder ist noch keins veröffentlicht, oder das GitHub-Repository ist privat (Updates brauchen ein öffentliches Repository)")
	case res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests:
		return errors.New("GitHub hat die Anfrage abgelehnt (zu viele Anfragen?) – später erneut versuchen")
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("GitHub antwortet mit %s", res.Status)
	}
	n, err := io.Copy(w, io.LimitReader(res.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return errors.New("Datei ist unerwartet groß – abgebrochen")
	}
	return nil
}

// Platform ist der Dateiname des Programms für dieses Betriebssystem.
func Platform() string {
	name := "hotelmail_" + runtime.GOOS + "_" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// --- Versionen ----------------------------------------------------------------------

type semver [3]int

// parseVersion akzeptiert nur "v1.2.3" – Vorabversionen und eigene Builds ("dev") nicht.
func parseVersion(v string) (semver, bool) {
	var s semver
	p := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if !strings.HasPrefix(v, "v") || len(p) != 3 {
		return s, false
	}
	for i, x := range p {
		n, err := strconv.Atoi(x)
		if err != nil || n < 0 || x != strconv.Itoa(n) {
			return s, false
		}
		s[i] = n
	}
	return s, true
}

func (a semver) less(b semver) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// Newer meldet, ob candidate eine neuere Version als current ist. Eigene Builds
// ohne Versionsnummer werden nie ersetzt.
func Newer(candidate, current string) bool {
	c, ok1 := parseVersion(candidate)
	cur, ok2 := parseVersion(current)
	return ok1 && ok2 && cur.less(c)
}

// Supported meldet, ob sich diese Programmversion selbst aktualisieren kann.
func Supported(current string) bool {
	_, ok := parseVersion(current)
	return ok && len(TrustedKeys) > 0
}

// --- Installation ---------------------------------------------------------------------

// Dir ist der Ordner für heruntergeladene Versionen im Datenverzeichnis.
func Dir(dataDir string) string { return filepath.Join(dataDir, "updates") }

// Install lädt das Release herunter, prüft Signatur und Prüfsumme und legt es
// unter <data>/updates/<version>/ ab. Aktiv wird es beim nächsten Start.
func (c *Client) Install(ctx context.Context, r *Release, dataDir, current string) error {
	if !Newer(r.Tag, current) {
		return fmt.Errorf("%s ist nicht neuer als %s", r.Tag, current)
	}
	if !r.Ready() {
		return errors.New("das Release enthält (noch) nicht alle Dateien für dieses System")
	}
	sums, err := c.get(ctx, r.assets["SHA256SUMS"], 64<<10)
	if err != nil {
		return err
	}
	sig, err := c.get(ctx, r.assets["SHA256SUMS.sig"], 4<<10)
	if err != nil {
		return err
	}
	if err := Verify(sums, sig); err != nil {
		return err
	}
	ver, files, err := ParseSums(sums)
	if err != nil {
		return err
	}
	if ver != r.Tag {
		return fmt.Errorf("Version in der Signatur (%s) passt nicht zum Release (%s)", ver, r.Tag)
	}
	want := files[Platform()]
	if want == nil {
		return fmt.Errorf("keine Prüfsumme für %s", Platform())
	}

	root := Dir(dataDir)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(root, ".neu-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	f, err := os.OpenFile(filepath.Join(tmp, Platform()), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	h := sha256.New()
	err = c.download(ctx, r.assets[Platform()], 300<<20, io.MultiWriter(f, h))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if !bytes.Equal(h.Sum(nil), want) {
		return errors.New("Prüfsumme der heruntergeladenen Datei stimmt nicht – Update verworfen")
	}
	if err := os.WriteFile(filepath.Join(tmp, "SHA256SUMS"), sums, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, "SHA256SUMS.sig"), sig, 0o600); err != nil {
		return err
	}
	final := filepath.Join(root, r.Tag)
	_ = os.RemoveAll(final) // halbfertiger oder als fehlerhaft markierter Versuch
	if err := os.Rename(tmp, final); err != nil {
		return err
	}
	prune(root, current, r.Tag)
	return nil
}

// prune löscht ältere heruntergeladene Versionen (die laufende bleibt erhalten).
func prune(root, current, keep string) {
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		n := e.Name()
		if n == keep || n == current || !e.IsDir() {
			continue
		}
		if _, ok := parseVersion(n); ok && Newer(keep, n) {
			_ = os.RemoveAll(filepath.Join(root, n))
		}
	}
}

// Candidate ist eine heruntergeladene, geprüfte Version.
type Candidate struct {
	Version string
	Path    string
}

// Best liefert die neueste heruntergeladene Version, die neuer als current ist
// und deren Signatur und Prüfsumme (erneut) stimmen. nil = keine.
func Best(dataDir, current string) *Candidate {
	root := Dir(dataDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && Newer(e.Name(), current) {
			names = append(names, e.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool { return Newer(names[i], names[j]) })
	for _, n := range names {
		dir := filepath.Join(root, n)
		if _, err := os.Stat(filepath.Join(dir, "FEHLERHAFT")); err == nil {
			continue
		}
		if err := checkInstalled(dir, n); err == nil {
			return &Candidate{Version: n, Path: filepath.Join(dir, Platform())}
		}
	}
	return nil
}

func checkInstalled(dir, ver string) error {
	sums, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS.sig"))
	if err != nil {
		return err
	}
	if err := Verify(sums, sig); err != nil {
		return err
	}
	v, files, err := ParseSums(sums)
	if err != nil {
		return err
	}
	if v != ver || files[Platform()] == nil {
		return errors.New("Version passt nicht")
	}
	f, err := os.Open(filepath.Join(dir, Platform()))
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if !bytes.Equal(h.Sum(nil), files[Platform()]) {
		return errors.New("Prüfsumme stimmt nicht")
	}
	return nil
}

// MarkBad sperrt eine Version, die direkt nach dem Start abgestürzt ist.
func MarkBad(dataDir, ver, reason string) {
	_ = os.WriteFile(filepath.Join(Dir(dataDir), ver, "FEHLERHAFT"), []byte(reason+"\n"), 0o600)
}
