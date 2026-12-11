package update

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Als Kindprozess gestartet (der Starter startet in Tests die Testdatei selbst):
// wartet wie der Server auf das Ende der Eingabe und meldet sauberes Beenden.
func init() {
	marker := os.Getenv("HM_TEST_CHILD_MARKER")
	if os.Getenv(ChildEnv) != "1" || marker == "" {
		return
	}
	if os.Getenv(StopEnv) != "1" || os.Getenv(LauncherEnv) == "" {
		os.Exit(3)
	}
	os.Stdout.WriteString("Kind läuft\n")
	_, _ = io.Copy(io.Discard, os.Stdin) // Starter schließt die Eingabe = beenden
	_ = os.WriteFile(marker, []byte("sauber beendet"), 0o600)
	os.Exit(0)
}

func TestSuperviseStopGraceful(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "beendet")
	t.Setenv("HM_TEST_CHILD_MARKER", marker)
	stop := make(chan struct{})
	var out bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- SuperviseWith(SuperviseOptions{DataDir: dir, Current: "v1.0.0", Args: []string{"-test.run=^$"},
			Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Stop: stop, Output: &syncBuf{b: &out}})
	}()
	time.Sleep(700 * time.Millisecond)
	close(stop)
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("Code %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Starter hat den Server nicht beendet")
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "sauber beendet" {
		t.Fatalf("Server wurde nicht sauber beendet: %v %q", err, b)
	}
	if !strings.Contains(out.String(), "Kind läuft") {
		t.Errorf("Ausgabe des Servers fehlt im Protokoll: %q", out.String())
	}
}

type syncBuf struct{ b *bytes.Buffer }

func (s *syncBuf) Write(p []byte) (int, error) { return s.b.Write(p) }
