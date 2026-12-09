package auth

import (
	"sync"
	"time"
)

// Limiter bremst Passwort-Raten: nach MaxFails Fehlversuchen innerhalb von
// Window wird der Schlüssel (IP bzw. Benutzername) für Window gesperrt.
type Limiter struct {
	mu       sync.Mutex
	MaxFails int
	Window   time.Duration
	entries  map[string]*limEntry
}

type limEntry struct {
	fails int
	first time.Time
	until time.Time
}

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

func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	e := l.entries[key]
	if e == nil || now.Sub(e.first) > l.Window {
		e = &limEntry{first: now}
		l.entries[key] = e
	}
	e.fails++
	if e.fails >= l.MaxFails {
		e.until = now.Add(l.Window)
	}
	if len(l.entries) > 10000 { // Speicher begrenzen
		for k, v := range l.entries {
			if now.Sub(v.first) > l.Window && now.After(v.until) {
				delete(l.entries, k)
			}
		}
	}
}

func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	delete(l.entries, key)
	l.mu.Unlock()
}
