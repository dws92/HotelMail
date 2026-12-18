// Package auth: Passwort-Hashing (Argon2id), Sitzungen und Login-Bremse.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Parameter nach OWASP-Empfehlung (m=19 MiB, t=2, p=1): sicher und trotzdem
// sparsam genug für kleine Server.
const (
	argonTime    = 2
	argonMemory  = 19 * 1024
	argonThreads = 1
	argonKeyLen  = 32
	saltLen      = 16
	MinPassword  = 10
)

func HashPassword(pw string) (string, error) {
	if len(pw) < MinPassword {
		return "", fmt.Errorf("Passwort muss mindestens %d Zeichen haben", MinPassword)
	}
	return hash(pw)
}

func hash(pw string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	h := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(h)), nil
}

func VerifyPassword(pw, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("unbekanntes Hash-Format")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("unbekannte Argon2-Version")
	}
	var m uint32
	var t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, err
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// PIN für die Anmeldung im Hotelnetz: nur Ziffern, 6 bis 12 Stellen.
const (
	MinPIN = 6
	MaxPIN = 12
)

// CheckPIN lehnt zu kurze und leicht zu erratende PINs ab (gleiche Ziffern,
// auf- oder absteigende Folgen, sich wiederholende Muster wie 121212 oder 123123).
func CheckPIN(pin string) error {
	if len(pin) < MinPIN || len(pin) > MaxPIN {
		return fmt.Errorf("Die PIN muss %d bis %d Ziffern haben.", MinPIN, MaxPIN)
	}
	for _, c := range pin {
		if c < '0' || c > '9' {
			return errors.New("Die PIN darf nur aus Ziffern bestehen.")
		}
	}
	up, down := true, true
	for i := 1; i < len(pin); i++ {
		d := int(pin[i]) - int(pin[i-1])
		up = up && d == 1
		down = down && d == -1
	}
	if up || down {
		return errors.New("Die PIN ist zu einfach (Zahlenfolge wie 123456).")
	}
	for period := 1; period <= len(pin)/2; period++ {
		if len(pin)%period != 0 {
			continue
		}
		if strings.Repeat(pin[:period], len(pin)/period) == pin {
			return errors.New("Die PIN ist zu einfach (sich wiederholende Ziffern wie 111111 oder 121212).")
		}
	}
	return nil
}

// HashPIN prüft die PIN mit CheckPIN und speichert sie wie ein Passwort (Argon2id).
func HashPIN(pin string) (string, error) {
	if err := CheckPIN(pin); err != nil {
		return "", err
	}
	return hash(pin)
}

// dummyHash wird bei unbekannten Benutzernamen geprüft, damit die Antwortzeit
// nicht verrät, ob ein Benutzer existiert.
var dummyHash, _ = hash("dummy-password-for-timing")

func BurnTime(pw string) { _, _ = VerifyPassword(pw, dummyHash) }
