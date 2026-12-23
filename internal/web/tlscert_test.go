package web

import (
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newTestTLS(t *testing.T, names ...string) *TLSManager {
	t.Helper()
	m, err := NewTLSManager(t.TempDir(), "", "", "", quietLog())
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		names = []string{"localhost", "127.0.0.1", "rezeption"}
	}
	m.hostNames = func() []string { return names }
	return m
}

func TestTLSSelfSigned(t *testing.T) {
	m := newTestTLS(t)
	if m.Enabled() {
		t.Fatal("vor SetMode darf HTTPS nicht aktiv sein")
	}
	if err := m.SetMode(TLSSelf); err != nil {
		t.Fatal(err)
	}
	mode, info, _ := m.Status()
	if mode != TLSSelf || info == nil || !info.SelfSigned || !m.SelfSigned() {
		t.Fatalf("Status: %v %+v", mode, info)
	}
	for _, n := range []string{"localhost", "127.0.0.1", "rezeption"} {
		if !slices.Contains(info.Names, n) {
			t.Errorf("Name %s fehlt: %v", n, info.Names)
		}
	}
	if len(strings.Split(info.Fingerprint, ":")) != 32 {
		t.Errorf("Fingerabdruck: %s", info.Fingerprint)
	}
	leaf := m.cert.Leaf
	if leaf.IsCA {
		t.Error("das Serverzertifikat darf keine CA sein")
	}
	// Stammzertifikat: CA ohne Zwischenstellen, nur für das eigene Netz
	ca := m.ca
	if ca == nil || !ca.IsCA || !ca.MaxPathLenZero || info.CAFingerprint != fingerprint(ca) {
		t.Fatalf("Stammzertifikat: %+v", info)
	}
	if string(m.CertPEM()) != string(m.caPEM) {
		t.Error("zum Installieren muss das Stammzertifikat angeboten werden")
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	for _, n := range []string{"rezeption", "127.0.0.1"} {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: n}); err != nil {
			t.Errorf("Serverzertifikat für %s nicht gültig: %v", n, err)
		}
	}
	// Einschränkung greift: ein mit dem Stammschlüssel ausgestelltes Zertifikat für
	// eine fremde Webseite oder öffentliche IP-Adresse wird abgelehnt
	caPair, _, err := loadPair(filepath.Join(m.dir, caCertFile), filepath.Join(m.dir, caKeyFile), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"www.sparkasse.de", "8.8.8.8"} {
		bad, _, err := createLeaf([]string{n}, ca, caPair.PrivateKey.(crypto.Signer), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		blk, _ := pem.Decode(bad)
		bc, _ := x509.ParseCertificate(blk.Bytes)
		if _, err := bc.Verify(x509.VerifyOptions{Roots: pool, DNSName: n}); err == nil {
			t.Errorf("Stammzertifikat bestätigt fremden Namen %s", n)
		}
	}
	// nicht erlaubte Namen kommen gar nicht erst ins Zertifikat
	if permittedBy(ca, "www.sparkasse.de") || permittedBy(ca, "8.8.8.8") || !permittedBy(ca, "192.168.1.18") || !permittedBy(ca, "nas.local") {
		t.Error("permittedBy")
	}
	if d := time.Until(leaf.NotAfter); d > 826*24*time.Hour || d < 800*24*time.Hour {
		t.Errorf("Laufzeit %v", d)
	}
	// Schlüssel nur für den Besitzer lesbar
	if runtime.GOOS != "windows" {
		st, err := os.Stat(filepath.Join(m.dir, selfKeyFile))
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("Schlüsseldatei: %v %v", st.Mode(), err)
		}
	}

	// zweiter Start: dasselbe Zertifikat wiederverwenden (sonst müsste man es neu verteilen)
	fp := info.Fingerprint
	m2, _ := NewTLSManager(filepath.Dir(m.dir), "", "", "", quietLog())
	m2.hostNames = m.hostNames
	if err := m2.SetMode(TLSSelf); err != nil {
		t.Fatal(err)
	}
	if _, i2, _ := m2.Status(); i2.Fingerprint != fp {
		t.Error("Zertifikat wurde beim Neustart unnötig neu erzeugt")
	}

	// neue IP-Adresse: erneuern, alte Namen behalten
	m2.hostNames = func() []string { return []string{"localhost", "192.168.1.20"} }
	m2.lastRenewCheck = time.Time{}
	m2.renewIfNeeded()
	_, i3, _ := m2.Status()
	if i3.Fingerprint == fp {
		t.Fatal("bei neuer IP-Adresse muss erneuert werden")
	}
	for _, n := range []string{"192.168.1.20", "rezeption", "127.0.0.1"} {
		if !slices.Contains(i3.Names, n) {
			t.Errorf("nach Erneuerung fehlt %s: %v", n, i3.Names)
		}
	}

	// Erneuerung behält das Stammzertifikat (Geräte müssen nichts neu installieren)
	if i3.CAFingerprint != info.CAFingerprint {
		t.Error("Stammzertifikat bei Erneuerung gewechselt")
	}
	// öffentliche IP-Adresse (z. B. Server im Internet): nicht ins Zertifikat, keine Dauer-Erneuerung
	m2.hostNames = func() []string { return []string{"localhost", "192.168.1.20", "203.0.113.5"} }
	m2.lastRenewCheck = time.Time{}
	m2.renewIfNeeded()
	if _, i5, _ := m2.Status(); i5.Fingerprint != i3.Fingerprint || slices.Contains(i5.Names, "203.0.113.5") {
		t.Errorf("öffentliche IP: %+v", i5)
	}

	// Aufruf über eine Adresse, die der Rechner selbst nicht kennt (Docker auf der NAS):
	// gelernt, ins Zertifikat übernommen und gemerkt; fremde Namen nicht
	m2.Learn("192.168.1.18:8080")
	m2.Learn("www.sparkasse.de")
	m2.Learn("[fd00::18]:8080")
	_, i6, _ := m2.Status()
	if !slices.Contains(i6.Names, "192.168.1.18") || !slices.Contains(i6.Names, "fd00::18") || slices.Contains(i6.Names, "www.sparkasse.de") || i6.CAFingerprint != info.CAFingerprint {
		t.Fatalf("gelernte Namen: %v", i6.Names)
	}
	m3, _ := NewTLSManager(filepath.Dir(m.dir), "", "", "", quietLog())
	m3.hostNames = m2.hostNames
	m3.SetMode(TLSSelf)
	if _, i7, _ := m3.Status(); i7.Fingerprint != i6.Fingerprint {
		t.Error("gelernte Namen nach Neustart vergessen")
	}
	i3 = i6

	// kurz vor Ablauf: erneuern
	m2.now = func() time.Time { return time.Now().Add(810 * 24 * time.Hour) }
	m2.lastRenewCheck = time.Time{}
	m2.renewIfNeeded()
	if _, i4, _ := m2.Status(); i4.Fingerprint == i3.Fingerprint {
		t.Error("kurz vor Ablauf muss erneuert werden")
	}
}

