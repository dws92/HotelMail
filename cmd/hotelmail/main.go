// HotelMail – schlanker, webbasierter IMAP-Client mit schneller Volltextsuche.
//
//	hotelmail init                         Datenverzeichnis + Schlüssel anlegen
//	hotelmail user add -name max -display "Max Muster" [-admin]
//	hotelmail user passwd -name max
//	hotelmail account add -name "Hotel" -email info@hotel.de -imap-host mail.hotel.de -imap-user info@hotel.de -smtp-host mail.hotel.de
//	hotelmail sync                         einmaliger Abgleich (z. B. für den Erstimport)
//	hotelmail serve                        Webserver starten
//	hotelmail version                      Versionsnummer anzeigen
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"hotelmail/internal/auth"
	"hotelmail/internal/imapx"
	"hotelmail/internal/secret"
	"hotelmail/internal/store"
	"hotelmail/internal/update"
	"hotelmail/internal/version"
	"hotelmail/internal/web"
)

// errRestart: Server wurde für einen Neustart beendet (nach einem Update).
var errRestart = errors.New("Neustart")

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
		// Der Starter startet den eigentlichen Server als eigenen Prozess – so kann
		// nach einem Update neu gestartet werden (siehe internal/update).
		if !update.Supervised() && os.Getenv("HM_NO_LAUNCHER") != "1" {
			exitPause(update.Supervise(cfg.dataDir, version.Version, os.Args[1:], log))
		}
		err = cmdServe(cfg, log)
		if errors.Is(err, errRestart) {
			os.Exit(update.RestartCode)
		}
	case "sync":
		err = cmdSync(cfg, log)
	case "version":
		fmt.Println("HotelMail", version.Version)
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
  sync               einmaliger Abgleich aller Postfächer
  user add           Benutzer anlegen   (-name, -display, -admin)
  user passwd        Passwort ändern    (-name)
  user list          Benutzer anzeigen
  account add        Postfach anlegen   (siehe 'hotelmail account add -h')
  account list       Postfächer anzeigen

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
	st, box, err := openAll(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	restart := false

	// Einstellungen aus der Oberfläche – Umgebungsvariablen haben Vorrang.
	syncer := imapx.NewSyncer(st, box, log)
	syncer.Interval = cfg.syncInterval
	if !cfg.syncLocked {
		if d, err := time.ParseDuration(st.Setting(ctx, web.SettingSyncInterval)); err == nil && d >= time.Minute {
			syncer.Interval = d
		}
	}
	syncer.AllowInsecure = cfg.allowInsecure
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
	}, st, box, pool, syncer, log)
	go srv.RunUpdates(ctx)
	// Klartext aus älteren Versionen einmalig nachverschlüsseln (im Hintergrund)
	go func() {
		if n, err := st.EncryptExisting(ctx); err != nil {
			log.Error("Nachverschlüsseln fehlgeschlagen", "err", err)
		} else if n > 0 {
			log.Info("Vorschautexte und Notizen verschlüsselt", "eintraege", n)
		}
	}()
	go syncer.Run(ctx) // erst jetzt: Server hat die Liste bekannter Absender geladen
	lst := web.NewListener(srv.Handler(), log)
	lst.Locked = cfg.listenLocked
	srv.AttachListener(lst)

	addr := cfg.listen
	if !cfg.listenLocked {
		if a, err := web.NormalizeAddr(st.Setting(ctx, web.SettingListen)); err == nil {
			addr = a
		}
	}
	if err := lst.Start(addr); err != nil {
		if !cfg.listenLocked && addr != cfg.listen {
			// gespeicherter Port belegt -> Standard nehmen, damit man wieder hineinkommt
			log.Warn("gespeicherte Adresse nicht verfügbar, nutze Standard", "adresse", addr, "err", err)
			addr = cfg.listen
			err = lst.Start(addr)
		}
		if err != nil {
			hint := "HM_LISTEN=127.0.0.1:8090 ./hotelmail"
			if runtime.GOOS == "windows" {
				hint = "in der Eingabeaufforderung im Programmordner: set HM_LISTEN=127.0.0.1:8090 und danach das Programm erneut starten"
			}
			return fmt.Errorf("Port nicht verfügbar (%s): %w\nAnderen Port wählen, z. B. %s", addr, err, hint)
		}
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
			}
		}
	}()
	if !cfg.secureCookies {
		log.Warn("HM_INSECURE_COOKIES=1: Cookies ohne Secure-Flag – nur für lokale Tests verwenden!")
	}
	url := "http://" + strings.Replace(lst.Addr(), "0.0.0.0", "127.0.0.1", 1)
	log.Info("HotelMail läuft", "adresse", url, "version", version.Version)
	if n, err := st.CountUsers(ctx); err == nil && n == 0 {
		code := srv.EnableSetup()
		fmt.Fprintf(os.Stderr, "\n  ┌──────────────────────────────────────────────────┐\n"+
			"  │  ERSTEINRICHTUNG                                 │\n"+
			"  │  Im Browser öffnen: %-29s│\n"+
			"  │  Einrichtungscode:  %-29s│\n"+
			"  └──────────────────────────────────────────────────┘\n\n", url, code)
	}
	if err := lst.Wait(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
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
