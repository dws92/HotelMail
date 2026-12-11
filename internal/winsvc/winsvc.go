// Package winsvc betreibt HotelMail als Windows-Dienst: Start mit Windows (auch
// ohne Anmeldung), Neustart nach Absturz, eigenes eingeschränktes Dienstkonto.
//
// Eingerichtet wird der Dienst von einem kurzen Hilfsprozess mit
// Administratorrechten („hotelmail.exe dienst installieren“). Aus der Oberfläche
// heraus startet HotelMail ihn über die Windows-Abfrage „Möchten Sie zulassen …“
// (UAC); über eine Statusdatei meldet er seinen Fortschritt zurück.
package winsvc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Name des Dienstes; das Dienstkonto heißt „NT SERVICE\HotelMail“.
const (
	Name        = "HotelMail"
	Account     = `NT SERVICE\HotelMail`
	DisplayName = "HotelMail"
	Description = "HotelMail – E-Mail für Hotel und Restaurant (Webserver für den Browser)"
	ExeName     = "hotelmail-dienst.exe" // Kopie des Programms, die der Dienst startet
)

// Status des Dienstes.
type Status struct {
	Available bool   `json:"available"` // Windows
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	IsService bool   `json:"isService"` // dieser Prozess läuft als Dienst
	Account   string `json:"account,omitempty"`
	Error     string `json:"error,omitempty"`
}

// InstallOptions für den Hilfsprozess.
type InstallOptions struct {
	Exe          string // Programm, das als Dienst laufen soll (wird kopiert)
	DataDir      string // absoluter Datenordner
	WaitPID      int    // erst nach dem Ende dieses Prozesses starten (der Port wird frei)
	FirewallPort int    // >0: Windows-Firewall für diesen Port öffnen
	StatusFile   string // Fortschritt für die Oberfläche
}

// Schritte in der Statusdatei.
const (
	StepRunning = "laeuft"
	StepCreated = "angelegt"  // Dienst eingerichtet, wartet auf das Ende des Fensters
	StepStarted = "gestartet" // Dienst läuft
	StepRemoved = "entfernt"
	StepFailed  = "fehler"
)

type progress struct {
	Step    string    `json:"step"`
	Message string    `json:"message,omitempty"`
	Time    time.Time `json:"time"`
}

func writeStatus(file, step, msg string) {
	if file == "" {
		return
	}
	b, _ := json.Marshal(progress{Step: step, Message: msg, Time: time.Now()})
	tmp := file + ".neu"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, file)
	}
}

// ReadStatus liest den Fortschritt des Hilfsprozesses.
func ReadStatus(file string) (step, msg string) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", ""
	}
	var p progress
	if json.Unmarshal(b, &p) != nil {
		return "", ""
	}
	return p.Step, p.Message
}

// StatusFile: Ort der Statusdatei im Datenordner.
func StatusFile(dataDir string) string { return filepath.Join(dataDir, "dienst-status.json") }
