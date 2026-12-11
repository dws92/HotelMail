package web

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// HTTPS direkt in HotelMail – ohne vorgeschalteten Webserver.
//
//   - "self":   HotelMail erzeugt selbst ein Zertifikat für den Rechnernamen und
//     seine IP-Adressen (Standard). Der Browser warnt einmalig; wer das Zertifikat
//     auf den Arbeitsplätzen als vertrauenswürdig hinterlegt, sieht keine Warnung.
//   - "custom": ein eigenes Zertifikat (z. B. für mail.hotel.de), hochgeladen in
//     den Einstellungen oder per HM_TLS_CERT/HM_TLS_KEY als Datei vorgegeben.
//   - "off":    nur http:// (z. B. hinter nginx/Plesk, die HTTPS übernehmen).
//
// HTTPS und http:// laufen auf demselben Port: Aufrufe über http:// von anderen
// Rechnern werden auf https:// umgeleitet, am Rechner selbst (127.0.0.1) bleibt
// http:// ohne Zertifikatswarnung möglich.
const (
	TLSSelf   = "self"
	TLSCustom = "custom"
	TLSOff    = "off"

	SettingTLSMode = "tls_mode"

	selfCertFile   = "selbst-zertifikat.pem"
	selfKeyFile    = "selbst-schluessel.pem"
	customCertFile = "eigenes-zertifikat.pem"
	customKeyFile  = "eigener-schluessel.pem"

	selfValidity = 825 * 24 * time.Hour // Höchstdauer, die Apple-Geräte akzeptieren
	renewBefore  = 30 * 24 * time.Hour
)

// CertInfo beschreibt das aktive Zertifikat für die Oberfläche.
type CertInfo struct {
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	Names       []string  `json:"names"`
	NotAfter    time.Time `json:"notAfter"`
	Fingerprint string    `json:"fingerprint"` // SHA-256, wie Browser ihn anzeigen
	SelfSigned  bool      `json:"selfSigned"`
}

// TLSManager hält das aktive Zertifikat; es lässt sich zur Laufzeit wechseln.
type TLSManager struct {
	dir string
	log *slog.Logger

	// HM_TLS / HM_TLS_CERT / HM_TLS_KEY: Einstellung fest vorgegeben
	Locked             bool
	envCert, envKey    string
	hostNames          func() []string // für Tests austauschbar
	now                func() time.Time
	mu                 sync.RWMutex
	mode               string
	cert               *tls.Certificate
	certPEM            []byte
	info               CertInfo
	selfSigned         bool
	lastErr            string
	renewMu            sync.Mutex
	lastRenewCheck     time.Time
	renewCheckInterval time.Duration
}

// NewTLSManager legt die Zertifikate unter <dataDir>/tls ab. envMode, envCert und
// envKey kommen aus HM_TLS, HM_TLS_CERT und HM_TLS_KEY (leer = nicht gesetzt).
func NewTLSManager(dataDir, envMode, envCert, envKey string, log *slog.Logger) (*TLSManager, error) {
	m := &TLSManager{dir: filepath.Join(dataDir, "tls"), log: log, envCert: envCert, envKey: envKey,
		hostNames: localNames, now: time.Now, renewCheckInterval: time.Hour}
	switch {
	case envCert != "" || envKey != "":
		if envCert == "" || envKey == "" {
			return nil, errors.New("HM_TLS_CERT und HM_TLS_KEY müssen beide gesetzt sein")
		}
		m.Locked = true
		envMode = TLSCustom
	case envMode != "":
		m.Locked = true
		if envMode == "0" || envMode == "false" {
			envMode = TLSOff
		}
		if envMode != TLSSelf && envMode != TLSOff {
			return nil, fmt.Errorf("HM_TLS=%q: erlaubt sind self oder off (eigenes Zertifikat über HM_TLS_CERT/HM_TLS_KEY)", envMode)
		}
	}
	if m.Locked {
		if err := m.SetMode(envMode); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// Mode liefert die aktive Betriebsart.
func (m *TLSManager) Mode() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.mode
}

// Enabled meldet, ob HTTPS angeboten wird.
func (m *TLSManager) Enabled() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cert != nil
}

// SelfSigned meldet, ob das aktive Zertifikat von HotelMail selbst stammt
// (dann kein HSTS: ein späterer Zertifikatswechsel würde sonst aussperren).
func (m *TLSManager) SelfSigned() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cert != nil && m.selfSigned
}

// Status für die Oberfläche.
func (m *TLSManager) Status() (mode string, info *CertInfo, lastErr string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.cert != nil {
		i := m.info
		info = &i
	}
	return m.mode, info, m.lastErr
}

// CertPEM liefert das aktive Zertifikat (öffentlich, ohne Schlüssel) zum Herunterladen.
func (m *TLSManager) CertPEM() []byte {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.certPEM)
}

