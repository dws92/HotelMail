package update

import (
	"errors"
	"fmt"
	"io"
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
	return SuperviseWith(SuperviseOptions{DataDir: dataDir, Current: current, Args: args, Log: log})
}

// SuperviseOptions für den Betrieb als Dienst (Windows-Dienst): Stop beendet den
// Server sauber, Output nimmt dessen Ausgaben auf (z. B. eine Protokolldatei).
type SuperviseOptions struct {
	DataDir, Current string
	Args             []string
	Log              *slog.Logger
	Stop             <-chan struct{}
	Output           io.Writer
}

// StopEnv: Der Server beendet sich sauber, sobald seine Standardeingabe endet.
// So hält der Starter ihn an – auch unter Windows, wo es keine Signale gibt.
const StopEnv = "HM_STOP_ON_EOF"

// stopGrace: so lange darf der Server zum Herunterfahren brauchen.
const stopGrace = 20 * time.Second

func SuperviseWith(o SuperviseOptions) int {
	dataDir, current, args, log := o.DataDir, o.Current, o.Args, o.Log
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
		code, err := run(bin, args, sigs, o.Stop, o.Output)
		if stopped(o.Stop) {
			return 0
		}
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

func stopped(stop <-chan struct{}) bool {
	if stop == nil {
		return false
	}
	select {
	case <-stop:
		return true
	default:
		return false
	}
}

func run(bin string, args []string, sigs <-chan os.Signal, stop <-chan struct{}, output io.Writer) (int, error) {
	cmd := exec.Command(bin, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if output != nil {
		cmd.Stdout, cmd.Stderr = output, output
	}
	// Starter-Pfad und Datenordner weitergeben (der Server läuft nach einem Update
	// aus data/updates und braucht beides, z. B. für die Dienst-Einrichtung).
	cmd.Env = append(os.Environ(), ChildEnv+"=1")
	if self, err := os.Executable(); err == nil {
		cmd.Env = append(cmd.Env, LauncherEnv+"="+self)
	}
	var stdin io.WriteCloser
	if stop != nil {
		cmd.Env = append(cmd.Env, StopEnv+"=1")
		cmd.Stdin = nil
		p, err := cmd.StdinPipe()
		if err != nil {
			return 1, err
		}
		stdin = p
	}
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
			case <-stop:
				// Eingabe schließen = Bitte um sauberes Beenden; notfalls hart beenden.
				_ = stdin.Close()
				select {
				case <-done:
				case <-time.After(stopGrace):
					_ = cmd.Process.Kill()
				}
				return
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

// LauncherEnv: Pfad des Starter-Programms (für den Server, der aus data/updates läuft).
const LauncherEnv = "HM_LAUNCHER"

// Supervised meldet, ob dieser Prozess vom Starter gestartet wurde (dann ist ein
// Neustart nach einem Update möglich).
func Supervised() bool { return os.Getenv(ChildEnv) == "1" }

// IsBad meldet, ob eine Version nach einem Absturz gesperrt wurde.
func IsBad(dataDir, ver string) bool {
	_, err := os.Stat(filepath.Join(Dir(dataDir), ver, "FEHLERHAFT"))
	return err == nil
}
