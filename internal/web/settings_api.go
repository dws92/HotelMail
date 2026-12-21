package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hotelmail/internal/auth"
	"hotelmail/internal/imapx"
	"hotelmail/internal/smtpx"
	"hotelmail/internal/store"
)

// Schlüssel in der Einstellungstabelle
const (
	SettingListen       = "listen"
	SettingSyncInterval = "sync_interval"
)

// AttachListener verbindet den Server mit dem Listener, damit der Port in
// den Einstellungen geändert werden kann.
func (s *Server) AttachListener(l *Listener) { s.lst = l; s.tlsm = l.TLS }

// EnableSetup schaltet die Ersteinrichtung im Browser frei (nur solange es
// noch keinen Benutzer gibt). Der Code steht nur in der Konsole/im Protokoll –
// so kann niemand aus dem Netzwerk einer frischen Installation zuvorkommen.
func (s *Server) EnableSetup() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	code := make([]byte, 0, 9)
	for i, c := range b {
		if i == 4 {
			code = append(code, '-')
		}
		code = append(code, alphabet[int(c)%len(alphabet)])
	}
	s.setupMu.Lock()
	s.setupCode = string(code)
	s.setupMu.Unlock()
	return s.setupCode
}

func (s *Server) setupNeeded(ctx context.Context) bool {
	s.setupMu.Lock()
	code := s.setupCode
	s.setupMu.Unlock()
	if code == "" {
		return false
	}
	n, err := s.st.CountUsers(ctx)
	return err == nil && n == 0
}

// handleInfo: öffentlich, nur was die Anmeldeseite braucht.
func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	// Standardfarben, damit schon die Anmeldeseite im Hausdesign erscheint
	ctx := r.Context()
	oc := s.oidcConfig(ctx)
	login := map[string]any{"password": s.passwordLoginAllowed(ctx), "oidc": oc.Enabled, "oidcButton": oc.button(),
		"pin": s.isLocal(r, s.localConfig(ctx))}
	writeJSON(w, map[string]any{"setup": s.setupNeeded(ctx), "secureCookies": s.cfg.SecureCookies, "theme": s.defaultTheme(r),
		"brand": s.brand(ctx), "login": login})
}

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code        string `json:"code"`
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		Password    string `json:"password"`
	}
	if err := readJSON(w, r, &in, 4096); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	ip := s.clientIP(r)
	if s.ipLim.Blocked(ip) {
		httpError(w, http.StatusTooManyRequests, "Zu viele Fehlversuche – bitte 15 Minuten warten.")
		return
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if s.setupCode == "" {
		httpError(w, http.StatusForbidden, "Die Einrichtung ist bereits abgeschlossen.")
		return
	}
	got := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(in.Code), " ", ""))
	if subtle.ConstantTimeCompare([]byte(got), []byte(s.setupCode)) != 1 {
		s.authFailed(r, "einrichtung", ip, "", nil, "")
		s.st.Audit(r.Context(), 0, "setup.failed", "", ip)
		httpError(w, http.StatusForbidden, "Einrichtungscode falsch – er steht im Konsolenfenster von HotelMail.")
		return
	}
	if n, err := s.st.CountUsers(r.Context()); err != nil || n > 0 {
		s.setupCode = ""
		httpError(w, http.StatusForbidden, "Die Einrichtung ist bereits abgeschlossen.")
		return
	}
	username := strings.ToLower(strings.TrimSpace(in.Username))
	display := strings.TrimSpace(in.DisplayName)
	if !usernameRe.MatchString(username) {
		httpError(w, http.StatusBadRequest, "Benutzername: 2–32 Zeichen, nur a–z, 0–9, Punkt, Minus, Unterstrich")
		return
	}
	if display == "" {
		display = username
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	id, err := s.st.CreateUser(r.Context(), username, display, hash, "admin")
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.setupCode = ""
	s.st.Audit(r.Context(), id, "setup.admin", username, ip)
	s.log.Info("Ersteinrichtung abgeschlossen", "admin", username)
	if err := s.startSession(w, r, id, false); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// --- eigenes Passwort ------------------------------------------------------------

func (s *Server) handleOwnPassword(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var in struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if err := readJSON(w, r, &in, 4096); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	key := strings.ToLower(u.Username)
	if s.userLim.Blocked(key) {
		httpError(w, http.StatusTooManyRequests, "Zu viele Fehlversuche – bitte 15 Minuten warten.")
		return
	}
	if ok, _ := auth.VerifyPassword(in.Old, u.PasswordHash()); !ok && u.PasswordHash() != "" {
		s.userLim.Fail(key)
		httpError(w, http.StatusForbidden, "Bisheriges Passwort ist falsch")
		return
	}
	hash, err := auth.HashPassword(in.New)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	// beendet alle Sitzungen (auch auf anderen Geräten) – diese hier wird neu angelegt
	if err := s.st.SetPassword(r.Context(), u.ID, hash); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), u.ID, "password.changed", "", s.clientIP(r))
	if err := s.startSession(w, r, u.ID, u.SessionLocal); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// --- Benutzerverwaltung (Admin) ------------------------------------------------

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	us, err := s.st.ListUsersAdmin(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if us == nil {
		us = []store.AdminUser{}
	}
	writeJSON(w, us)
}

