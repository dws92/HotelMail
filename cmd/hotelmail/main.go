// HotelMail – schlanker, webbasierter IMAP-Client mit schneller Volltextsuche.
//
//	hotelmail init                         Datenverzeichnis + Schlüssel anlegen
//	hotelmail user add -name max -display "Max Muster" [-admin]
//	hotelmail user passwd -name max
//	hotelmail account add -name "Hotel" -email info@hotel.de -imap-host mail.hotel.de -imap-user info@hotel.de -smtp-host mail.hotel.de
//	hotelmail sync                         einmaliger Abgleich (z. B. für den Erstimport)
//	hotelmail serve                        Webserver starten
//	hotelmail version                      Versionsnummer anzeigen
//	hotelmail lizenzen                     Lizenz und enthaltene Fremdsoftware anzeigen
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"hotelmail/internal/archive"
	"hotelmail/internal/auth"
	"hotelmail/internal/imapx"
	"hotelmail/internal/instance"
	"hotelmail/internal/secret"
	"hotelmail/internal/store"
	"hotelmail/internal/update"
	"hotelmail/internal/version"
	"hotelmail/internal/web"
	"hotelmail/internal/winsvc"
)

// errRestart: Server wurde für einen Neustart beendet (nach einem Update).
var errRestart = errors.New("Neustart")

// shutdownLimit: so lange darf das Aufräumen nach dem Web-Server höchstens dauern.
const shutdownLimit = 3 * time.Second

type config struct {
	dataDir       string
	listen        string
	secureCookies bool
	trustProxy    bool
	allowInsecure bool
	syncInterval  time.Duration
	sessionIdle   time.Duration
	listenLocked  bool // HM_LISTEN gesetzt -> Port in der Oberfläche nicht änderbar
	syncLocked    bool
	passwordLogin bool // HM_PASSWORD_LOGIN=1: Notzugang mit Passwort, auch wenn nur Authelia erlaubt ist
}

func env(key, def string) string {
	// TrimSpace: unter Windows hängt "set X=wert && …" ein Leerzeichen an
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func loadConfig() config {
	dur := func(key string, def time.Duration) time.Duration {
		if d, err := time.ParseDuration(os.Getenv(key)); err == nil && d > 0 {
			return d
		}
		return def
	}
	return config{
		dataDir:       env("HM_DATA_DIR", "./data"),
		listen:        env("HM_LISTEN", "127.0.0.1:8080"),
		secureCookies: env("HM_INSECURE_COOKIES", "") != "1",
		trustProxy:    env("HM_TRUST_PROXY", "") == "1",
		allowInsecure: env("HM_ALLOW_INSECURE_IMAP", "") == "1",
		syncInterval:  dur("HM_SYNC_INTERVAL", 2*time.Minute),
		sessionIdle:   dur("HM_SESSION_IDLE", 10*time.Hour),
		listenLocked:  strings.TrimSpace(os.Getenv("HM_LISTEN")) != "",
		syncLocked:    os.Getenv("HM_SYNC_INTERVAL") != "",
		passwordLogin: env("HM_PASSWORD_LOGIN", "") == "1",
	}
}

func (c config) dbPath() string  { return filepath.Join(c.dataDir, "hotelmail.db") }
func (c config) keyPath() string { return filepath.Join(c.dataDir, "master.key") }

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel()}))
	if len(os.Args) < 2 {
		// ohne Befehl (z. B. Doppelklick): Server starten
		os.Args = append(os.Args, "serve")
	}
	defaultDataDirNextToProgram()
	cfg := loadConfig()
	var err error
	switch os.Args[1] {
	case "init":
		err = cmdInit(cfg)
	case "serve":
		if winsvc.IsService() { // vom Windows-Dienst-Manager gestartet
			os.Exit(runService(cfg))
		}
		// Der Starter startet den eigentlichen Server als eigenen Prozess – so kann
		// nach einem Update neu gestartet werden (siehe internal/update).
		if !update.Supervised() && os.Getenv("HM_NO_LAUNCHER") != "1" {
			exitPause(update.Supervise(cfg.dataDir, version.Version, os.Args[1:], log))
		}
		err = cmdServe(cfg, log)
		if errors.Is(err, errRestart) {
			os.Exit(update.RestartCode)
		}
	case "dienst", "service":
		err = cmdService(cfg, os.Args[2:])
	case "sync":
		err = cmdSync(cfg, log)
	case "version":
		fmt.Println("HotelMail", version.Version)
	case "lizenzen", "licenses":
		fmt.Println("HotelMail", version.Version, "– Copyright (C) 2026 Dennis Westermann")
		fmt.Println("GNU General Public License v3.0 (https://www.gnu.org/licenses/gpl-3.0.html)")
		fmt.Println("Ohne jede Gewährleistung. Quelltext: https://github.com/" + update.DefaultRepo)
		fmt.Println()
		os.Stdout.Write(web.LicenseNotices())
	case "user":
		err = cmdUser(cfg, os.Args[2:])
	case "account":
		err = cmdAccount(cfg, os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		exitPause(1)
	}
}

