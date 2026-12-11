package instance

import (
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestLock(t *testing.T) {
	dir := t.TempDir()
	unlock, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	// zweiter Prozess darf nicht sperren
	if os.Getenv("HM_LOCK_CHILD") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=TestLockChild")
		cmd.Env = append(os.Environ(), "HM_LOCK_CHILD="+dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Kindprozess: %v\n%s", err, out)
		}
	}
	unlock()
	unlock2, err := Lock(dir)
	if err != nil {
		t.Fatal("nach dem Freigeben muss erneut gesperrt werden können:", err)
	}
	unlock2()
}

func TestLockChild(t *testing.T) {
	dir := os.Getenv("HM_LOCK_CHILD")
	if dir == "" {
		t.Skip("nur als Kindprozess")
	}
	if _, err := Lock(dir); !errors.Is(err, ErrRunning) {
		t.Fatalf("zweiter Prozess konnte sperren: %v", err)
	}
}