// SetMode schaltet die Betriebsart um und lädt bzw. erzeugt das Zertifikat.
// Schlägt das fehl, bleibt die bisherige Einstellung aktiv.
func (m *TLSManager) SetMode(mode string) error {
	var (
		cert    *tls.Certificate
		certPEM []byte
		self    bool
		err     error
	)
	switch mode {
	case TLSOff:
	case TLSSelf:
		cert, certPEM, err = m.loadOrCreateSelf()
		self = true
	case TLSCustom:
		certFile, keyFile := m.envCert, m.envKey
		if certFile == "" {
			certFile, keyFile = filepath.Join(m.dir, customCertFile), filepath.Join(m.dir, customKeyFile)
		}
		cert, certPEM, err = loadPair(certFile, keyFile, m.now())
		if errors.Is(err, os.ErrNotExist) {
			err = errors.New("es ist noch kein eigenes Zertifikat hinterlegt")
		}
	default:
		return fmt.Errorf("unbekannte HTTPS-Einstellung %q", mode)
	}
	if err != nil {
		m.mu.Lock()
		m.lastErr = err.Error()
		m.mu.Unlock()
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mode, m.cert, m.certPEM, m.selfSigned, m.lastErr = mode, cert, certPEM, self, ""
	m.info = CertInfo{}
	if cert != nil {
		m.info = describe(cert.Leaf, self)
	}
	return nil
}

// SetCustom prüft ein hochgeladenes Zertifikat samt Schlüssel, speichert beides
// und schaltet darauf um.
func (m *TLSManager) SetCustom(certPEM, keyPEM []byte) error {
	if m.Locked {
		return errors.New("die HTTPS-Einstellung ist über Umgebungsvariablen fest vorgegeben")
	}
	if _, err := parsePair(certPEM, keyPEM, m.now()); err != nil {
		return err
	}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(m.dir, customKeyFile), keyPEM); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(m.dir, customCertFile), certPEM); err != nil {
		return err
	}
	return m.SetMode(TLSCustom)
}

// Config liefert die TLS-Konfiguration; das Zertifikat wird bei jeder Verbindung
// frisch geholt, damit ein Wechsel ohne Neustart greift.
func (m *TLSManager) Config() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"http/1.1"},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			m.renewIfNeeded()
			m.mu.RLock()
			defer m.mu.RUnlock()
			if m.cert == nil {
				return nil, errors.New("HTTPS ist ausgeschaltet")
			}
			return m.cert, nil
		},
	}
}

// renewIfNeeded erneuert das selbst erzeugte Zertifikat kurz vor Ablauf oder
// wenn der Rechner neue Namen/IP-Adressen hat (höchstens einmal pro Stunde prüfen).
func (m *TLSManager) renewIfNeeded() {
	if !m.SelfSigned() {
		return
	}
	m.renewMu.Lock()
	defer m.renewMu.Unlock()
	if m.now().Sub(m.lastRenewCheck) < m.renewCheckInterval {
		return
	}
	m.lastRenewCheck = m.now()
	m.mu.RLock()
	leaf := m.cert.Leaf
	m.mu.RUnlock()
	if !m.needsRenewal(leaf) {
		return
	}
	if err := m.SetMode(TLSSelf); err != nil {
		m.log.Error("HTTPS-Zertifikat konnte nicht erneuert werden", "err", err)
	}
}

func (m *TLSManager) needsRenewal(leaf *x509.Certificate) bool {
	if m.now().Add(renewBefore).After(leaf.NotAfter) {
		return true
	}
	have := certNames(leaf)
	for _, n := range m.hostNames() {
		if !slices.Contains(have, n) {
			return true
		}
	}
	return false
}

func (m *TLSManager) loadOrCreateSelf() (*tls.Certificate, []byte, error) {
	certFile, keyFile := filepath.Join(m.dir, selfCertFile), filepath.Join(m.dir, selfKeyFile)
	cert, certPEM, err := loadPair(certFile, keyFile, m.now())
	var keep []string
	if err == nil {
		if !m.needsRenewal(cert.Leaf) {
			return cert, certPEM, nil
		}
		keep = certNames(cert.Leaf) // bisherige Namen behalten, damit nichts wegbricht
	} else if !errors.Is(err, os.ErrNotExist) {
		m.log.Warn("selbst erzeugtes HTTPS-Zertifikat unbrauchbar – erzeuge neu", "err", err)
	}
	names := m.hostNames()
	for _, n := range keep {
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	certPEM, keyPEM, err := createSelfSigned(names, m.now())
	if err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return nil, nil, err
	}
	if err := writeAtomic(keyFile, keyPEM); err != nil {
		return nil, nil, err
	}
	if err := writeAtomic(certFile, certPEM); err != nil {
		return nil, nil, err
	}
	cert, err = parsePair(certPEM, keyPEM, m.now())
	if err != nil {
		return nil, nil, err
	}
	m.log.Info("HTTPS-Zertifikat erzeugt", "namen", strings.Join(names, ", "), "fingerabdruck", fingerprint(cert.Leaf))
	return cert, certPEM, nil
}

