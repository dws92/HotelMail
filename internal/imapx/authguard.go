package imapx

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"

	"hotelmail/internal/secret"
	"hotelmail/internal/store"
)

// AuthError: Der Server hat die Anmeldung abgelehnt (falsches Passwort,
// gesperrtes Konto …) – im Gegensatz zu Netzwerkfehlern.
type AuthError struct{ Err error }

func (e *AuthError) Error() string { return "IMAP-Anmeldung fehlgeschlagen: " + e.Err.Error() }
func (e *AuthError) Unwrap() error { return e.Err }

// AuthWaitError: Nach fehlgeschlagenen Anmeldungen wird vorerst kein neuer
// Versuch gemacht.
type AuthWaitError struct {
	Last   error     // letzte Ablehnung durch den Server
	Fails  int       // Fehlversuche in Folge
	Until  time.Time // nächster automatischer Versuch; Null = pausiert
	Paused bool
}

func (e *AuthWaitError) Error() string {
	last := ""
	if e.Last != nil {
		last = e.Last.Error() + " – "
	}
	if e.Paused {
		return fmt.Sprintf("%sAnmeldung %d× in Folge abgelehnt. Der automatische Abruf ist pausiert, damit der Mailanbieter "+
			"den Zugang nicht sperrt. Bitte Passwort in den Postfach-Einstellungen prüfen oder „Abrufen“ klicken.", last, e.Fails)
	}
	return fmt.Sprintf("%snächster Versuch um %s (Pause nach fehlgeschlagener Anmeldung, damit der Mailanbieter den Zugang nicht sperrt)",
		last, e.Until.Local().Format("15:04"))
}

func (e *AuthWaitError) Unwrap() error { return e.Last }

// authPauses: Wartezeit nach dem 1., 2., 3. Fehlversuch. Danach wird der
// automatische Abruf ganz pausiert, bis sich die Zugangsdaten ändern oder
// jemand von Hand „Abrufen“ klickt.
var authPauses = []time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour}

// manualGap: Mindestabstand zwischen zwei Versuchen, auch von Hand.
const manualGap = time.Minute

// AuthGuard merkt sich abgelehnte Anmeldungen pro Postfach, damit HotelMail
// mit einem falschen Passwort nicht alle paar Minuten anklopft. Viele
// Mailanbieter sperren sonst die IP-Adresse (fail2ban o. Ä.) – und damit alle
// Postfächer und Rechner hinter dieser Adresse.
//
// Ein nil-AuthGuard ist erlaubt und schützt nicht.
type AuthGuard struct {
	mu  sync.Mutex
	m   map[int64]*authState
	now func() time.Time
}

type authState struct {
	fp     [32]byte // Zugangsdaten beim Fehlversuch; ändern sie sich, gilt die Sperre nicht mehr
	fails  int
	last   error
	tried  time.Time
	until  time.Time
	paused bool
}

func NewAuthGuard() *AuthGuard {
	return &AuthGuard{m: map[int64]*authState{}, now: time.Now}
}

func credFingerprint(a *store.Account) [32]byte {
	h := sha256.New()
	for _, s := range []string{a.IMAPHost, strconv.Itoa(a.IMAPPort), a.IMAPSecurity, a.IMAPUser} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	h.Write(a.IMAPPass)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// Check meldet einen *AuthWaitError, solange für das Postfach kein neuer
// Anmeldeversuch gemacht werden soll.
func (g *AuthGuard) Check(a *store.Account) error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.m[a.ID]
	if st == nil {
		return nil
	}
	if st.fp != credFingerprint(a) {
		delete(g.m, a.ID) // Zugangsdaten geändert: sofort neu versuchen
		return nil
	}
	if st.paused || g.now().Before(st.until) {
		return &AuthWaitError{Last: st.last, Fails: st.fails, Until: st.until, Paused: st.paused}
	}
	return nil
}

// Result wertet das Ergebnis eines Anmeldeversuchs aus.
func (g *AuthGuard) Result(a *store.Account, err error) {
	if g == nil {
		return
	}
	var ae *AuthError
	g.mu.Lock()
	defer g.mu.Unlock()
	if err == nil {
		delete(g.m, a.ID)
		return
	}
	if !errors.As(err, &ae) {
		return // Netzwerkfehler: kein Hinweis auf ein falsches Passwort
	}
	fp := credFingerprint(a)
	st := g.m[a.ID]
	if st == nil || st.fp != fp {
		st = &authState{fp: fp}
		g.m[a.ID] = st
	}
	st.fails++
	st.last = ae.Err
	st.tried = g.now()
	if st.fails > len(authPauses) {
		st.paused, st.until = true, time.Time{}
	} else {
		st.paused, st.until = false, st.tried.Add(authPauses[st.fails-1])
	}
}

// Retry erlaubt nach einem Klick auf „Abrufen“ einen weiteren Versuch –
// frühestens eine Minute nach dem letzten. Schlägt er fehl, greift die
// längste Pause sofort wieder.
func (g *AuthGuard) Retry() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, st := range g.m {
		st.paused = false
		st.until = st.tried.Add(manualGap)
		if st.fails < len(authPauses) {
			st.fails = len(authPauses) // nächster Fehlschlag pausiert wieder
		}
	}
}

// Dial meldet sich an, sofern das Postfach nicht gerade pausiert ist.
func (g *AuthGuard) Dial(a *store.Account, box *secret.Box, allowInsecure bool) (*imapclient.Client, error) {
	return g.dial(a, box, allowInsecure, nil)
}

func (g *AuthGuard) dial(a *store.Account, box *secret.Box, allowInsecure bool, uh *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	if err := g.Check(a); err != nil {
		return nil, err
	}
	c, err := dial(a, box, allowInsecure, uh)
	g.Result(a, err)
	return c, err
}
