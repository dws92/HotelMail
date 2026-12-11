package web

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hotelmail/internal/winsvc"
)

type fakeService struct {
	st     winsvc.Status
	err    error
	port   int
	called bool
}

func (f *fakeService) Status() winsvc.Status { return f.st }
func (f *fakeService) Install(_ context.Context, port int) error {
	f.called, f.port = true, port
	return f.err
}

func TestServiceAPI(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.login("richtig-langes-passwort")

	// Linux / kein Dienst: nicht verfügbar
	if _, body := c.do("GET", "/api/admin/dienst", "", false); !strings.Contains(body, `"available":false`) {
		t.Fatalf("ohne Dienst: %s", body)
	}
	if res, _ := c.do("POST", "/api/admin/dienst/einrichten", "{}", true); res.StatusCode != 404 {
		t.Fatalf("Einrichten ohne Windows: %d", res.StatusCode)
	}

	var shutdown atomic.Bool
	fs := &fakeService{st: winsvc.Status{Available: true}}
	e.srv.cfg.Service = fs
	e.srv.cfg.Shutdown = func() { shutdown.Store(true) }
	_, body := c.do("GET", "/api/admin/dienst", "", false)
	if !strings.Contains(body, `"canInstall":true`) || !strings.Contains(body, `"installed":false`) {
		t.Fatalf("Status: %s", body)
	}

	// abgelehnte Windows-Abfrage: Fehler zeigen, Server läuft weiter
	fs.err = errors.New("die Windows-Abfrage wurde mit „Nein“ beantwortet")
	res, body := c.do("POST", "/api/admin/dienst/einrichten", "{}", true)
	if res.StatusCode != 400 || !strings.Contains(body, "Nein") {
		t.Fatalf("abgelehnt: %d %s", res.StatusCode, body)
	}
	time.Sleep(1700 * time.Millisecond)
	if shutdown.Load() {
		t.Fatal("nach Fehler darf der Server nicht beendet werden")
	}

	// erfolgreich: Antwort, dann wird das Fenster beendet (der Dienst übernimmt)
	fs.err = nil
	if res, body := c.do("POST", "/api/admin/dienst/einrichten", "{}", true); res.StatusCode != 200 {
		t.Fatalf("Einrichten: %d %s", res.StatusCode, body)
	}
	if !fs.called || fs.port != 0 { // nur 127.0.0.1 -> keine Firewall-Regel
		t.Errorf("Install: %v Port %d", fs.called, fs.port)
	}
	time.Sleep(1700 * time.Millisecond)
	if !shutdown.Load() {
		t.Fatal("Server wurde nach dem Einrichten nicht beendet")
	}

	// läuft bereits als Dienst: kein zweites Einrichten
	fs.st = winsvc.Status{Available: true, Installed: true, Running: true, IsService: true, Account: winsvc.Account}
	_, body = c.do("GET", "/api/admin/dienst", "", false)
	if !strings.Contains(body, `"canInstall":false`) || !strings.Contains(body, `"isService":true`) {
		t.Fatalf("als Dienst: %s", body)
	}
	if res, _ := c.do("POST", "/api/admin/dienst/einrichten", "{}", true); res.StatusCode != 409 {
		t.Fatalf("doppelt: %d", res.StatusCode)
	}

	// nur für Administratoren
	c2 := e.client(t)
	if res, _ := c2.do("GET", "/api/admin/dienst", "", false); res.StatusCode != 401 {
		t.Fatalf("ohne Anmeldung: %d", res.StatusCode)
	}
}
