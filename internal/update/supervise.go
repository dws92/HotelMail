package update

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

// RestartCode beendet den Server mit der Bitte um Neustart (z. B. nach einem Update).
const RestartCode = 75

// ChildEnv kennzeichnet den vom Starter gestarteten Server-Prozess.
const ChildEnv = "HM_CHILD"

// Supervise ist der „Starter“: ein kleiner Prozess, der den eigentlichen Server
// startet – die neueste heruntergeladene und geprüfte Version, sonst sich selbst.
//
//   - Beendet sich der Server mit RestartCode, startet der Starter neu (dann mit
//     der neuen Version). So klappen Updates unter Windows, macOS, Linux, systemd
//     und Docker gleich – das installierte Programm selbst wird nie überschrieben
//     und darf schreibgeschützt liegen.
//   - Stürzt eine neue Version innerhalb einer Minute ab, wird sie gesperrt und
//     die vorherige Version gestartet.
func Supervise(dataDir, current string, args []string, log *slog.Logger) int {
	self, err := os.Executable()
	if err != nil {
		log.Error("Programmpfad unbekannt", "err", err)
		return 1
	}
	// Signale an den Server weiterreichen; der Starter selbst wartet auf dessen Ende.
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)

	blocked := "" // in diesem Lauf wegen Absturz gesperrte Version
	for {
		bin, ver := self, current
		if c := Best(dataDir, current); c != nil {
			bin, ver = c.Path, c.Version
			log.Info("starte aktualisierte Version", "version", ver)
		}
		start := time.Now()
		code, err := run(bin, args, sigs)
		switch {
		case code == RestartCode:
			log.Info("Neustart", "grund", "Update oder Neustart angefordert")
			continue
		case bin != self && (err != nil || code != 0) && time.Since(start) < time.Minute:
			reason := fmt.Sprintf("Absturz %s nach dem Start (Code %d, %v)", time.Now().Format(time.RFC3339), code, err)
			log.Error("neue Version startet nicht – zurück zur vorherigen", "version", ver, "code", code, "err", err)
			MarkBad(dataDir, ver, reason)
			blocked = ver
			continue
		case blocked != "" && code != 0 && time.Since(start) < time.Minute:
			// Auch die bisherige Version startet nicht (z. B. Port belegt): dann lag es
			// nicht am Update – Sperre wieder aufheben.
			_ = os.Remove(filepath.Join(Dir(dataDir), blocked, "FEHLERHAFT"))
			return code
		case err != nil:
			log.Error("Server konnte nicht gestartet werden", "err", err)
			return 1
		}
		return code
	}
}

func run(bin string, args []string, sigs <-chan os.Signal) (int, error) {
	cmd := exec.Command(bin, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), ChildEnv+"=1")
	if err := cmd.Start(); err != nil {
		return 1, err
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigs:
				// Unter Windows bekommt der Server Strg+C selbst über die Konsole.
				if runtime.GOOS != "windows" {
					_ = cmd.Process.Signal(s)
				}
			case <-done:
				return
			}
		}
	}()
	err := cmd.Wait()
	close(done)
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ee.ExitCode() < 0 { // durch Signal beendet
			return 1, nil
		}
		return ee.ExitCode(), nil
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

// Supervised meldet, ob dieser Prozess vom Starter gestartet wurde (dann ist ein
// Neustart nach einem Update möglich).
func Supervised() bool { return os.Getenv(ChildEnv) == "1" }

// IsBad meldet, ob eine Version nach einem Absturz gesperrt wurde.
func IsBad(dataDir, ver string) bool {
	_, err := os.Stat(filepath.Join(Dir(dataDir), ver, "FEHLERHAFT"))
	return err == nil
}
