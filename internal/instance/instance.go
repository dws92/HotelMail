// Package instance verhindert, dass zwei HotelMail-Server dieselben Daten nutzen
// (z. B. Windows-Dienst und zusätzlich ein Doppelklick auf die exe).
package instance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrRunning: ein anderer HotelMail-Server nutzt diesen Datenordner bereits.
var ErrRunning = errors.New("HotelMail läuft bereits mit diesem Datenordner (anderes Fenster oder Windows-Dienst)")

// Lock sperrt den Datenordner für diesen Prozess, bis er endet oder unlock
// aufgerufen wird. Das Betriebssystem gibt die Sperre auch nach einem Absturz frei.
func Lock(dataDir string) (unlock func(), err error) {
	path := filepath.Join(dataDir, "hotelmail.lock")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("Sperrdatei: %w", err)
	}
	if err := lockFile(f); err != nil {
		f.Close()
		if errors.Is(err, errLocked) {
			return nil, ErrRunning
		}
		return nil, fmt.Errorf("Sperrdatei: %w", err)
	}
	_ = f.Truncate(0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	return func() { unlockFile(f); f.Close() }, nil
}

var errLocked = errors.New("gesperrt")