func TestTLSCustom(t *testing.T) {
	m := newTestTLS(t)
	if err := m.SetMode(TLSCustom); err == nil {
		t.Fatal("ohne hinterlegtes Zertifikat muss SetMode(custom) scheitern")
	}
	certPEM, keyPEM, err := createSelfSigned([]string{"mail.hotel.de"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	otherCert, otherKey, _ := createSelfSigned([]string{"anders.de"}, time.Now())

	bad := []struct {
		name      string
		cert, key []byte
		want      string
	}{
		{"Schlüssel passt nicht", certPEM, otherKey, "passen nicht"},
		{"kein PEM", []byte("hallo"), keyPEM, "PEM"},
		{"Schlüssel vertauscht", keyPEM, certPEM, "PEM"},
		{"mit Passwort", certPEM, []byte("-----BEGIN ENCRYPTED PRIVATE KEY-----\nxx\n-----END ENCRYPTED PRIVATE KEY-----\n"), "Passwort"},
	}
	for _, b := range bad {
		if err := m.SetCustom(b.cert, b.key); err == nil || !strings.Contains(err.Error(), b.want) {
			t.Errorf("%s: %v", b.name, err)
		}
	}
	_ = otherCert
	if m.Enabled() {
		t.Fatal("ungültige Dateien dürfen nichts einschalten")
	}

	// abgelaufen
	oldCert, oldKey, _ := createSelfSigned([]string{"mail.hotel.de"}, time.Now().Add(-900*24*time.Hour))
	if err := m.SetCustom(oldCert, oldKey); err == nil || !strings.Contains(err.Error(), "abgelaufen") {
		t.Errorf("abgelaufen: %v", err)
	}

	if err := m.SetCustom(certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
	mode, info, _ := m.Status()
	if mode != TLSCustom || info.SelfSigned || m.SelfSigned() || !slices.Contains(info.Names, "mail.hotel.de") {
		t.Fatalf("%s %+v", mode, info)
	}
	// nach Neustart wieder da
	m2, _ := NewTLSManager(filepath.Dir(m.dir), "", "", "", quietLog())
	if err := m2.SetMode(TLSCustom); err != nil {
		t.Fatal(err)
	}
	if err := m2.SetMode(TLSOff); err != nil || m2.Enabled() {
		t.Fatal("ausschalten:", err)
	}
}

func TestTLSEnv(t *testing.T) {
	dir := t.TempDir()
	if _, err := NewTLSManager(dir, "", "nur-zertifikat.pem", "", quietLog()); err == nil {
		t.Error("HM_TLS_CERT ohne HM_TLS_KEY muss abgelehnt werden")
	}
	if _, err := NewTLSManager(dir, "irgendwas", "", "", quietLog()); err == nil {
		t.Error("unbekanntes HM_TLS muss abgelehnt werden")
	}
	m, err := NewTLSManager(dir, "off", "", "", quietLog())
	if err != nil || !m.Locked || m.Enabled() {
		t.Fatalf("HM_TLS=off: %v", err)
	}
	if err := m.SetCustom(nil, nil); err == nil {
		t.Error("vorgegebene Einstellung darf nicht änderbar sein")
	}
	certPEM, keyPEM, _ := createSelfSigned([]string{"mail.hotel.de"}, time.Now())
	cf, kf := filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	os.WriteFile(cf, certPEM, 0o600)
	os.WriteFile(kf, keyPEM, 0o600)
	m, err = NewTLSManager(dir, "", cf, kf, quietLog())
	if err != nil || !m.Locked || m.Mode() != TLSCustom || !m.Enabled() {
		t.Fatalf("HM_TLS_CERT: %v", err)
	}
}

// HTTPS und http:// auf demselben Port; http:// von anderen Rechnern wird
// umgeleitet, am Rechner selbst nicht.
func TestListenerHTTPSAndPlain(t *testing.T) {
	m := newTestTLS(t)
	if err := m.SetMode(TLSSelf); err != nil {
		t.Fatal(err)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			io.WriteString(w, "https")
		} else {
			io.WriteString(w, "http")
		}
	})
	l := NewListener(h, quietLog())
	l.TLS = m
	remote := false
	l.isLocal = func(string) bool { return !remote }
	if err := l.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	addr := l.Addr()
	pool := x509.NewCertPool()
	pool.AddCert(m.ca) // wie ein Gerät, auf dem das Stammzertifikat installiert ist
	client := &http.Client{
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       5 * time.Second,
	}
	get := func(url string) (int, string, string) {
		t.Helper()
		resp, err := client.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), resp.Header.Get("Location")
	}

	// HTTPS mit gültigem Zertifikat (Name 127.0.0.1 im Zertifikat)
	if code, body, _ := get("https://" + addr + "/"); code != 200 || body != "https" {
		t.Fatalf("https: %d %q", code, body)
	}
	// http:// am Rechner selbst: direkt bedient
	if code, body, _ := get("http://" + addr + "/x?y=1"); code != 200 || body != "http" {
		t.Fatalf("http lokal: %d %q", code, body)
	}
	// http:// von einem anderen Rechner: Umleitung auf https://
	remote = true
	if code, _, loc := get("http://" + addr + "/x?y=1"); code != http.StatusTemporaryRedirect || loc != "https://"+addr+"/x?y=1" {
		t.Fatalf("http entfernt: %d %q", code, loc)
	}
	// Startseite über http:// → erst „Verbinden“; die Seite selbst ohne Umleitung
	if code, _, loc := get("http://" + addr + "/"); code != http.StatusFound || loc != connectPath {
		t.Fatalf("http Startseite: %d %q", code, loc)
	}
	for _, p := range []string{connectPath, connectCertPath, "/static/verbinden.css"} {
		if code, body, _ := get("http://" + addr + p); code != 200 || body != "http" {
			t.Fatalf("%s über http: %d %q", p, code, body)
		}
	}
	// hinter Reverse-Proxy nie umleiten
	l.TrustProxy = true
	if code, body, _ := get("http://" + addr + "/"); code != 200 || body != "http" {
		t.Fatalf("Proxy: %d %q", code, body)
	}
	l.TrustProxy = false

	// Zertifikat zur Laufzeit wechseln: neue Verbindungen bekommen das neue
	certPEM, keyPEM, _ := createSelfSigned([]string{"127.0.0.1"}, time.Now())
	if err := m.SetCustom(certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
	conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	got := fingerprint(conn.ConnectionState().PeerCertificates[0])
	conn.Close()
	if _, info, _ := m.Status(); got != info.Fingerprint {
		t.Error("nach dem Wechsel wird noch das alte Zertifikat ausgeliefert")
	}

	// HTTPS aus: nur noch http://, ohne Umleitung
	if err := m.SetMode(TLSOff); err != nil {
		t.Fatal(err)
	}
	if code, body, _ := get("http://" + addr + "/"); code != 200 || body != "http" {
		t.Fatalf("aus: %d %q", code, body)
	}

	// Portwechsel mit TLS und sauberes Herunterfahren
	if err := m.SetMode(TLSSelf); err != nil {
		t.Fatal(err)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	newAddr := ln.Addr().String()
	ln.Close()
	if err := l.Rebind(newAddr); err != nil {
		t.Fatal(err)
	}
	remote = false
	if code, body, _ := get("https://" + newAddr + "/"); code != 200 || body != "https" {
		t.Fatalf("nach Portwechsel: %d %q", code, body)
	}
	time.Sleep(2500 * time.Millisecond) // alter Port wird verzögert geschlossen
	if _, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		t.Error("alter Port ist noch offen")
	}
	select {
	case err := <-l.errc:
		t.Fatalf("Portwechsel meldet Fehler: %v", err)
	default:
	}
}

// Ein Client, der nach dem Verbinden nichts sendet, blockiert andere nicht.
func TestSplitSlowClient(t *testing.T) {
	m := newTestTLS(t)
	m.SetMode(TLSSelf)
	l := NewListener(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }), quietLog())
	l.TLS = m
	if err := l.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	idle, err := net.Dial("tcp", l.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + l.Addr() + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}