func createSelfSigned(names []string, now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, nil, err
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "localhost"
	}
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "HotelMail " + host, Organization: []string{"HotelMail (selbst erzeugt)"}},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(selfValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		// kein CA-Zertifikat: wer es als vertrauenswürdig hinterlegt, vertraut damit
		// nur diesem Server – mit dem Schlüssel lassen sich keine anderen
		// Zertifikate ausstellen.
		BasicConstraintsValid: true,
		IsCA:                  false,
	}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	kder, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder}), nil
}

func loadPair(certFile, keyFile string, now time.Time) (*tls.Certificate, []byte, error) {
	certPEM, err := os.ReadFile(certFile)
	if err != nil {
		return nil, nil, err
	}
	keyPEM, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, nil, err
	}
	cert, err := parsePair(certPEM, keyPEM, now)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", certFile, err)
	}
	return cert, certPEM, nil
}

// parsePair prüft, ob Zertifikat und Schlüssel zusammenpassen und gültig sind.
func parsePair(certPEM, keyPEM []byte, now time.Time) (*tls.Certificate, error) {
	if !bytes.Contains(certPEM, []byte("-----BEGIN CERTIFICATE-----")) {
		return nil, errors.New("das Zertifikat muss im PEM-Format vorliegen (beginnt mit -----BEGIN CERTIFICATE-----)")
	}
	if !bytes.Contains(keyPEM, []byte("PRIVATE KEY-----")) {
		return nil, errors.New("der Schlüssel muss im PEM-Format vorliegen (beginnt mit -----BEGIN … PRIVATE KEY-----)")
	}
	if bytes.Contains(keyPEM, []byte("ENCRYPTED")) {
		return nil, errors.New("der Schlüssel ist mit einem Passwort geschützt – bitte ohne Passwort exportieren")
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("Zertifikat und Schlüssel passen nicht zusammen oder sind beschädigt: %w", err)
	}
	if cert.Leaf == nil {
		if cert.Leaf, err = x509.ParseCertificate(cert.Certificate[0]); err != nil {
			return nil, err
		}
	}
	if now.After(cert.Leaf.NotAfter) {
		return nil, fmt.Errorf("das Zertifikat ist am %s abgelaufen", cert.Leaf.NotAfter.Local().Format("02.01.2006"))
	}
	if now.Before(cert.Leaf.NotBefore) {
		return nil, fmt.Errorf("das Zertifikat gilt erst ab %s", cert.Leaf.NotBefore.Local().Format("02.01.2006"))
	}
	return &cert, nil
}

func describe(leaf *x509.Certificate, self bool) CertInfo {
	return CertInfo{
		Subject:     leaf.Subject.CommonName,
		Issuer:      leaf.Issuer.CommonName,
		Names:       certNames(leaf),
		NotAfter:    leaf.NotAfter,
		Fingerprint: fingerprint(leaf),
		SelfSigned:  self,
	}
}

func certNames(leaf *x509.Certificate) []string {
	names := slices.Clone(leaf.DNSNames)
	for _, ip := range leaf.IPAddresses {
		names = append(names, ip.String())
	}
	return names
}

func fingerprint(leaf *x509.Certificate) string {
	sum := sha256.Sum256(leaf.Raw)
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	parts := make([]string, 0, len(h)/2)
	for i := 0; i < len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	return strings.Join(parts, ":")
}

// localNames: Rechnername, localhost und alle IP-Adressen dieses Rechners.
func localNames() []string {
	names := []string{"localhost", "127.0.0.1", "::1"}
	if h, err := os.Hostname(); err == nil && h != "" {
		h = strings.ToLower(h)
		names = append(names, h)
		if short, _, ok := strings.Cut(h, "."); ok && short != "" {
			names = append(names, short)
		}
	}
	for _, ip := range LocalIPs() {
		names = append(names, ip)
	}
	out := names[:0]
	for _, n := range names {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// LocalIPs liefert die Netzwerkadressen dieses Rechners (ohne Loopback und
// Link-Local), unter denen Kollegen HotelMail erreichen können.
func LocalIPs() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() || n.IP.IsMulticast() {
			continue
		}
		out = append(out, n.IP.String())
	}
	// IPv4 zuerst – die tippt man eher ab
	slices.SortStableFunc(out, func(a, b string) int {
		return boolInt(strings.Contains(a, ":")) - boolInt(strings.Contains(b, ":"))
	})
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".neu"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
