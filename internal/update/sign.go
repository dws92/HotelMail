// Package update hält HotelMail selbst aktuell: neue Versionen werden von den
// GitHub-Releases geholt, aber nur installiert, wenn sie mit dem privaten
// Signaturschlüssel des Projekts unterschrieben sind. Der passende öffentliche
// Schlüssel ist fest ins Programm eingebaut (keys.go).
//
// Ein Release enthält:
//
//	hotelmail_<os>_<arch>[.exe]   das Programm je Plattform
//	SHA256SUMS                    erste Zeile "hotelmail <version>", dann Prüfsummen
//	SHA256SUMS.sig                Ed25519-Signatur über SHA256SUMS (base64)
//
// Da die Version mit unterschrieben ist, kann niemand eine alte (signierte)
// Version mit bekannter Lücke als „neu“ ausgeben.
package update

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// sigContext trennt diese Signaturen von allen anderen Verwendungen des Schlüssels.
const sigContext = "hotelmail-release-v1\n"

var (
	ErrNoKeys       = errors.New("im Programm ist kein Signaturschlüssel hinterlegt – automatische Updates sind nicht eingerichtet")
	ErrBadSignature = errors.New("Signatur ungültig – Update wird nicht installiert")
)

// Verify prüft die Signatur von SHA256SUMS gegen die eingebauten Schlüssel.
func Verify(sums, sig []byte) error { return verifyWith(TrustedKeys, sums, sig) }

func verifyWith(keys []string, sums, sig []byte) error {
	if len(keys) == 0 {
		return ErrNoKeys
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(raw) != ed25519.SignatureSize {
		return ErrBadSignature
	}
	msg := append([]byte(sigContext), sums...)
	for _, k := range keys {
		pub, err := base64.StdEncoding.DecodeString(k)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			continue
		}
		if ed25519.Verify(ed25519.PublicKey(pub), msg, raw) {
			return nil
		}
	}
	return ErrBadSignature
}

// Sign erzeugt den Inhalt von SHA256SUMS.sig. privB64 ist der base64-kodierte
// 32-Byte-Seed aus GenerateKey.
func Sign(privB64 string, sums []byte) ([]byte, error) {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(privB64))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("privater Schlüssel ungültig (erwartet: 32 Byte, base64)")
	}
	sig := ed25519.Sign(ed25519.NewKeyFromSeed(seed), append([]byte(sigContext), sums...))
	return []byte(base64.StdEncoding.EncodeToString(sig) + "\n"), nil
}

// PublicKey liefert den öffentlichen Schlüssel zu einem privaten.
func PublicKey(privB64 string) (string, error) {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(privB64))
	if err != nil || len(seed) != ed25519.SeedSize {
		return "", errors.New("privater Schlüssel ungültig")
	}
	pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	return base64.StdEncoding.EncodeToString(pub), nil
}

// GenerateKey erzeugt ein neues Schlüsselpaar (privat, öffentlich), base64-kodiert.
func GenerateKey() (priv, pub string, err error) {
	p, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(k.Seed()), base64.StdEncoding.EncodeToString(p), nil
}

// ParseSums liest SHA256SUMS: Version aus der ersten Zeile, dann Datei → Prüfsumme.
func ParseSums(b []byte) (string, map[string][]byte, error) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	if !sc.Scan() {
		return "", nil, errors.New("SHA256SUMS ist leer")
	}
	head := strings.Fields(sc.Text())
	if len(head) != 2 || head[0] != "hotelmail" {
		return "", nil, errors.New("SHA256SUMS: erste Zeile muss „hotelmail <version>“ sein")
	}
	files := map[string][]byte{}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 {
			return "", nil, fmt.Errorf("SHA256SUMS: ungültige Zeile %q", line)
		}
		sum, err := hex.DecodeString(f[0])
		if err != nil || len(sum) != 32 {
			return "", nil, fmt.Errorf("SHA256SUMS: ungültige Prüfsumme für %s", f[1])
		}
		files[strings.TrimPrefix(f[1], "*")] = sum
	}
	return head[1], files, sc.Err()
}
