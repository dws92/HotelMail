// hotelmail-sign erzeugt den Signaturschlüssel für Updates und unterschreibt Releases.
//
//	hotelmail-sign keygen          neues Schlüsselpaar (einmalig, siehe docs/UPDATES.md)
//	hotelmail-sign sign SHA256SUMS unterschreibt die Datei (Schlüssel aus HOTELMAIL_SIGNING_KEY)
//	hotelmail-sign verify SHA256SUMS  prüft SHA256SUMS.sig gegen die eingebauten Schlüssel
package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"

	"hotelmail/internal/update"
)

func main() {
	if len(os.Args) < 2 {
		keygen(true) // Doppelklick unter Windows
		return
	}
	switch os.Args[1] {
	case "keygen":
		keygen(false)
	case "sign":
		if len(os.Args) != 3 {
			fail("Verwendung: hotelmail-sign sign <SHA256SUMS>")
		}
		key := os.Getenv("HOTELMAIL_SIGNING_KEY")
		if key == "" {
			fail("HOTELMAIL_SIGNING_KEY ist nicht gesetzt – im GitHub-Repository unter Settings → Secrets and variables → Actions anlegen (siehe docs/UPDATES.md)")
		}
		sums, err := os.ReadFile(os.Args[2])
		check(err)
		if _, _, err := update.ParseSums(sums); err != nil {
			fail(err.Error())
		}
		sig, err := update.Sign(key, sums)
		check(err)
		check(os.WriteFile(os.Args[2]+".sig", sig, 0o644))
		pub, _ := update.PublicKey(key)
		fmt.Println("signiert mit Schlüssel", pub)
	case "verify":
		if len(os.Args) != 3 {
			fail("Verwendung: hotelmail-sign verify <SHA256SUMS>")
		}
		sums, err := os.ReadFile(os.Args[2])
		check(err)
		sig, err := os.ReadFile(os.Args[2] + ".sig")
		check(err)
		check(update.Verify(sums, sig))
		fmt.Println("Signatur gültig")
	default:
		fail("Befehle: keygen, sign, verify")
	}
}

func keygen(wait bool) {
	priv, pub, err := update.GenerateKey()
	check(err)
	dir, _ := os.Getwd()
	privFile := filepath.Join(dir, "hotelmail-signatur-PRIVAT.txt")
	text := "HotelMail – privater Signaturschlüssel für Updates\n" +
		"==================================================\n\n" +
		"Diesen Wert im GitHub-Repository eintragen:\n" +
		"  Settings → Secrets and variables → Actions → New repository secret\n" +
		"  Name:  HOTELMAIL_SIGNING_KEY\n" +
		"  Wert:  " + priv + "\n\n" +
		"Öffentlicher Schlüssel (kommt in den Quellcode, internal/update/keys.go):\n" +
		"  " + pub + "\n\n" +
		"GEHEIM HALTEN: Wer diesen privaten Schlüssel hat, kann Updates für alle Server ausliefern.\n" +
		"Sicher aufbewahren (Passwort-Manager) und diese Datei danach löschen.\n" +
		"Geht der Schlüssel verloren, müssen alle Server einmal von Hand aktualisiert werden.\n"
	f, err := os.OpenFile(privFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		fail("Datei existiert schon oder ist nicht beschreibbar: " + privFile + " – nichts überschrieben.")
	}
	_, err = f.WriteString(text)
	check(err)
	check(f.Close())
	fmt.Println("Neues Schlüsselpaar erzeugt.")
	fmt.Println()
	fmt.Println("Privater Schlüssel (GEHEIM) steht in:", privFile)
	fmt.Println()
	fmt.Println("Öffentlicher Schlüssel (darf jeder sehen):")
	fmt.Println("  " + pub)
	if wait {
		fmt.Println("\nEnter drücken zum Beenden …")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
}

func check(err error) {
	if err != nil {
		fail(err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "Fehler:", msg)
	os.Exit(1)
}
