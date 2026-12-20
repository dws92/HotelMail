package ai

import "regexp"

// Schwärzen von Kontaktdaten, bevor Text an einen Cloud-Anbieter geht. Namen
// bleiben (für die Anrede), Adressen, Telefonnummern, IBAN und Kartennummern
// braucht das Modell für einen Antwortvorschlag nicht.
var (
	redEmail = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	redIBAN  = regexp.MustCompile(`\b[A-Z]{2}\d{2}(?: ?[A-Z0-9]{4}){3,7}(?: ?[A-Z0-9]{1,4})?\b`)
	redCard  = regexp.MustCompile(`\b(?:\d[ -]?){12,18}\d\b`)
	// Telefon: beginnt mit + oder 0, mindestens 7 Ziffern (Daten wie 31.12.2026 bleiben)
	redPhone = regexp.MustCompile(`(?:\+|\b0)\d[\d \-/()]{5,}\d`)
)

// Redact ersetzt Kontaktdaten durch Platzhalter.
func Redact(s string) string {
	s = redEmail.ReplaceAllString(s, "[E-Mail]")
	s = redIBAN.ReplaceAllString(s, "[IBAN]")
	s = redCard.ReplaceAllString(s, "[Nummer]")
	s = redPhone.ReplaceAllStringFunc(s, func(m string) string {
		n := 0
		for _, r := range m {
			if r >= '0' && r <= '9' {
				n++
			}
		}
		if n < 7 {
			return m
		}
		return "[Telefon]"
	})
	return s
}
