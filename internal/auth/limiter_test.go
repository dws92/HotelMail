package auth

import (
	"fmt"
	"testing"
	"time"
)

func TestLimiterEscalates(t *testing.T) {
	l := NewLimiter(3, 50*time.Millisecond)
	l.Escalate = true
	block := func() time.Duration {
		t.Helper()
		var d time.Duration
		var b bool
		for i := 0; i < 3; i++ {
			b, d = l.Fail("1.2.3.4")
		}
		if !b || !l.Blocked("1.2.3.4") {
			t.Fatal("nicht gesperrt")
		}
		return d
	}
	d1 := block()
	time.Sleep(d1 + 5*time.Millisecond)
	if l.Blocked("1.2.3.4") {
		t.Fatal("Sperre nicht abgelaufen")
	}
	d2 := block()
	if d1 != 50*time.Millisecond || d2 != 100*time.Millisecond {
		t.Fatalf("Sperren %v, %v – erwartet 50ms, 100ms", d1, d2)
	}
	// erfolgreiche Anmeldung hebt die Sperre auf, die Verschärfung bleibt
	l.Reset("1.2.3.4")
	if l.Blocked("1.2.3.4") {
		t.Fatal("nach Reset gesperrt")
	}
	if d3 := block(); d3 != 200*time.Millisecond {
		t.Fatalf("dritte Sperre %v", d3)
	}

	// Benutzernamen: keine Verschärfung (sonst Aussperren mit Absicht)
	u := NewLimiter(2, 30*time.Millisecond)
	u.Fail("anna")
	_, d := u.Fail("anna")
	time.Sleep(d + 5*time.Millisecond)
	u.Fail("anna")
	if _, d := u.Fail("anna"); d > 30*time.Millisecond {
		t.Fatalf("Benutzer-Sperre verschärft: %v", d)
	}
}

func TestLimiterBounded(t *testing.T) {
	l := NewLimiter(5, time.Hour)
	l.Escalate = true
	for i := 0; i < maxEntries+5000; i++ {
		l.Fail(fmt.Sprintf("10.%d.%d.%d", i>>16&255, i>>8&255, i&255))
	}
	if n := len(l.entries); n > maxEntries {
		t.Fatalf("%d Einträge – Speicher nicht begrenzt", n)
	}
	// gesperrte Adressen bleiben auch bei vollem Speicher gesperrt
	for i := 0; i < 5; i++ {
		l.Fail("203.0.113.9")
	}
	for i := 0; i < maxEntries; i++ {
		l.Fail(fmt.Sprintf("172.16.%d.%d#%d", i>>8&255, i&255, i))
	}
	if !l.Blocked("203.0.113.9") {
		t.Fatal("Sperre durch Fluten verdrängt")
	}
}

func TestVerifyRejectsHostileParams(t *testing.T) {
	// manipulierter Hash mit 4 GiB Speicherbedarf darf nicht berechnet werden
	bad := "$argon2id$v=19$m=4194304,t=1,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"
	if ok, err := VerifyPassword("x", bad); ok || err == nil {
		t.Fatal("unsinnige Argon2-Parameter angenommen")
	}
	h, err := HashPassword("richtig-langes-passwort")
	if err != nil {
		t.Fatal(err)
	}
	long := string(make([]byte, 10000))
	if ok, _ := VerifyPassword(long, h); ok {
		t.Fatal("überlanges Passwort angenommen")
	}
	if _, err := HashPassword(long); err == nil {
		t.Fatal("überlanges Passwort gehasht")
	}
}
