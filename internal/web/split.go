package web

import (
	"bufio"
	"errors"
	"net"
	"sync"
	"time"
)

// errSplitClosed: der Verteiler wurde geschlossen (Herunterfahren oder Portwechsel).
var errSplitClosed = errors.New("Verteiler geschlossen")

// splitListener verteilt eingehende Verbindungen eines Ports auf zwei Listener:
// beginnt die Verbindung mit einem TLS-Handshake (erstes Byte 0x16), geht sie an
// tls, sonst an plain. So laufen https:// und http:// auf demselben Port, und
// wer versehentlich http:// eintippt, wird umgeleitet statt einen Fehler zu sehen.
type splitListener struct {
	ln         net.Listener
	tls, plain *subListener
	enabled    func() bool // HTTPS aus -> alles an plain, ohne Verzögerung

	closeOnce sync.Once
	done      chan struct{}
	mu        sync.Mutex
	err       error
}

type subListener struct {
	sp *splitListener
	ch chan net.Conn
}

// peekTimeout: so lange darf ein Client mit dem ersten Byte warten.
const peekTimeout = 10 * time.Second

func newSplitListener(ln net.Listener, enabled func() bool) *splitListener {
	sp := &splitListener{ln: ln, enabled: enabled, done: make(chan struct{})}
	sp.tls = &subListener{sp: sp, ch: make(chan net.Conn)}
	sp.plain = &subListener{sp: sp, ch: make(chan net.Conn)}
	go sp.run()
	return sp
}

func (sp *splitListener) run() {
	var delay time.Duration
	for {
		c, err := sp.ln.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				// vorübergehend (z. B. zu viele offene Dateien): kurz warten
				if delay == 0 {
					delay = 5 * time.Millisecond
				} else if delay *= 2; delay > time.Second {
					delay = time.Second
				}
				select {
				case <-time.After(delay):
					continue
				case <-sp.done:
					return
				}
			}
			sp.shutdown(err)
			return
		}
		delay = 0
		go sp.dispatch(c)
	}
}

func (sp *splitListener) dispatch(c net.Conn) {
	target := sp.plain
	if sp.enabled() {
		_ = c.SetReadDeadline(time.Now().Add(peekTimeout))
		br := bufio.NewReaderSize(c, 1024)
		first, err := br.Peek(1)
		if err != nil {
			c.Close()
			return
		}
		_ = c.SetReadDeadline(time.Time{})
		c = &peekedConn{Conn: c, r: br}
		if first[0] == 0x16 { // TLS-Record „Handshake“
			target = sp.tls
		}
	}
	select {
	case target.ch <- c:
	case <-sp.done:
		c.Close()
	}
}

func (sp *splitListener) shutdown(err error) {
	sp.closeOnce.Do(func() {
		sp.mu.Lock()
		sp.err = err
		sp.mu.Unlock()
		close(sp.done)
		sp.ln.Close()
	})
}

func (s *subListener) Accept() (net.Conn, error) {
	select {
	case c := <-s.ch:
		return c, nil
	case <-s.sp.done:
		s.sp.mu.Lock()
		defer s.sp.mu.Unlock()
		return nil, s.sp.err
	}
}

// Close schließt den ganzen Port (beide Hälften): http.Server.Shutdown ruft es auf.
func (s *subListener) Close() error {
	s.sp.shutdown(errSplitClosed)
	return nil
}

func (s *subListener) Addr() net.Addr { return s.sp.ln.Addr() }

// peekedConn liest zuerst die bereits gepufferten Bytes.
type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(p []byte) (int, error) { return c.r.Read(p) }
