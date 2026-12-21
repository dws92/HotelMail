package auth

import (
	"sync"
	"time"
)

// Limiter bremst Passwort-Raten: nach MaxFails Fehlversuchen innerhalb von
// Window wird der Schlüssel (IP bzw. Benutzername) für Window gesperrt.
//
// Mit Escalate (für Adressen) verdoppelt sich die Sperre bei jeder weiteren
// Sperre innerhalb eines Tages (15 Min., 30 Min., 1 Std. … bis 24 Std.). Bei
// Benutzernamen bleibt es bei Window – sonst könnte ein Angreifer einen
// Mitarbeiter mit Absicht tagelang aussperren.
type Limiter struct {
	mu       sync.Mutex
	MaxFails int
	Window   time.Duration
	Escalate bool
	entries  map[string]*limEntry
}

type limEntry struct {
	fails   int
	first   time.Time
	until   time.Time
	strikes int       // Sperren bisher (Escalate)
	struck  time.Time // letzte Sperre
}

// maxEntries begrenzt den Speicher, auch wenn sehr viele Adressen oder
// Benutzernamen durchprobiert werden.
const maxEntries = 20000

const strikeMemory = 24 * time.Hour

func NewLimiter(maxFails int, window time.Duration) *Limiter {
	return &Limiter{MaxFails: maxFails, Window: window, entries: map[string]*limEntry{}}
}

// Blocked meldet, ob der Schlüssel gerade gesperrt ist.
func (l *Limiter) Blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	return e != nil && time.Now().Before(e.until)
}

// Fail zählt einen Fehlversuch und meldet, ob der Schlüssel jetzt gesperrt ist
// (und wie lange).
func (l *Limiter) Fail(key string) (blocked bool, d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	e := l.entries[key]
	if e == nil {
		if len(l.entries) >= maxEntries {
			l.prune(now)
		}
		e = &limEntry{first: now}
		l.entries[key] = e
	}
	if now.Sub(e.first) > l.Window {
		e.fails, e.first = 0, now
	}
	if l.Escalate && e.strikes > 0 && now.Sub(e.struck) > strikeMemory {
		e.strikes = 0
	}
	e.fails++
	if e.fails >= l.MaxFails && !now.Before(e.until) {
		d = l.Window
		if l.Escalate {
			for i := 0; i < e.strikes && d < strikeMemory; i++ {
				d *= 2
			}
			d = min(d, strikeMemory)
			e.strikes++
			e.struck = now
		}
		e.until = now.Add(d)
		e.fails, e.first = 0, now
		return true, d
	}
	return now.Before(e.until), time.Until(e.until)
}

// prune entfernt abgelaufene Einträge; reicht das nicht, auch ungesperrte.
func (l *Limiter) prune(now time.Time) {
	for k, v := range l.entries {
		if now.Sub(v.first) > l.Window && now.After(v.until) && (v.strikes == 0 || now.Sub(v.struck) > strikeMemory) {
			delete(l.entries, k)
		}
	}
	if len(l.entries) < maxEntries {
		return
	}
	for k, v := range l.entries {
		if now.After(v.until) {
			delete(l.entries, k)
			if len(l.entries) < maxEntries*3/4 {
				return
			}
		}
	}
}

// Reset nach erfolgreicher Anmeldung. Bei Adressen (Escalate) bleibt die Zahl
// früherer Sperren erhalten – ein Angreifer mit einem eigenen Zugang soll die
// Verschärfung nicht durch eine gültige Anmeldung zurücksetzen können.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.entries[key]; e != nil && l.Escalate && e.strikes > 0 {
		e.fails, e.until = 0, time.Time{}
		return
	}
	delete(l.entries, key)
}
