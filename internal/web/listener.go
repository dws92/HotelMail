package web

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Listener betreibt den HTTP-Server und kann die Adresse (Port) zur Laufzeit
// wechseln: zuerst wird auf der neuen Adresse gelauscht, erst danach die alte
// geschlossen. Belegte Ports führen so zu einer Fehlermeldung statt zum Ausfall.
type Listener struct {
	hs     *http.Server
	log    *slog.Logger
	Locked bool // Adresse kommt aus HM_LISTEN und kann nicht geändert werden

	// TLS: HTTPS auf demselben Port (nil = nur http://). TrustProxy: Anfragen
	// kommen über einen Reverse-Proxy, der HTTPS übernimmt – dann nie umleiten.
	TLS        *TLSManager
	TrustProxy bool
	isLocal    func(remoteAddr string) bool // für Tests austauschbar

	mu      sync.Mutex
	ln      net.Listener
	retired map[net.Listener]bool
	errc    chan error
}

func NewListener(h http.Handler, lg *slog.Logger) *Listener {
	l := &Listener{
		hs: &http.Server{
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       60 * time.Second,
			WriteTimeout:      120 * time.Second,
			IdleTimeout:       120 * time.Second,
			MaxHeaderBytes:    64 << 10,
		},
		log:     lg,
		retired: map[net.Listener]bool{},
		errc:    make(chan error, 1),
		isLocal: isLoopbackAddr,
	}
	l.hs.Handler = l.redirectPlain(h)
	// TLS-Handshake-Fehler (z. B. „Zertifikat nicht vertrauenswürdig“ beim ersten
	// Aufruf) sind normal und gehören nicht ins Protokoll.
	l.hs.ErrorLog = log.New(io.Discard, "", 0)
	return l
}

// redirectPlain leitet http://-Aufrufe von anderen Rechnern auf https:// um,
// sobald HTTPS eingeschaltet ist. Am Rechner selbst bleibt http:// erlaubt.
func (l *Listener) redirectPlain(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil && !l.TrustProxy && l.TLS.Enabled() && !l.isLocal(r.RemoteAddr) {
			switch p := r.URL.Path; {
			case p == connectPath || p == connectCertPath || p == "/static/verbinden.css" || p == "/favicon.ico":
				// Seite „Verbinden“: muss ohne vertrautes Zertifikat erreichbar sein
				next.ServeHTTP(w, r)
				return
			case p == "/" && l.TLS.SelfSigned():
				// eigenes Zertifikat: wer http:// eintippt, landet erst bei „Verbinden“
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, r, connectPath, http.StatusFound)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackAddr(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Scheme: "https", wenn HTTPS eingeschaltet ist, sonst "http".
func (l *Listener) Scheme() string {
	if l.TLS.Enabled() {
		return "https"
	}
	return "http"
}

// NormalizeAddr prüft eine Adresse wie "127.0.0.1:8080" oder "0.0.0.0:8443".
func NormalizeAddr(addr string) (string, error) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return "", fmt.Errorf("ungültige Adresse %q", addr)
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return "", errors.New("der Port muss zwischen 1 und 65535 liegen")
	}
	if host != "" && host != "localhost" && net.ParseIP(host) == nil {
		return "", fmt.Errorf("ungültige IP-Adresse %q", host)
	}
	return net.JoinHostPort(host, strconv.Itoa(p)), nil
}

func (l *Listener) Start(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.serve(ln)
	l.mu.Unlock()
	return nil
}

// serve: Aufrufer hält l.mu. Mit TLS teilt ein Verteiler die Verbindungen nach
// dem ersten Byte auf: TLS-Handshake (0x16) -> HTTPS, sonst http://.
func (l *Listener) serve(ln net.Listener) {
	l.ln = ln
	run := func(sl net.Listener) {
		err := l.hs.Serve(sl)
		l.mu.Lock()
		retired := l.retired[ln]
		l.mu.Unlock()
		if retired || errors.Is(err, http.ErrServerClosed) || errors.Is(err, errSplitClosed) {
			return
		}
		select {
		case l.errc <- err:
		default:
		}
	}
	if l.TLS == nil {
		go run(ln)
		return
	}
	sp := newSplitListener(ln, l.TLS.Enabled)
	go run(tls.NewListener(sp.tls, l.TLS.Config()))
	go run(sp.plain)
}

func (l *Listener) Addr() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ln == nil {
		return ""
	}
	return l.ln.Addr().String()
}

// Rebind wechselt auf eine neue Adresse. Bestehende Verbindungen (auch die
// Anfrage, die den Wechsel auslöst) laufen weiter.
func (l *Listener) Rebind(addr string) error {
	if l.Locked {
		return errors.New("die Adresse ist über HM_LISTEN fest vorgegeben")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	old := l.ln
	if old != nil && old.Addr().String() == addr {
		return nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil && old != nil && samePort(old.Addr().String(), addr) {
		// z. B. 127.0.0.1:8080 -> 0.0.0.0:8080: der alte Socket blockiert den
		// Port. Dann kurz schließen, neu öffnen – und bei Fehlschlag zurück.
		l.retired[old] = true
		old.Close()
		ln, err = net.Listen("tcp", addr)
		if err != nil {
			back, berr := net.Listen("tcp", old.Addr().String())
			if berr != nil {
				l.log.Error("alte Adresse konnte nicht wiederhergestellt werden", "err", berr)
				select {
				case l.errc <- berr:
				default:
				}
				return err
			}
			l.serve(back)
			return err
		}
		l.serve(ln)
		return nil
	}
	if err != nil {
		return err
	}
	l.serve(ln)
	if old != nil {
		l.retired[old] = true
		// kurz warten, damit die Antwort an den Browser noch rausgeht
		time.AfterFunc(2*time.Second, func() { old.Close() })
	}
	l.log.Info("HotelMail läuft jetzt unter neuer Adresse", "adresse", addr)
	return nil
}

func samePort(a, b string) bool {
	_, pa, _ := net.SplitHostPort(a)
	_, pb, _ := net.SplitHostPort(b)
	return pa == pb
}

// Wait blockiert, bis ctx endet (dann sauberes Herunterfahren) oder der Server ausfällt.
func (l *Listener) Wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		// kurz: laufende Anfragen beenden, Docker wartet insgesamt nur 10 s
		sctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		return l.hs.Shutdown(sctx)
	case err := <-l.errc:
		return err
	}
}