// defaultDataDirNextToProgram legt unter Windows den Datenordner neben das
// Programm statt ins aktuelle Verzeichnis: Bei „Als Administrator ausführen“
// oder Verknüpfungen ist das aktuelle Verzeichnis oft C:\Windows\System32.
// Der Starter gibt den Pfad per Umgebung an den Server weiter (dessen Programm
// liegt nach einem Update unter data\updates).
func defaultDataDirNextToProgram() {
	if runtime.GOOS != "windows" || os.Getenv("HM_DATA_DIR") != "" || update.Supervised() {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	_ = os.Setenv("HM_DATA_DIR", filepath.Join(filepath.Dir(exe), "data"))
}

// setupTLS richtet HTTPS ein: Umgebungsvariablen (HM_TLS, HM_TLS_CERT/HM_TLS_KEY)
// haben Vorrang, sonst gilt die Einstellung aus der Oberfläche. Standard ist das
// selbst erzeugte Zertifikat – außer hinter einem Reverse-Proxy (HM_TRUST_PROXY),
// der HTTPS bereits übernimmt.
func setupTLS(ctx context.Context, cfg config, st *store.Store, log *slog.Logger) (*web.TLSManager, error) {
	tm, err := web.NewTLSManager(cfg.dataDir, os.Getenv("HM_TLS"), os.Getenv("HM_TLS_CERT"), os.Getenv("HM_TLS_KEY"), log)
	if err != nil {
		return nil, err
	}
	if tm.Locked {
		return tm, nil
	}
	mode := st.Setting(ctx, web.SettingTLSMode)
	if mode == "" {
		mode = web.TLSSelf
		if cfg.trustProxy {
			mode = web.TLSOff
		}
	}
	if err := tm.SetMode(mode); err != nil {
		// z. B. eigenes Zertifikat abgelaufen: lieber selbst erzeugtes als gar nicht erreichbar
		log.Error("HTTPS-Zertifikat nicht nutzbar – verwende selbst erzeugtes", "einstellung", mode, "err", err)
		if err := tm.SetMode(web.TLSSelf); err != nil {
			log.Error("HTTPS nicht verfügbar – nur http://", "err", err)
			_ = tm.SetMode(web.TLSOff)
		}
	}
	return tm, nil
}

// fallbackPorts: Ausweichports, falls der Standardport belegt oder von Windows
// reserviert ist (Hyper-V/WSL/Docker sperren oft ganze Bereiche um 8080).
var fallbackPorts = []string{"8090", "8765", "18080", "28080", "38080", "0"}

// startListener öffnet den Port. Ist er belegt, weicht HotelMail auf einen
// freien Port aus – außer der Port ist über HM_LISTEN fest vorgegeben.
func startListener(ctx context.Context, cfg config, st *store.Store, lst *web.Listener, log *slog.Logger) error {
	addr := cfg.listen
	stored := ""
	if !cfg.listenLocked {
		if a, err := web.NormalizeAddr(st.Setting(ctx, web.SettingListen)); err == nil {
			addr, stored = a, a
		}
	}
	err := lst.Start(addr)
	if err == nil {
		return nil
	}
	if cfg.listenLocked {
		hint := "HM_LISTEN=127.0.0.1:8090 ./hotelmail"
		if runtime.GOOS == "windows" {
			hint = "in der Eingabeaufforderung im Programmordner: set HM_LISTEN=127.0.0.1:8090 und danach das Programm erneut starten"
		}
		return fmt.Errorf("Port nicht verfügbar (%s): %w\nAnderen Port wählen, z. B. %s", addr, err, hint)
	}
	log.Warn("Port nicht verfügbar – suche einen freien", "adresse", addr, "err", err)
	host, _, _ := net.SplitHostPort(addr)
	tried := []string{addr}
	candidates := []string{}
	if stored != "" && stored != cfg.listen {
		candidates = append(candidates, cfg.listen)
	}
	for _, p := range fallbackPorts {
		candidates = append(candidates, net.JoinHostPort(host, p))
	}
	for _, c := range candidates {
		if slices.Contains(tried, c) {
			continue
		}
		tried = append(tried, c)
		if err = lst.Start(c); err == nil {
			got := lst.Addr()
			log.Warn("HotelMail weicht auf einen anderen Port aus", "adresse", got)
			// Nur merken, wenn noch nichts eingestellt war: ein gespeicherter Port
			// kann auch nur vorübergehend belegt sein (z. B. zweites Fenster offen).
			if stored == "" {
				if err := st.SetSetting(ctx, web.SettingListen, got); err != nil {
					log.Error("Port konnte nicht gespeichert werden", "err", err)
				}
			}
			return nil
		}
	}
	return fmt.Errorf("kein freier Port gefunden (zuletzt %s): %w", tried[len(tried)-1], err)
}

// localAddr: Adresse für den Browser auf diesem Rechner.
func localAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// networkURLs: Adressen für die Kollegen, wenn HotelMail im Netzwerk lauscht.
func networkURLs(lst *web.Listener) []string {
	host, port, err := net.SplitHostPort(lst.Addr())
	if err != nil {
		return nil
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() {
		return nil
	}
	scheme := lst.Scheme()
	var out []string
	if host == "" || (ip != nil && ip.IsUnspecified()) {
		if h, err := os.Hostname(); err == nil && h != "" {
			out = append(out, scheme+"://"+strings.ToLower(h)+":"+port)
		}
		for _, a := range web.LocalIPs() {
			out = append(out, scheme+"://"+net.JoinHostPort(a, port))
		}
		return out
	}
	return []string{scheme + "://" + net.JoinHostPort(host, port)}
}

// exitPause beendet das Programm. Unter Windows bleibt bei einem Fehler das
// Konsolenfenster offen, bis Enter gedrückt wird – sonst schließt es sich nach
// einem Doppelklick sofort und die Fehlermeldung ist nicht lesbar. Der vom
// Starter gestartete Server wartet nicht (das übernimmt der Starter), ebenso
// wenig Dienste ohne Konsole (z. B. Aufgabenplanung).
func exitPause(code int) {
	if code != 0 && runtime.GOOS == "windows" && !update.Supervised() && term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprintln(os.Stderr, "\nHotelMail wurde wegen eines Fehlers beendet (siehe oben).")
		fmt.Fprint(os.Stderr, "Zum Schließen Enter drücken …")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	os.Exit(code)
}

func logLevel() slog.Level {
	if os.Getenv("HM_DEBUG") == "1" {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}

func usage() {
	fmt.Fprintln(os.Stderr, `Verwendung: hotelmail <befehl>

  init               Datenverzeichnis und Verschlüsselungsschlüssel anlegen
  serve              Webserver starten
  version            Versionsnummer anzeigen
  lizenzen           Lizenz und enthaltene Fremdsoftware anzeigen
  sync               einmaliger Abgleich aller Postfächer
  user add           Benutzer anlegen   (-name, -display, -admin)
  user passwd        Passwort ändern    (-name)
  user list          Benutzer anzeigen
  account add        Postfach anlegen   (siehe 'hotelmail account add -h')
  account list       Postfächer anzeigen
  dienst installieren   als Windows-Dienst einrichten (Start mit Windows, Neustart bei Absturz)
  dienst entfernen      Windows-Dienst entfernen
  dienst status         Zustand des Windows-Dienstes

Umgebungsvariablen: HM_DATA_DIR, HM_LISTEN, HM_SYNC_INTERVAL, HM_TRUST_PROXY,
HM_INSECURE_COOKIES (nur Entwicklung), HM_ALLOW_INSECURE_IMAP, HM_MASTER_KEY, HM_DEBUG,
HM_PASSWORD_LOGIN=1 (Notzugang mit Passwort, falls Authelia ausfällt)`)
	os.Exit(2)
}

func openAll(cfg config) (*store.Store, *secret.Box, error) {
	box, err := secret.Load(os.Getenv("HM_MASTER_KEY"), cfg.keyPath())
	if err != nil {
		return nil, nil, err
	}
	st, err := store.Open(cfg.dbPath())
	if err != nil {
		return nil, nil, err
	}
	st.SetCipher(box) // Vorschautexte und interne Notizen verschlüsselt speichern
	return st, box, nil
}

func cmdInit(cfg config) error {
	if err := os.MkdirAll(cfg.dataDir, 0o700); err != nil {
		return err
	}
	if err := secret.WriteKeyFile(cfg.keyPath()); err != nil {
		if errors.Is(err, os.ErrExist) {
			fmt.Println("Schlüssel existiert bereits:", cfg.keyPath())
		} else {
			return err
		}
	} else {
		fmt.Println("Neuer Schlüssel angelegt:", cfg.keyPath())
		fmt.Println("WICHTIG: Diese Datei sicher sichern – ohne sie sind gespeicherte Postfach-Passwörter unbrauchbar.")
	}
	st, err := store.Open(cfg.dbPath())
	if err != nil {
		return err
	}
	defer st.Close()
	_ = os.Chmod(cfg.dbPath(), 0o600)
	fmt.Println("Datenbank bereit:", cfg.dbPath())
	return nil
}

func cmdServe(cfg config, log *slog.Logger) error {
	// Erster Start ohne "init" (z. B. Doppelklick unter Windows): Datenverzeichnis
	// und Schlüssel automatisch anlegen. Ein vorhandener Schlüssel wird nie ersetzt.
	if os.Getenv("HM_MASTER_KEY") == "" {
		if _, err := os.Stat(cfg.keyPath()); errors.Is(err, os.ErrNotExist) {
			if _, err := os.Stat(cfg.dbPath()); errors.Is(err, os.ErrNotExist) {
				log.Info("Erster Start – lege Datenverzeichnis an", "pfad", cfg.dataDir)
				if err := cmdInit(cfg); err != nil {
					return err
				}
			}
		}
	}
	// Nur ein Server je Datenordner (z. B. nicht Windows-Dienst und zusätzlich ein Fenster)
	if err := os.MkdirAll(cfg.dataDir, 0o700); err != nil {
		return err
	}
	unlock, err := instance.Lock(cfg.dataDir)
	if err != nil {
		if errors.Is(err, instance.ErrRunning) {
			return fmt.Errorf("%w.\nIm Browser öffnen: %s", err, runningHint(cfg))
		}
		return err
	}
	defer unlock()
	st, box, err := openAll(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	restart := false
	if os.Getenv(update.StopEnv) == "1" {
		// vom Windows-Dienst gestartet: Ende der Eingabe = sauber beenden
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); stop() }()
	}

	// Einstellungen aus der Oberfläche – Umgebungsvariablen haben Vorrang.
	syncer := imapx.NewSyncer(st, box, log)
	syncer.Interval = cfg.syncInterval
	if !cfg.syncLocked {
		if d, err := time.ParseDuration(st.Setting(ctx, web.SettingSyncInterval)); err == nil && d >= time.Minute {
			syncer.Interval = d
		}
	}
	syncer.AllowInsecure = cfg.allowInsecure
	// Mail-Archiv: vollständige Mails dauerhaft auf diesem Server
	if syncer.Archive, err = archive.Open(cfg.dataDir, box, st); err != nil {
		return fmt.Errorf("Mail-Archiv: %w", err)
	}
	pool := imapx.NewPool(st, box, cfg.allowInsecure)
	defer pool.Close()

	srv := web.New(web.Config{
		SecureCookies: cfg.secureCookies, TrustProxy: cfg.trustProxy,
		SessionIdle: cfg.sessionIdle, AllowInsecure: cfg.allowInsecure, SyncLocked: cfg.syncLocked,
		ForcePasswordLogin: cfg.passwordLogin,
		Update: web.UpdateOptions{
			DataDir: cfg.dataDir, Repo: os.Getenv("HM_UPDATE_REPO"), API: os.Getenv("HM_UPDATE_API"),
			// HM_SELF_UPDATE=0 (z. B. im Docker-Image): Updates nur anzeigen
			SelfUpdate: os.Getenv("HM_SELF_UPDATE") != "0",
			Restart:    func() { restart = true; stop() },
		},
		Service:  serviceControl(cfg),
		Shutdown: stop,
	}, st, box, pool, syncer, log)
	go srv.RunUpdates(ctx)
	go srv.RunAI(ctx)
	// Klartext aus älteren Versionen einmalig nachverschlüsseln (im Hintergrund)
	go func() {
		if n, err := st.EncryptExisting(ctx); err != nil {
			log.Error("Nachverschlüsseln fehlgeschlagen", "err", err)
		} else if n > 0 {
			log.Info("Vorschautexte und Notizen verschlüsselt", "eintraege", n)
		}
	}()
	go syncer.Run(ctx) // erst jetzt: Server hat die Liste bekannter Absender geladen
	tlsm, err := setupTLS(ctx, cfg, st, log)
	if err != nil {
		return err
	}
	lst := web.NewListener(srv.Handler(), log)
	lst.Locked = cfg.listenLocked
	lst.TLS, lst.TrustProxy = tlsm, cfg.trustProxy
	srv.AttachListener(lst)
	if err := startListener(ctx, cfg, st, lst, log); err != nil {
		return err
	}

	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				st.PurgeSessions(ctx, 7*24*time.Hour)
				st.PurgeComposeDrafts(ctx, 30*24*time.Hour)
			}
		}
	}()
	if !cfg.secureCookies {
		log.Warn("HM_INSECURE_COOKIES=1: Cookies ohne Secure-Flag – nur für lokale Tests verwenden!")
	}
	url := "http://" + localAddr(lst.Addr())
	log.Info("HotelMail läuft", "adresse", url, "version", version.Version)
	if n := networkURLs(lst); len(n) > 0 {
		log.Info("im Netzwerk erreichbar", "adressen", strings.Join(n, "  "))
	}
	if n, err := st.CountUsers(ctx); err == nil && n == 0 {
		code := srv.EnableSetup()
		fmt.Fprintf(os.Stderr, "\n  ┌──────────────────────────────────────────────────┐\n"+
			"  │  ERSTEINRICHTUNG                                 │\n"+
			"  │  Im Browser öffnen: %-29s│\n"+
			"  │  Einrichtungscode:  %-29s│\n"+
			"  └──────────────────────────────────────────────────┘\n\n", url, code)
	}
	err = lst.Wait(ctx)
	// Beenden darf nie hängen (Docker/Synology erzwingen sonst nach 10 s den Abbruch):
	// hängt etwas (z. B. eine IMAP-Verbindung), wird nach shutdownLimit hart beendet.
	// SQLite ist dabei durch das Journal geschützt.
	go func() {
		time.Sleep(shutdownLimit)
		log.Warn("Beenden dauert zu lange – wird jetzt erzwungen")
		if restart {
			os.Exit(update.RestartCode)
		}
		os.Exit(0)
	}()
	if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	log.Info("HotelMail beendet")
	if restart {
		return errRestart
	}
	return nil
}

