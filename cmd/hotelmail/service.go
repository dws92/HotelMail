package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"hotelmail/internal/update"
	"hotelmail/internal/version"
	"hotelmail/internal/web"
	"hotelmail/internal/winsvc"
)

// --- Windows-Dienst -----------------------------------------------------------------

// runService: vom Windows-Dienst-Manager gestartet. Der Starter läuft wie sonst
// auch (Updates, Rückfall bei Absturz); Ausgaben gehen in data\hotelmail.log.
func runService(cfg config) int {
	_ = os.MkdirAll(cfg.dataDir, 0o700)
	logw := openServiceLog(cfg.dataDir)
	log := slog.New(slog.NewTextHandler(logw, &slog.HandlerOptions{Level: logLevel()}))
	log.Info("Windows-Dienst startet", "version", version.Version, "daten", cfg.dataDir)
	code := 0
	err := winsvc.Run(func(stop <-chan struct{}) int {
		code = update.SuperviseWith(update.SuperviseOptions{
			DataDir: cfg.dataDir, Current: version.Version, Args: []string{"serve"}, Log: log,
			Stop: stop, Output: logw,
		})
		return code
	})
	if err != nil {
		log.Error("Windows-Dienst", "err", err)
		return 1
	}
	log.Info("Windows-Dienst beendet", "code", code)
	return code
}

// openServiceLog öffnet data\hotelmail.log; ab 10 MB wird die alte Datei zu
// hotelmail.log.1 (eine Generation genügt).
func openServiceLog(dataDir string) io.Writer {
	path := filepath.Join(dataDir, "hotelmail.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 10<<20 {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return os.Stderr
	}
	return f
}

// serviceControl verbindet die Oberfläche mit internal/winsvc.
func serviceControl(cfg config) web.ServiceControl {
	if runtime.GOOS != "windows" {
		return nil
	}
	return svcControl{cfg: cfg}
}

type svcControl struct{ cfg config }

func (c svcControl) Status() winsvc.Status { return winsvc.Query() }

func (c svcControl) Install(ctx context.Context, firewallPort int) error {
	dataDir, err := filepath.Abs(c.cfg.dataDir)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// Auf das Ende des ganzen Fensters warten: beim Betrieb mit Starter ist das
	// dessen Prozess, sonst dieser.
	wait := os.Getpid()
	if update.Supervised() {
		wait = os.Getppid()
	}
	return winsvc.RequestInstall(ctx, winsvc.InstallOptions{
		Exe: exe, DataDir: dataDir, WaitPID: wait, FirewallPort: firewallPort,
		StatusFile: winsvc.StatusFile(dataDir),
	})
}

// cmdService: hotelmail dienst installieren|entfernen|status
func cmdService(cfg config, args []string) error {
	if len(args) == 0 {
		return errors.New("Verwendung: hotelmail dienst installieren | entfernen | status")
	}
	switch args[0] {
	case "installieren", "install":
		fs := flag.NewFlagSet("dienst installieren", flag.ExitOnError)
		data := fs.String("daten", cfg.dataDir, "Datenordner")
		status := fs.String("status", "", "Statusdatei (für die Oberfläche)")
		exe := fs.String("programm", "", "Programm, das als Dienst laufen soll (Standard: dieses)")
		wait := fs.Int("warten-auf", 0, "erst starten, wenn dieser Prozess beendet ist")
		port := fs.Int("firewall-port", 0, "Port in der Windows-Firewall freigeben (0 = nein)")
		_ = fs.Parse(args[1:])
		abs, err := filepath.Abs(*data)
		if err != nil {
			return err
		}
		err = winsvc.Install(winsvc.InstallOptions{Exe: *exe, DataDir: abs, StatusFile: *status, WaitPID: *wait, FirewallPort: *port})
		if err != nil {
			return err
		}
		fmt.Println("Windows-Dienst „HotelMail“ eingerichtet und gestartet. Er startet künftig mit Windows.")
		return nil
	case "entfernen", "remove", "uninstall":
		if err := winsvc.Remove(""); err != nil {
			return err
		}
		fmt.Println("Windows-Dienst entfernt. HotelMail lässt sich wieder per Doppelklick starten.")
		return nil
	case "status":
		st := winsvc.Query()
		switch {
		case !st.Available:
			fmt.Println("Den Windows-Dienst gibt es nur unter Windows.")
		case !st.Installed:
			fmt.Println("Nicht als Windows-Dienst eingerichtet.")
		case st.Running:
			fmt.Println("Windows-Dienst läuft (Konto:", st.Account+")")
		default:
			fmt.Println("Windows-Dienst eingerichtet, aber gestoppt.")
		}
		return nil
	}
	return fmt.Errorf("unbekannt: dienst %s", args[0])
}

// runningHint: wohin, wenn HotelMail schon läuft.
func runningHint(cfg config) string {
	if st := winsvc.Query(); st.Running {
		return "die gewohnte Adresse – HotelMail läuft als Windows-Dienst im Hintergrund"
	}
	return "die gewohnte Adresse – HotelMail läuft bereits in einem anderen Fenster"
}
