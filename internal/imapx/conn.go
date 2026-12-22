// Package imapx: Verbindung zum IMAP-Server, Synchronisation in den Index und
// Aktionen (Lesen, Flags, Verschieben, Ablegen).
package imapx

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"

	"hotelmail/internal/secret"
	"hotelmail/internal/store"
)

// Dial baut eine Verbindung auf und meldet sich an. Unverschlüsselte
// Verbindungen ("none") sind nur erlaubt, wenn allowInsecure gesetzt ist
// (z. B. für localhost oder Tests).
func Dial(a *store.Account, box *secret.Box, allowInsecure bool) (*imapclient.Client, error) {
	return dial(a, box, allowInsecure, nil)
}

// dial wie Dial; uh empfängt Meldungen, die der Server von sich aus schickt (für IDLE).
func dial(a *store.Account, box *secret.Box, allowInsecure bool, uh *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	pass, err := box.Open(a.IMAPPass)
	if err != nil {
		return nil, err
	}
	addr := net.JoinHostPort(a.IMAPHost, strconv.Itoa(a.IMAPPort))
	opts := &imapclient.Options{
		TLSConfig:             &tls.Config{ServerName: a.IMAPHost, MinVersion: tls.VersionTLS12},
		WordDecoder:           &mime.WordDecoder{CharsetReader: charset.Reader},
		UnilateralDataHandler: uh,
	}
	d := &net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}
	var c *imapclient.Client
	switch a.IMAPSecurity {
	case "tls":
		conn, err := tls.DialWithDialer(d, "tcp", addr, opts.TLSConfig)
		if err != nil {
			return nil, err
		}
		c = imapclient.New(conn, opts)
	case "starttls":
		conn, err := d.Dial("tcp", addr)
		if err != nil {
			return nil, err
		}
		if c, err = imapclient.NewStartTLS(conn, opts); err != nil {
			conn.Close()
			return nil, err
		}
	case "none":
		if !allowInsecure {
			return nil, errors.New("unverschlüsselte IMAP-Verbindung ist deaktiviert (HM_ALLOW_INSECURE_IMAP)")
		}
		conn, err := d.Dial("tcp", addr)
		if err != nil {
			return nil, err
		}
		c = imapclient.New(conn, opts)
	default:
		return nil, fmt.Errorf("unbekannte Verschlüsselung %q", a.IMAPSecurity)
	}
	if err := c.WaitGreeting(); err != nil {
		c.Close()
		return nil, err
	}
	if err := c.Login(a.IMAPUser, pass).Wait(); err != nil {
		c.Close()
		var imapErr *imap.Error
		if errors.As(err, &imapErr) {
			return nil, &AuthError{Err: err} // Server hat abgelehnt
		}
		return nil, fmt.Errorf("IMAP-Anmeldung fehlgeschlagen: %w", err)
	}
	return c, nil
}

// Pool hält pro Postfach eine Verbindung für Aktionen aus der Oberfläche
// (Mail öffnen, Flags setzen, verschieben). Die Synchronisation nutzt eine
// eigene Verbindung, damit sie Benutzeraktionen nicht blockiert.
type Pool struct {
	st            *store.Store
	box           *secret.Box
	allowInsecure bool
	mu            sync.Mutex
	conns         map[int64]*pooled
	// Guard verhindert Anmeldeversuche, solange ein Postfach nach abgelehnten
	// Anmeldungen pausiert ist (gemeinsam mit dem Syncer genutzt).
	Guard *AuthGuard
}

type pooled struct {
	mu       sync.Mutex
	c        *imapclient.Client
	selected string
	used     time.Time // letzte erfolgreiche Benutzung
}

// idleCheck: nach so langer Pause wird die Verbindung vor dem nächsten Befehl kurz
// geprüft. Router und Firewalls trennen ruhende Verbindungen oft still – ein Befehl
// darauf hinge sonst, bis TCP den Abbruch bemerkt (mitunter Minuten).
const (
	idleCheck   = 2 * time.Minute
	noopTimeout = 5 * time.Second
)

// alive: NOOP mit Zeitlimit; hängt der Server, gilt die Verbindung als tot.
func alive(c *imapclient.Client) bool {
	done := make(chan error, 1)
	go func() { done <- c.Noop().Wait() }()
	select {
	case err := <-done:
		return err == nil
	case <-time.After(noopTimeout):
		return false // reset() schließt die Verbindung, dann endet auch die Goroutine
	}
}

func NewPool(st *store.Store, box *secret.Box, allowInsecure bool) *Pool {
	return &Pool{st: st, box: box, allowInsecure: allowInsecure, conns: map[int64]*pooled{}}
}

// Do führt fn mit einer angemeldeten Verbindung aus, die den Ordner folder
// ausgewählt hat. Bei Verbindungsfehlern wird einmal neu verbunden.
func (p *Pool) Do(ctx context.Context, accountID int64, folder string, fn func(c *imapclient.Client) error) error {
	p.mu.Lock()
	pc := p.conns[accountID]
	if pc == nil {
		pc = &pooled{}
		p.conns[accountID] = pc
	}
	p.mu.Unlock()

	pc.mu.Lock()
	defer pc.mu.Unlock()
	if pc.c != nil && time.Since(pc.used) > idleCheck && !alive(pc.c) {
		pc.reset()
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if pc.c == nil {
			acc, err := p.st.Account(ctx, accountID)
			if err != nil {
				return err
			}
			c, err := p.Guard.Dial(acc, p.box, p.allowInsecure)
			if err != nil {
				return err
			}
			pc.c, pc.selected = c, ""
		}
		if folder != "" && pc.selected != folder {
			if _, err := pc.c.Select(folder, nil).Wait(); err != nil {
				lastErr = err
				if isConnErr(err) {
					pc.reset()
					continue
				}
				return err
			}
			pc.selected = folder
		}
		err := fn(pc.c)
		if err != nil && isConnErr(err) {
			lastErr = err
			pc.reset()
			continue
		}
		pc.used = time.Now()
		return err
	}
	return lastErr
}

func (pc *pooled) reset() {
	if pc.c != nil {
		pc.c.Close()
	}
	pc.c, pc.selected = nil, ""
}

// Forget trennt die Verbindung eines Postfachs, z. B. nach geänderten Zugangsdaten.
func (p *Pool) Forget(accountID int64) {
	p.mu.Lock()
	pc := p.conns[accountID]
	delete(p.conns, accountID)
	p.mu.Unlock()
	if pc != nil {
		pc.mu.Lock()
		pc.reset()
		pc.mu.Unlock()
	}
}

func (p *Pool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, pc := range p.conns {
		// Verbindungen, die gerade benutzt werden, nicht abwarten (Beenden darf nicht hängen)
		if pc.mu.TryLock() {
			pc.reset()
			pc.mu.Unlock()
		}
	}
}

// isConnErr: Fehler, die auf eine abgebrochene Verbindung hindeuten
// (im Gegensatz zu einer NO/BAD-Antwort des Servers).
func isConnErr(err error) bool {
	var imapErr *imap.Error
	return !errors.As(err, &imapErr)
}