func cmdSync(cfg config, log *slog.Logger) error {
	st, box, err := openAll(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s := imapx.NewSyncer(st, box, log)
	s.AllowInsecure = cfg.allowInsecure
	if s.Archive, err = archive.Open(cfg.dataDir, box, st); err != nil {
		return fmt.Errorf("Mail-Archiv: %w", err)
	}
	accs, err := st.Accounts(ctx)
	if err != nil {
		return err
	}
	for _, a := range accs {
		start := time.Now()
		log.Info("Abgleich startet", "konto", a.Name)
		if err := s.SyncAccount(ctx, a); err != nil {
			return fmt.Errorf("%s: %w", a.Name, err)
		}
		log.Info("Abgleich fertig", "konto", a.Name, "dauer", time.Since(start).Round(time.Second))
	}
	return nil
}

func readSecret(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func readNewPassword() (string, error) {
	pw, err := readSecret("Passwort: ")
	if err != nil {
		return "", err
	}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		pw2, err := readSecret("Passwort wiederholen: ")
		if err != nil {
			return "", err
		}
		if pw != pw2 {
			return "", errors.New("Passwörter stimmen nicht überein")
		}
	}
	return pw, nil
}

func cmdUser(cfg config, args []string) error {
	if len(args) == 0 {
		usage()
	}
	fs := flag.NewFlagSet("user", flag.ExitOnError)
	name := fs.String("name", "", "Benutzername")
	display := fs.String("display", "", "Anzeigename (z. B. für Signaturen)")
	admin := fs.Bool("admin", false, "Administrator")
	_ = fs.Parse(args[1:])
	st, err := store.Open(cfg.dbPath())
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	switch args[0] {
	case "add":
		if *name == "" {
			return errors.New("-name fehlt")
		}
		if *display == "" {
			*display = *name
		}
		pw, err := readNewPassword()
		if err != nil {
			return err
		}
		hash, err := auth.HashPassword(pw)
		if err != nil {
			return err
		}
		role := "user"
		if *admin {
			role = "admin"
		}
		id, err := st.CreateUser(ctx, strings.ToLower(*name), *display, hash, role)
		if err != nil {
			return err
		}
		// über die Befehlszeile angelegt: Zugriff auf alle Firmenpostfächer
		// (feiner einstellbar unter Einstellungen → Benutzer)
		if err := st.GrantAllAccounts(ctx, id); err != nil {
			return err
		}
		fmt.Println("Benutzer angelegt:", *name, "("+role+")")
	case "passwd":
		u, err := st.UserByName(ctx, *name)
		if err != nil {
			return fmt.Errorf("Benutzer %q: %w", *name, err)
		}
		pw, err := readNewPassword()
		if err != nil {
			return err
		}
		hash, err := auth.HashPassword(pw)
		if err != nil {
			return err
		}
		if err := st.SetPassword(ctx, u.ID, hash); err != nil {
			return err
		}
		fmt.Println("Passwort geändert, alle Sitzungen beendet.")
	case "list":
		us, err := st.ListUsers(ctx)
		if err != nil {
			return err
		}
		for _, u := range us {
			fmt.Printf("%-20s %-30s %s\n", u.Username, u.DisplayName, u.Role)
		}
	default:
		usage()
	}
	return nil
}

func cmdAccount(cfg config, args []string) error {
	if len(args) == 0 {
		usage()
	}
	st, box, err := openAll(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	switch args[0] {
	case "add":
		fs := flag.NewFlagSet("account add", flag.ExitOnError)
		a := &store.Account{}
		fs.StringVar(&a.Name, "name", "", "Anzeigename des Postfachs")
		fs.StringVar(&a.Email, "email", "", "E-Mail-Adresse")
		fs.StringVar(&a.IMAPHost, "imap-host", "", "IMAP-Server")
		fs.IntVar(&a.IMAPPort, "imap-port", 993, "IMAP-Port")
		fs.StringVar(&a.IMAPSecurity, "imap-security", "tls", "tls | starttls | none")
		fs.StringVar(&a.IMAPUser, "imap-user", "", "IMAP-Benutzer")
		fs.StringVar(&a.SMTPHost, "smtp-host", "", "SMTP-Server")
		fs.IntVar(&a.SMTPPort, "smtp-port", 465, "SMTP-Port (465 = TLS, 587 = STARTTLS)")
		fs.StringVar(&a.SMTPSecurity, "smtp-security", "tls", "tls | starttls | none")
		fs.StringVar(&a.SMTPUser, "smtp-user", "", "SMTP-Benutzer (Standard: IMAP-Benutzer)")
		_ = fs.Parse(args[1:])
		if a.Name == "" || a.IMAPHost == "" || a.IMAPUser == "" {
			return errors.New("-name, -imap-host und -imap-user sind erforderlich")
		}
		pw, err := readSecret("IMAP-Passwort: ")
		if err != nil {
			return err
		}
		a.IMAPPass = box.Seal(pw)
		if a.SMTPHost != "" {
			if a.SMTPUser == "" {
				a.SMTPUser = a.IMAPUser
			}
			// gleiches Passwort für SMTP (bei Plesk üblich)
			a.SMTPPass = box.Seal(pw)
		}
		fmt.Fprintln(os.Stderr, "Verbindung wird getestet …")
		c, err := imapx.Dial(a, box, cfg.allowInsecure)
		if err != nil {
			return fmt.Errorf("Verbindungstest fehlgeschlagen: %w", err)
		}
		_ = c.Logout().Wait()
		c.Close()
		id, err := st.CreateAccount(ctx, a)
		if err != nil {
			return err
		}
		if err := st.GrantAccountToAll(ctx, id); err != nil { // alle Mitarbeiter dürfen es sehen
			return err
		}
		fmt.Printf("Postfach angelegt (ID %d). Erstabgleich mit 'hotelmail sync' oder automatisch beim Start von 'serve'.\n", id)
	case "list":
		accs, err := st.Accounts(ctx)
		if err != nil {
			return err
		}
		for _, a := range accs {
			last := "nie"
			if a.LastSync > 0 {
				last = time.Unix(a.LastSync, 0).Format("02.01.2006 15:04")
			}
			fmt.Printf("%d  %-20s %s@%s  letzter Abgleich: %s %s\n", a.ID, a.Name, a.IMAPUser, a.IMAPHost, last, a.LastError)
		}
	default:
		usage()
	}
	return nil
}
