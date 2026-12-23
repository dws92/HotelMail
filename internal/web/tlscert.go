package web

import (
	"bytes"
	"crypto"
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
//   - "self":   HotelMail erzeugt einmalig eine eigene, eingeschränkte
//     Zertifizierungsstelle („HotelMail-Stammzertifikat“) und stellt damit das
//     Zertifikat für den Rechnernamen und seine IP-Adressen aus (Standard). Wer das
//     Stammzertifikat einmal auf seinem Gerät installiert (Seite /verbinden), sieht
//     nie wieder eine Warnung – auch nicht, wenn sich IP-Adressen ändern oder das
//     Serverzertifikat erneuert wird. Das Stammzertifikat darf nur Namen im
//     eigenen Netz bestätigen (Rechnername, .local, private IP-Adressen) – mit dem
//     Schlüssel lassen sich keine Zertifikate für fremde Webseiten ausstellen.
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
	caCertFile     = "stamm-zertifikat.pem"
	caKeyFile      = "stamm-schluessel.pem"
	learnedFile    = "weitere-namen.txt"
	maxLearned     = 20
	customCertFile = "eigenes-zertifikat.pem"
	customKeyFile  = "eigener-schluessel.pem"

	selfValidity = 825 * 24 * time.Hour // Höchstdauer, die Apple-Geräte akzeptieren
	caValidity   = 20 * 365 * 24 * time.Hour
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
	// nur bei "self": das Stammzertifikat, das die Geräte installieren
	CAFingerprint string `json:"caFingerprint,omitempty"`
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
	ca                 *x509.Certificate // nur bei "self"
	learned            []string          // Namen, unter denen Geräte HotelMail aufrufen (z. B. IP der NAS bei Docker)
	caPEM              []byte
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
	if b, err := os.ReadFile(filepath.Join(m.dir, learnedFile)); err == nil {
		for _, n := range strings.Fields(string(b)) {
			if len(m.learned) < maxLearned && !slices.Contains(m.learned, n) {
				m.learned = append(m.learned, n)
			}
		}
	}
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

// CertPEM liefert das Zertifikat zum Installieren auf den Geräten (öffentlich, ohne
// Schlüssel): bei "self" das Stammzertifikat, sonst das aktive Zertifikat.
func (m *TLSManager) CertPEM() []byte {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.caPEM != nil {
		return slices.Clone(m.caPEM)
	}
	return slices.Clone(m.certPEM)
}

// Learn merkt sich einen Namen bzw. eine IP-Adresse, unter der HotelMail aufgerufen
// wird (Host der Seite /verbinden, Servername beim Verbindungsaufbau). Liegt sie im
// eigenen Netz und fehlt im Zertifikat, wird es sofort erneuert. Nötig z. B. bei
// Docker: im Container ist die Adresse der NAS unbekannt.
func (m *TLSManager) Learn(host string) {
	if m == nil || !m.SelfSigned() {
		return
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	m.mu.RLock()
	if m.cert == nil || m.ca == nil {
		m.mu.RUnlock()
		return
	}
	ca, leaf := m.ca, m.cert.Leaf
	known := slices.Contains(m.learned, host) || slices.Contains(certNames(leaf), host)
	n := len(m.learned)
	m.mu.RUnlock()
	if host == "" || known || n >= maxLearned || !permittedBy(ca, host) {
		return
	}
	m.renewMu.Lock()
	defer m.renewMu.Unlock()
	m.mu.Lock()
	m.learned = append(m.learned, host)
	list := strings.Join(m.learned, "\n") + "\n"
	m.mu.Unlock()
	if err := writeAtomic(filepath.Join(m.dir, learnedFile), []byte(list)); err != nil {
		m.log.Warn("weitere Namen für das HTTPS-Zertifikat nicht gespeichert", "err", err)
	}
	m.log.Info("HTTPS-Zertifikat um Namen ergänzt", "name", host)
	if err := m.SetMode(TLSSelf); err != nil {
		m.log.Error("HTTPS-Zertifikat konnte nicht erneuert werden", "err", err)
	}
}

// names: Namen dieses Rechners plus die gelernten.
func (m *TLSManager) names() []string {
	out := m.hostNames()
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, n := range m.learned {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// CADER: das Stammzertifikat (DER) für die Seite /verbinden; nil, wenn HotelMail
// nicht das eigene Zertifikat verwendet.
func (m *TLSManager) CADER() (der []byte, fingerprintSHA256 string) {
	if m == nil {
		return nil, ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.cert == nil || !m.selfSigned || m.ca == nil {
		return nil, ""
	}
	return slices.Clone(m.ca.Raw), fingerprint(m.ca)
}

// SetMode schaltet die Betriebsart um und lädt bzw. erzeugt das Zertifikat.
// Schlägt das fehl, bleibt die bisherige Einstellung aktiv.
func (m *TLSManager) SetMode(mode string) error {
	var (
		cert    *tls.Certificate
		certPEM []byte
		self    bool
		ca      *x509.Certificate
		caPEM   []byte
		err     error
	)
	switch mode {
	case TLSOff:
	case TLSSelf:
		cert, certPEM, ca, caPEM, err = m.loadOrCreateSelf()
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
	m.ca, m.caPEM = ca, caPEM
	m.info = CertInfo{}
	if cert != nil {
		m.info = describe(cert.Leaf, self)
		if ca != nil {
			m.info.CAFingerprint = fingerprint(ca)
		}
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
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			m.renewIfNeeded()
			if hello.ServerName != "" {
				m.Learn(hello.ServerName)
			}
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
	leaf, ca := m.cert.Leaf, m.ca
	m.mu.RUnlock()
	if !m.needsRenewal(leaf, ca) {
		return
	}
	if err := m.SetMode(TLSSelf); err != nil {
		m.log.Error("HTTPS-Zertifikat konnte nicht erneuert werden", "err", err)
	}
}

func (m *TLSManager) needsRenewal(leaf, ca *x509.Certificate) bool {
	if m.now().Add(renewBefore).After(leaf.NotAfter) {
		return true
	}
	// noch das alte, selbst signierte Zertifikat (vor dem Stammzertifikat) bzw. von
	// einem anderen Stammzertifikat ausgestellt
	if ca == nil || leaf.CheckSignatureFrom(ca) != nil {
		return true
	}
	have := certNames(leaf)
	for _, n := range m.names() {
		if permittedBy(ca, n) && !slices.Contains(have, n) {
			return true
		}
	}
	return false
}

// loadOrCreateCA lädt das Stammzertifikat oder erzeugt es beim ersten Mal.
func (m *TLSManager) loadOrCreateCA() (*x509.Certificate, crypto.Signer, []byte, error) {
	certFile, keyFile := filepath.Join(m.dir, caCertFile), filepath.Join(m.dir, caKeyFile)
	cert, certPEM, err := loadPair(certFile, keyFile, m.now())
	if err == nil && cert.Leaf.IsCA {
		if key, ok := cert.PrivateKey.(crypto.Signer); ok {
			return cert.Leaf, key, certPEM, nil
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		m.log.Warn("HotelMail-Stammzertifikat unbrauchbar – erzeuge neu (Geräte müssen es neu installieren)", "err", err)
	}
	certPEM, keyPEM, err := createCA(m.hostNames(), m.now())
	if err != nil {
		return nil, nil, nil, err
	}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return nil, nil, nil, err
	}
	if err := writeAtomic(keyFile, keyPEM); err != nil {
		return nil, nil, nil, err
	}
	if err := writeAtomic(certFile, certPEM); err != nil {
		return nil, nil, nil, err
	}
	cert, err = parsePair(certPEM, keyPEM, m.now())
	if err != nil {
		return nil, nil, nil, err
	}
	m.log.Info("HotelMail-Stammzertifikat erzeugt", "fingerabdruck", fingerprint(cert.Leaf))
	return cert.Leaf, cert.PrivateKey.(crypto.Signer), certPEM, nil
}

func (m *TLSManager) loadOrCreateSelf() (*tls.Certificate, []byte, *x509.Certificate, []byte, error) {
	ca, caKey, caPEM, err := m.loadOrCreateCA()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	certFile, keyFile := filepath.Join(m.dir, selfCertFile), filepath.Join(m.dir, selfKeyFile)
	cert, certPEM, err := loadPair(certFile, keyFile, m.now())
	var keep []string
	if err == nil {
		if !m.needsRenewal(cert.Leaf, ca) {
			return cert, certPEM, ca, caPEM, nil
		}
		keep = certNames(cert.Leaf) // bisherige Namen behalten, damit nichts wegbricht
	} else if !errors.Is(err, os.ErrNotExist) {
		m.log.Warn("HTTPS-Zertifikat unbrauchbar – erzeuge neu", "err", err)
	}
	var names, skipped []string
	for _, n := range append(m.names(), keep...) {
		switch {
		case slices.Contains(names, n):
		case permittedBy(ca, n):
			names = append(names, n)
		default:
			skipped = append(skipped, n)
		}
	}
	if len(skipped) > 0 {
		m.log.Info("Namen außerhalb des eigenen Netzes nicht ins HTTPS-Zertifikat übernommen", "namen", strings.Join(skipped, ", "))
	}
	certPEM, keyPEM, err := createLeaf(names, ca, caKey, m.now())
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if err := writeAtomic(keyFile, keyPEM); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := writeAtomic(certFile, certPEM); err != nil {
		return nil, nil, nil, nil, err
	}
	cert, err = parsePair(certPEM, keyPEM, m.now())
	if err != nil {
		return nil, nil, nil, nil, err
	}
	m.log.Info("HTTPS-Zertifikat erzeugt", "namen", strings.Join(names, ", "), "stammzertifikat", fingerprint(ca))
	return cert, certPEM, ca, caPEM, nil
}

// Netze, für die das Stammzertifikat Zertifikate ausstellen darf.
var (
	caDomains = []string{"localhost", "local", "lan", "home.arpa", "internal", "intern", "fritz.box"}
	caRanges  = []string{"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10",
		"::1/128", "fc00::/7", "fe80::/10"}
)

// createCA: Stammzertifikat mit Namenseinschränkung (RFC 5280 „Name Constraints“).
// Erlaubt sind nur die Namen dieses Rechners, typische Netz-Endungen (.local …)
// und private IP-Adressen. Browser und Betriebssysteme lehnen alles andere ab.
func createCA(hostNames []string, now time.Time) (certPEM, keyPEM []byte, err error) {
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
		SerialNumber:                serial,
		Subject:                     pkix.Name{CommonName: "HotelMail " + host, Organization: []string{"HotelMail (nur für das eigene Netz)"}},
		NotBefore:                   now.Add(-time.Hour),
		NotAfter:                    now.Add(caValidity),
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid:       true,
		IsCA:                        true,
		MaxPathLenZero:              true, // keine weiteren Zwischenstellen
		PermittedDNSDomainsCritical: true,
	}
	doms := slices.Clone(caDomains)
	for _, n := range hostNames {
		if net.ParseIP(n) != nil {
			continue
		}
		n = strings.ToLower(strings.TrimSuffix(n, "."))
		if !slices.Contains(doms, n) && !permittedDomain(doms, n) {
			doms = append(doms, n)
		}
		// Domäne des Rechners (rezeption.hotel.intern → hotel.intern)
		if _, d, ok := strings.Cut(n, "."); ok && strings.Contains(d, ".") && !permittedDomain(doms, d) {
			doms = append(doms, d)
		}
	}
	tpl.PermittedDNSDomains = doms
	for _, c := range caRanges {
		_, n, _ := net.ParseCIDR(c)
		tpl.PermittedIPRanges = append(tpl.PermittedIPRanges, n)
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

func permittedDomain(doms []string, n string) bool {
	for _, d := range doms {
		if n == d || strings.HasSuffix(n, "."+d) {
			return true
		}
	}
	return false
}

// permittedBy: darf das Stammzertifikat diesen Namen bzw. diese IP-Adresse bestätigen?
func permittedBy(ca *x509.Certificate, n string) bool {
	if ca == nil {
		return false
	}
	if ip := net.ParseIP(n); ip != nil {
		for _, r := range ca.PermittedIPRanges {
			if r.Contains(ip) {
				return true
			}
		}
		return false
	}
	return permittedDomain(ca.PermittedDNSDomains, strings.ToLower(n))
}

// createLeaf: Serverzertifikat, ausgestellt vom Stammzertifikat. Die PEM-Datei
// enthält beide Zertifikate (Kette), damit Browser sie vollständig bekommen.
func createLeaf(names []string, ca *x509.Certificate, caKey crypto.Signer, now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, nil, err
	}
	cn := "localhost"
	if len(names) > 0 {
		cn = names[0]
	}
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "HotelMail " + cn},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(selfValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, err
	}
	kder, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	certPEM = append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})...)
	return certPEM, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder}), nil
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
