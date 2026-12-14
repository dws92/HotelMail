// Package secret verschlüsselt gespeicherte Zugangsdaten (IMAP/SMTP-Passwörter)
// mit AES-256-GCM. Der Schlüssel liegt NICHT in der Datenbank, sondern in einer
// eigenen Datei (Rechte 0600) oder in einer Umgebungsvariable.
package secret

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
)

const KeySize = 32

type Box struct {
	aead cipher.AEAD
	key  []byte
}

// GenerateKey erzeugt einen neuen zufälligen Schlüssel (base64).
func GenerateKey() string {
	k := make([]byte, KeySize)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(k)
}

// WriteKeyFile legt eine neue Schlüsseldatei an. Eine bestehende wird nie überschrieben.
func WriteKeyFile(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(GenerateKey() + "\n")
	return err
}

// Load liest den Schlüssel aus der Umgebungsvariable (falls gesetzt) oder der Datei.
func Load(envValue, path string) (*Box, error) {
	raw := strings.TrimSpace(envValue)
	if raw == "" {
		st, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("Schlüsseldatei %s nicht gefunden (zuerst 'hotelmail init' ausführen): %w", path, err)
		}
		if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 { // Windows kennt keine Unix-Rechte
			return nil, fmt.Errorf("Schlüsseldatei %s ist für andere lesbar (Rechte %o) – bitte 'chmod 600' setzen", path, st.Mode().Perm())
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		raw = strings.TrimSpace(string(b))
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) != KeySize {
		return nil, errors.New("ungültiger Schlüssel: erwartet 32 Byte, base64-kodiert")
	}
	return New(key)
}

func New(key []byte) (*Box, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead, key: bytes.Clone(key)}, nil
}

// Derive liefert einen eigenen Schlüssel für einen Zweck (HKDF-SHA256), z. B.
// für das Mail-Archiv. So wird der Hauptschlüssel nie direkt für Massendaten benutzt.
func (b *Box) Derive(purpose string) (*Box, error) {
	k, err := hkdf.Key(sha256.New, b.key, nil, "hotelmail "+purpose, KeySize)
	if err != nil {
		return nil, err
	}
	return New(k)
}

// SealBytes verschlüsselt Binärdaten; aad wird mit geprüft, aber nicht gespeichert.
func (b *Box) SealBytes(plain, aad []byte) []byte {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	return b.aead.Seal(nonce, nonce, plain, aad)
}

func (b *Box) OpenBytes(sealed, aad []byte) ([]byte, error) {
	ns := b.aead.NonceSize()
	if len(sealed) < ns {
		return nil, errors.New("verschlüsselte Daten zu kurz")
	}
	plain, err := b.aead.Open(nil, sealed[:ns], sealed[ns:], aad)
	if err != nil {
		return nil, errors.New("Entschlüsselung fehlgeschlagen (falscher Schlüssel oder veränderte Datei)")
	}
	return plain, nil
}

// Seal verschlüsselt; das Ergebnis enthält die zufällige Nonce als Präfix.
func (b *Box) Seal(plain string) []byte {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	return b.aead.Seal(nonce, nonce, []byte(plain), nil)
}

func (b *Box) Open(sealed []byte) (string, error) {
	ns := b.aead.NonceSize()
	if len(sealed) < ns {
		return "", errors.New("verschlüsselte Daten zu kurz")
	}
	plain, err := b.aead.Open(nil, sealed[:ns], sealed[ns:], nil)
	if err != nil {
		return "", errors.New("Entschlüsselung fehlgeschlagen (falscher Schlüssel?)")
	}
	return string(plain), nil
}
