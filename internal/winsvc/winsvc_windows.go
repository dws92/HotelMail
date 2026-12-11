package winsvc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// IsService meldet, ob dieser Prozess vom Windows-Dienst-Manager gestartet wurde.
func IsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

// Run meldet den Prozess beim Dienst-Manager an und führt run aus. stop wird
// geschlossen, wenn Windows den Dienst beenden will (Dienste-Konsole,
// Herunterfahren); run soll dann zügig zurückkehren.
func Run(run func(stop <-chan struct{}) int) error {
	return svc.Run(Name, &handler{run: run})
}

type handler struct {
	run func(stop <-chan struct{}) int
}

func (h *handler) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	const accepts = svc.AcceptStop | svc.AcceptShutdown
	st <- svc.Status{State: svc.StartPending}
	stop := make(chan struct{})
	done := make(chan int, 1)
	go func() { done <- h.run(stop) }()
	st <- svc.Status{State: svc.Running, Accepts: accepts}
	for {
		select {
		case code := <-done:
			// unerwartet beendet: Fehlercode, damit Windows den Dienst neu startet
			st <- svc.Status{State: svc.StopPending}
			if code == 0 {
				return false, 0
			}
			return true, uint32(code)
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				st <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				st <- svc.Status{State: svc.StopPending, WaitHint: 30000}
				close(stop)
				select {
				case <-done:
				case <-time.After(30 * time.Second):
				}
				return false, 0
			}
		}
	}
}

// Query: Zustand des Dienstes – mit minimalen Rechten, damit es auch ohne
// Administratorrechte und aus dem Dienst selbst heraus funktioniert.
func Query() Status {
	s := Status{Available: true, IsService: IsService()}
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		s.Error = err.Error()
		return s
	}
	defer windows.CloseServiceHandle(scm)
	name, _ := syscall.UTF16PtrFromString(Name)
	h, err := windows.OpenService(scm, name, windows.SERVICE_QUERY_STATUS|windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		if !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			s.Error = err.Error()
		}
		return s
	}
	svcH := &mgr.Service{Name: Name, Handle: h}
	defer svcH.Close()
	s.Installed = true
	if q, err := svcH.Query(); err == nil {
		s.Running = q.State == svc.Running || q.State == svc.StartPending
	}
	if c, err := svcH.Config(); err == nil {
		s.Account = c.ServiceStartName
	}
	return s
}

// RequestInstall startet „dienst installieren“ mit Administratorrechten. Windows
// zeigt dazu am Bildschirm des Servers die Abfrage „Möchten Sie zulassen …“.
// Kehrt zurück, sobald der Dienst angelegt ist (oder es scheitert).
func RequestInstall(ctx context.Context, o InstallOptions) error {
	if IsService() {
		return errors.New("HotelMail läuft bereits als Windows-Dienst")
	}
	exe := o.Exe
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return err
		}
	}
	_ = os.Remove(o.StatusFile)
	args := []string{"dienst", "installieren",
		"--daten=" + o.DataDir, "--status=" + o.StatusFile, "--programm=" + exe,
		"--warten-auf=" + strconv.Itoa(o.WaitPID), "--firewall-port=" + strconv.Itoa(o.FirewallPort)}
	if err := elevate(exe, args); err != nil {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return errors.New("die Windows-Abfrage wurde mit „Nein“ beantwortet")
		}
		return fmt.Errorf("Windows-Abfrage für Administratorrechte nicht möglich (%v). Läuft HotelMail ohne sichtbares Fenster, z. B. über die Aufgabenplanung? Dann bitte einmal per Doppelklick starten", err)
	}
	// Fortschritt abwarten: Die Abfrage kann eine Weile unbeantwortet bleiben.
	deadline := time.After(3 * time.Minute)
	t := time.NewTicker(300 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return errors.New("keine Rückmeldung von der Einrichtung – wurde die Windows-Abfrage am Server bestätigt?")
		case <-t.C:
			switch step, msg := ReadStatus(o.StatusFile); step {
			case StepCreated, StepStarted:
				return nil
			case StepFailed:
				return errors.New(msg)
			}
		}
	}
}