type userIn struct {
	Username    string   `json:"username"`
	DisplayName string   `json:"displayName"`
	Role        string   `json:"role"`
	Disabled    bool     `json:"disabled"`
	Password    string   `json:"password"`
	PIN         string   `json:"pin"` // beim Anlegen: PIN fürs Hotelnetz (dann ist das Passwort freiwillig)
	Position    string   `json:"position"`
	Phone       string   `json:"phone"`
	Email       string   `json:"email"`
	AccountIDs  *[]int64 `json:"accountIds"` // freigeschaltete Firmenpostfächer (nil = unverändert)
}

func (in *userIn) clean() error {
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	in.Position = strings.TrimSpace(in.Position)
	in.Phone = strings.TrimSpace(in.Phone)
	in.Email = strings.TrimSpace(in.Email)
	if in.DisplayName == "" || len(in.DisplayName) > 100 || len(in.Position) > 100 || len(in.Phone) > 50 {
		return errors.New("Name fehlt oder Angaben zu lang")
	}
	if in.Role != "admin" && in.Role != "user" {
		return errors.New("ungültige Rolle")
	}
	if in.Email != "" {
		a, err := mail.ParseAddress(in.Email)
		if err != nil {
			return errors.New("ungültige E-Mail-Adresse")
		}
		in.Email = a.Address
	}
	return nil
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var in userIn
	if err := readJSON(w, r, &in, 4096); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	in.Username = strings.ToLower(strings.TrimSpace(in.Username))
	if !usernameRe.MatchString(in.Username) {
		httpError(w, http.StatusBadRequest, "Benutzername: 2–32 Zeichen, nur a–z, 0–9, Punkt, Minus, Unterstrich")
		return
	}
	if err := in.clean(); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Ohne Passwort nur mit PIN: so ein Benutzer kann sich ausschließlich im Hotelnetz anmelden.
	if in.Password == "" && in.PIN == "" {
		httpError(w, http.StatusBadRequest, "Bitte ein Passwort oder eine PIN angeben.")
		return
	}
	var hash, pinHash string
	var err error
	if in.Password != "" {
		if hash, err = auth.HashPassword(in.Password); err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.PIN != "" {
		if pinHash, err = auth.HashPIN(in.PIN); err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if _, err := s.st.UserByName(r.Context(), in.Username); err == nil {
		httpError(w, http.StatusConflict, "Diesen Benutzernamen gibt es schon")
		return
	}
	id, err := s.st.CreateUser(r.Context(), in.Username, in.DisplayName, hash, in.Role)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.st.UpdateProfile(r.Context(), id, in.DisplayName, in.Position, in.Phone, in.Email); err != nil {
		s.internalError(w, r, err)
		return
	}
	if in.AccountIDs != nil {
		if err := s.st.SetUserAccounts(r.Context(), id, *in.AccountIDs); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if pinHash != "" {
		if err := s.st.SetPIN(r.Context(), id, pinHash); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "user.create", in.Username+" ("+in.Role+")", s.clientIP(r))
	writeJSON(w, map[string]any{"id": id})
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	var in userIn
	if err := readJSON(w, r, &in, 4096); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if err := in.clean(); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	me := userFrom(r)
	if id == me.ID && (in.Disabled || in.Role != "admin") {
		httpError(w, http.StatusBadRequest, "Sie können sich nicht selbst sperren oder die Admin-Rechte entziehen")
		return
	}
	err = s.st.UpdateUser(r.Context(), id, in.DisplayName, in.Role, in.Disabled, in.Position, in.Phone, in.Email)
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpError(w, http.StatusNotFound, "Benutzer nicht gefunden")
		return
	case errors.Is(err, store.ErrLastAdmin):
		httpError(w, http.StatusBadRequest, "Es muss mindestens ein aktiver Administrator bleiben")
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	if in.AccountIDs != nil {
		if err := s.st.SetUserAccounts(r.Context(), id, *in.AccountIDs); err != nil {
			s.internalError(w, r, err)
			return
		}
		s.st.Audit(r.Context(), me.ID, "user.access", fmt.Sprintf("#%d %v", id, *in.AccountIDs), s.clientIP(r))
	}
	s.st.Audit(r.Context(), me.ID, "user.update", fmt.Sprintf("#%d role=%s disabled=%v", id, in.Role, in.Disabled), s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &in, 4096); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if _, err := s.st.UserByID(r.Context(), id); err != nil {
		httpError(w, http.StatusNotFound, "Benutzer nicht gefunden")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.st.SetPassword(r.Context(), id, hash); err != nil {
		s.internalError(w, r, err)
		return
	}
	me := userFrom(r)
	s.st.Audit(r.Context(), me.ID, "user.password_reset", fmt.Sprintf("#%d", id), s.clientIP(r))
	if id == me.ID {
		_ = s.startSession(w, r, me.ID, me.SessionLocal)
	}
	writeJSON(w, map[string]any{"ok": true})
}

// --- Postfächer (Admin) --------------------------------------------------------

type accountView struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	Email        string  `json:"email"`
	IMAPHost     string  `json:"imapHost"`
	IMAPPort     int     `json:"imapPort"`
	IMAPSecurity string  `json:"imapSecurity"`
	IMAPUser     string  `json:"imapUser"`
	SMTPHost     string  `json:"smtpHost"`
	SMTPPort     int     `json:"smtpPort"`
	SMTPSecurity string  `json:"smtpSecurity"`
	SMTPUser     string  `json:"smtpUser"`
	LastSync     int64   `json:"lastSync"`
	LastError    string  `json:"lastError"`
	SMTPSamePass bool    `json:"smtpSamePass"`
	UserIDs      []int64 `json:"userIds,omitempty"` // Mitarbeiter mit Zugriff (nur Verwaltung)
}

func (s *Server) handleAdminAccounts(w http.ResponseWriter, r *http.Request) {
	accs, err := s.st.Accounts(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := []accountView{}
	for _, a := range accs {
		if a.OwnerID != 0 {
			continue // eigene Postfächer der Mitarbeiter gehen die Verwaltung nichts an
		}
		v := s.viewOf(a)
		v.UserIDs, _ = s.st.AccountUsers(r.Context(), a.ID)
		out = append(out, v)
	}
	writeJSON(w, map[string]any{"accounts": out, "ownAccounts": s.ownAccountsAllowed(r.Context())})
}

type accountIn struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	Email        string   `json:"email"`
	IMAPHost     string   `json:"imapHost"`
	IMAPPort     int      `json:"imapPort"`
	IMAPSecurity string   `json:"imapSecurity"`
	IMAPUser     string   `json:"imapUser"`
	IMAPPass     string   `json:"imapPass"`
	SMTPHost     string   `json:"smtpHost"`
	SMTPPort     int      `json:"smtpPort"`
	SMTPSecurity string   `json:"smtpSecurity"`
	SMTPUser     string   `json:"smtpUser"`
	SMTPPass     string   `json:"smtpPass"`
	SMTPSamePass bool     `json:"smtpSamePass"` // SMTP-Passwort = IMAP-Passwort (bei Plesk üblich)
	UserIDs      *[]int64 `json:"userIds"`      // Verwaltung: Mitarbeiter mit Zugriff (nil = unverändert)
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}$|^\[?[0-9a-fA-F:.]+\]?$`)

// toAccount prüft die Eingaben und baut das Konto. Bei bestehenden Konten
// bleiben leere Passwortfelder unverändert.
func (s *Server) toAccount(r *http.Request, in *accountIn) (*store.Account, error) {
	a := &store.Account{
		ID: in.ID, Name: strings.TrimSpace(in.Name), Email: strings.TrimSpace(in.Email),
		IMAPHost: strings.TrimSpace(in.IMAPHost), IMAPPort: in.IMAPPort, IMAPSecurity: in.IMAPSecurity, IMAPUser: strings.TrimSpace(in.IMAPUser),
		SMTPHost: strings.TrimSpace(in.SMTPHost), SMTPPort: in.SMTPPort, SMTPSecurity: in.SMTPSecurity, SMTPUser: strings.TrimSpace(in.SMTPUser),
	}
	if a.Name == "" || len(a.Name) > 100 {
		return nil, errors.New("Name des Postfachs fehlt")
	}
	if a.Email != "" {
		m, err := mail.ParseAddress(a.Email)
		if err != nil {
			return nil, errors.New("ungültige E-Mail-Adresse")
		}
		a.Email = m.Address
	}
	if !hostRe.MatchString(a.IMAPHost) || a.IMAPUser == "" {
		return nil, errors.New("IMAP-Server und Benutzer sind erforderlich")
	}
	if a.SMTPHost != "" && !hostRe.MatchString(a.SMTPHost) {
		return nil, errors.New("ungültiger SMTP-Server")
	}
	for _, p := range []int{a.IMAPPort, a.SMTPPort} {
		if p < 1 || p > 65535 {
			return nil, errors.New("ungültiger Port")
		}
	}
	for _, sec := range []string{a.IMAPSecurity, a.SMTPSecurity} {
		switch sec {
		case "tls", "starttls":
		case "none":
			if !s.cfg.AllowInsecure {
				return nil, errors.New("unverschlüsselte Verbindungen sind deaktiviert (HM_ALLOW_INSECURE_IMAP)")
			}
		default:
			return nil, errors.New("ungültige Verschlüsselung")
		}
	}
	if a.SMTPHost != "" && a.SMTPUser == "" {
		a.SMTPUser = a.IMAPUser
	}
	if in.IMAPPass != "" {
		a.IMAPPass = s.box.Seal(in.IMAPPass)
	}
	if in.SMTPPass != "" && !in.SMTPSamePass {
		a.SMTPPass = s.box.Seal(in.SMTPPass)
	}
	if a.ID != 0 {
		old, err := s.st.Account(r.Context(), a.ID)
		if err != nil || (old.OwnerID != 0 && old.OwnerID != userFrom(r).ID) {
			return nil, store.ErrNotFound
		}
		// für den Verbindungstest die gespeicherten Passwörter verwenden
		if a.IMAPPass == nil {
			a.IMAPPass = old.IMAPPass
		}
		if a.SMTPPass == nil {
			a.SMTPPass = old.SMTPPass
		}
	} else if a.IMAPPass == nil {
		return nil, errors.New("IMAP-Passwort fehlt")
	}
	if in.SMTPSamePass {
		a.SMTPPass = a.IMAPPass
	}
	return a, nil
}

// testAccount prüft IMAP und SMTP mit Zeitlimit; ein leerer String heißt "in Ordnung".
func (s *Server) testAccount(a *store.Account) (imapErr, smtpErr string) {
	run := func(fn func() error) string {
		ch := make(chan error, 1)
		go func() { ch <- fn() }()
		select {
		case err := <-ch:
			if err != nil {
				return err.Error()
			}
			return ""
		case <-time.After(30 * time.Second):
			return "Zeitüberschreitung – Server nicht erreichbar?"
		}
	}
	imapErr = run(func() error {
		c, err := imapx.Dial(a, s.box, s.cfg.AllowInsecure)
		if err != nil {
			return err
		}
		_ = c.Logout().Wait()
		return c.Close()
	})
	if a.SMTPHost != "" {
		smtpErr = run(func() error { return smtpx.Test(a, s.box, s.cfg.AllowInsecure) })
	}
	return
}

func (s *Server) handleTestAccount(w http.ResponseWriter, r *http.Request) {
	var in accountIn
	if err := readJSON(w, r, &in, 8192); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	a, err := s.toAccount(r, &in)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	ie, se := s.testAccount(a)
	writeJSON(w, map[string]any{"imap": ie, "smtp": se, "smtpConfigured": a.SMTPHost != ""})
}

func (s *Server) handleSaveAccount(w http.ResponseWriter, r *http.Request) {
	var in accountIn
	if err := readJSON(w, r, &in, 8192); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	a, err := s.toAccount(r, &in)
	if err == nil && a.ID != 0 && !s.companyAccount(r, a.ID) {
		err = store.ErrNotFound // eigene Postfächer werden unter „Meine Postfächer“ gepflegt
	}
	if errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Ohne funktionierenden IMAP-Zugang wird nicht gespeichert. Ein SMTP-Fehler
	// wird nur gemeldet (Versand lässt sich später korrigieren).
	ie, se := s.testAccount(a)
	if ie != "" {
		httpError(w, http.StatusBadRequest, "IMAP-Verbindung fehlgeschlagen: "+ie)
		return
	}
	me := userFrom(r)
	if a.ID == 0 {
		if a.ID, err = s.st.CreateAccount(r.Context(), a); err != nil {
			s.internalError(w, r, err)
			return
		}
		s.st.Audit(r.Context(), me.ID, "account.create", a.Name, s.clientIP(r))
	} else {
		if in.IMAPPass == "" {
			a.IMAPPass = nil // unverändert lassen
		}
		if in.SMTPPass == "" && !in.SMTPSamePass {
			a.SMTPPass = nil
		}
		if err := s.st.UpdateAccount(r.Context(), a); err != nil {
			s.internalError(w, r, err)
			return
		}
		s.pool.Forget(a.ID)
		s.st.Audit(r.Context(), me.ID, "account.update", a.Name, s.clientIP(r))
	}
	if in.UserIDs != nil {
		if err := s.st.SetAccountUsers(r.Context(), a.ID, *in.UserIDs); err != nil {
			s.internalError(w, r, err)
			return
		}
		s.st.Audit(r.Context(), me.ID, "account.access", fmt.Sprintf("%s: %v", a.Name, *in.UserIDs), s.clientIP(r))
	}
	s.syncer.Trigger()
	writeJSON(w, map[string]any{"id": a.ID, "smtp": se})
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	if !s.companyAccount(r, id) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	s.pool.Forget(id)
	if err := s.st.DeleteAccount(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.cache.clear()
	s.st.Audit(r.Context(), userFrom(r).ID, "account.delete", fmt.Sprintf("#%d", id), s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}

// --- System: Port und Abgleich ------------------------------------------------

func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{
		"listen": "", "listenLocked": true, "syncMinutes": int(s.syncer.CurrentInterval().Minutes()),
		"syncLocked": s.cfg.SyncLocked, "secureCookies": s.cfg.SecureCookies, "trustProxy": s.cfg.TrustProxy,
	}
	if s.lst != nil {
		out["listen"] = s.lst.Addr()
		out["listenLocked"] = s.lst.Locked
		out["scheme"] = s.lst.Scheme()
	}
	host, _ := os.Hostname()
	out["hostname"] = strings.ToLower(host)
	out["ips"] = LocalIPs()
	writeJSON(w, out)
}

func (s *Server) handleSaveSystem(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Listen      string `json:"listen"`
		SyncMinutes int    `json:"syncMinutes"`
	}
	if err := readJSON(w, r, &in, 4096); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	me := userFrom(r)
	ip := s.clientIP(r)
	if !s.cfg.SyncLocked && in.SyncMinutes != 0 {
		if in.SyncMinutes < 1 || in.SyncMinutes > 1440 {
			httpError(w, http.StatusBadRequest, "Abgleich: 1 bis 1440 Minuten")
			return
		}
		d := time.Duration(in.SyncMinutes) * time.Minute
		if d != s.syncer.CurrentInterval() {
			if err := s.st.SetSetting(r.Context(), SettingSyncInterval, d.String()); err != nil {
				s.internalError(w, r, err)
				return
			}
			s.syncer.SetInterval(d)
			s.st.Audit(r.Context(), me.ID, "settings.sync_interval", d.String(), ip)
		}
	}
	changed := false
	if in.Listen != "" && s.lst != nil && !s.lst.Locked {
		addr, err := NormalizeAddr(in.Listen)
		if err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
		if addr != s.lst.Addr() {
			if err := s.lst.Rebind(addr); err != nil {
				msg := err.Error()
				var opErr *net.OpError
				if errors.As(err, &opErr) {
					msg = "Port " + portOf(addr) + " ist belegt oder nicht erlaubt (Ports unter 1024 brauchen Administratorrechte)"
				}
				httpError(w, http.StatusBadRequest, msg)
				return
			}
			if err := s.st.SetSetting(r.Context(), SettingListen, addr); err != nil {
				s.internalError(w, r, err)
				return
			}
			s.st.Audit(r.Context(), me.ID, "settings.listen", addr, ip)
			changed = true
		}
	}
	listen := ""
	if s.lst != nil {
		listen = s.lst.Addr()
	}
	writeJSON(w, map[string]any{"ok": true, "listen": listen, "port": portOf(listen), "moved": changed})
}

func portOf(addr string) string {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	if _, err := strconv.Atoi(p); err != nil {
		return ""
	}
	return p
}