func elevate(exe string, args []string) error {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = syscall.EscapeArg(a)
	}
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(exe)
	params, _ := syscall.UTF16PtrFromString(strings.Join(quoted, " "))
	dir, _ := syscall.UTF16PtrFromString(filepath.Dir(exe))
	return windows.ShellExecute(0, verb, file, params, dir, windows.SW_HIDE)
}

// Install richtet den Dienst ein (braucht Administratorrechte). Ablauf:
// Programm kopieren, Dienst mit eigenem Konto anlegen, Rechte auf den Ordnern
// setzen, Neustart bei Absturz, Firewall – dann, sobald das bisherige Fenster
// beendet ist, den Dienst starten.
func Install(o InstallOptions) (err error) {
	writeStatus(o.StatusFile, StepRunning, "")
	created := false
	defer func() {
		if err != nil {
			writeStatus(o.StatusFile, StepFailed, err.Error())
		}
	}()
	if o.DataDir == "" || !filepath.IsAbs(o.DataDir) {
		return errors.New("Datenordner fehlt oder ist nicht absolut")
	}
	if o.Exe == "" {
		if o.Exe, err = os.Executable(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(o.DataDir, 0o700); err != nil {
		return fmt.Errorf("Datenordner anlegen: %w", err)
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("keine Administratorrechte (%v) – bitte „Als Administrator ausführen“", err)
	}
	defer m.Disconnect()

	// Bereits eingerichtet (z. B. erneuter Versuch): erst entfernen
	if old, err := m.OpenService(Name); err == nil {
		stopAndWait(old, 30*time.Second)
		_ = old.Delete()
		old.Close()
		time.Sleep(2 * time.Second) // Windows gibt den Namen erst kurz danach frei
	}

	// Programm neben den Datenordner kopieren: Der Dienst startet immer diese
	// Kopie; sie startet ihrerseits die neueste geprüfte Version aus data\updates.
	installDir := filepath.Dir(o.DataDir)
	target := filepath.Join(installDir, ExeName)
	if !strings.EqualFold(filepath.Clean(o.Exe), filepath.Clean(target)) {
		if err := copyFile(o.Exe, target); err != nil {
			return fmt.Errorf("Programm kopieren: %w", err)
		}
	}

	s, err := m.CreateService(Name, target, mgr.Config{
		DisplayName:      DisplayName,
		Description:      Description,
		StartType:        mgr.StartAutomatic,
		DelayedAutoStart: true, // nach dem Netzwerk starten
		ErrorControl:     mgr.ErrorNormal,
		ServiceStartName: Account, // virtuelles Konto: keine Administratorrechte, kein Passwort
		SidType:          windows.SERVICE_SID_TYPE_UNRESTRICTED,
	}, "serve")
	if err != nil {
		return fmt.Errorf("Dienst anlegen: %w", err)
	}
	created = true
	defer func() {
		if err != nil && created {
			_ = s.Delete()
		}
		s.Close()
	}()
	// Absturz oder Fehler: nach 10 s, 30 s, 60 s neu starten; Zähler täglich zurücksetzen
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 60 * time.Second},
	}, 24*60*60); err != nil {
		return fmt.Errorf("Neustart-Einstellung: %w", err)
	}
	_ = s.SetRecoveryActionsOnNonCrashFailures(true)

	// Datenordner fest vorgeben (der Dienst startet sonst in C:\Windows\System32)
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+Name, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("Dienst-Einstellungen: %w", err)
	}
	err = k.SetStringsValue("Environment", []string{"HM_DATA_DIR=" + o.DataDir})
	k.Close()
	if err != nil {
		return fmt.Errorf("Dienst-Einstellungen: %w", err)
	}

	// Rechte: Datenordner ändern, Programmordner lesen – sonst nichts.
	if err := icacls(o.DataDir, Account+":(OI)(CI)M"); err != nil {
		return err
	}
	if err := icacls(installDir, Account+":(OI)(CI)RX"); err != nil {
		return err
	}
	if o.FirewallPort > 0 {
		openFirewall(o.FirewallPort) // Fehler hier sind kein Grund abzubrechen
	}
	writeStatus(o.StatusFile, StepCreated, "")

	// Warten, bis das bisherige HotelMail-Fenster beendet ist (gibt Port und Datenbank frei)
	if o.WaitPID > 0 {
		waitForExit(o.WaitPID, 90*time.Second)
	}
	if err := s.Start(); err != nil {
		created = false // Einrichtung behalten, nur der Start klappte nicht
		return fmt.Errorf("Dienst eingerichtet, aber Start fehlgeschlagen: %w", err)
	}
	for i := 0; i < 60; i++ {
		q, err := s.Query()
		if err == nil && q.State == svc.Running {
			writeStatus(o.StatusFile, StepStarted, "")
			return nil
		}
		if err == nil && q.State == svc.Stopped && i > 4 {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	created = false
	return errors.New("Dienst eingerichtet, startet aber nicht – Details in data\\hotelmail.log")
}

// Remove beendet und entfernt den Dienst (braucht Administratorrechte).
func Remove(statusFile string) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("keine Administratorrechte (%v) – bitte „Als Administrator ausführen“", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(Name)
	if err != nil {
		return errors.New("der Dienst ist nicht eingerichtet")
	}
	defer s.Close()
	target := ""
	if c, err := s.Config(); err == nil {
		target = strings.Trim(strings.Fields(c.BinaryPathName + " ")[0], `"`)
	}
	stopAndWait(s, 30*time.Second)
	if err := s.Delete(); err != nil {
		return fmt.Errorf("Dienst entfernen: %w", err)
	}
	removeFirewall()
	if strings.EqualFold(filepath.Base(target), ExeName) {
		for i := 0; i < 10 && os.Remove(target) != nil; i++ {
			time.Sleep(500 * time.Millisecond)
		}
	}
	writeStatus(statusFile, StepRemoved, "")
	return nil
}

func stopAndWait(s *mgr.Service, max time.Duration) {
	if q, err := s.Query(); err != nil || q.State == svc.Stopped {
		return
	}
	_, _ = s.Control(svc.Stop)
	for end := time.Now().Add(max); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		if q, err := s.Query(); err != nil || q.State == svc.Stopped {
			return
		}
	}
}

func waitForExit(pid int, max time.Duration) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // schon beendet
	}
	defer windows.CloseHandle(h)
	_, _ = windows.WaitForSingleObject(h, uint32(max/time.Millisecond))
	time.Sleep(time.Second) // Port und Dateien freigeben lassen
}

func icacls(dir, grant string) error {
	out, err := exec.Command("icacls", dir, "/grant", grant, "/T", "/C", "/Q").CombinedOutput()
	if err != nil {
		return fmt.Errorf("Rechte für %s setzen: %v %s", dir, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// openFirewall gibt den Port für das Hausnetz frei (privat/Domäne, nicht öffentlich).
// Eine Regel für den Port statt für das Programm: Nach Updates läuft HotelMail
// aus data\updates.
func openFirewall(port int) {
	removeFirewall()
	_ = exec.Command("netsh", "advfirewall", "firewall", "add", "rule", "name="+Name, "dir=in", "action=allow",
		"protocol=TCP", "localport="+strconv.Itoa(port), "profile=private,domain").Run()
}

func removeFirewall() {
	_ = exec.Command("netsh", "advfirewall", "firewall", "delete", "rule", "name="+Name).Run()
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".neu"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}
