package web

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"hotelmail/internal/store"
)

// Eigene Postfächer: Jeder Mitarbeiter kann private Postfächer hinterlegen
// (z. B. persönliche Adresse vorname@hotel.de). Nur er selbst sieht sie –
// auch Administratoren nicht. Team-Funktionen (Notizen, Zuständigkeit) gibt
// es dort nicht. Der Administrator kann das Anlegen abschalten.
const SettingOwnAccounts = "own_accounts" // "0" = Mitarbeiter dürfen keine eigenen Postfächer anlegen

func (s *Server) ownAccountsAllowed(ctx context.Context) bool {
	return s.st.Setting(ctx, SettingOwnAccounts) != "0"
}

func (s *Server) viewOf(a *store.Account) accountView {
	v := accountView{a.ID, a.Name, a.Email, a.IMAPHost, a.IMAPPort, a.IMAPSecurity, a.IMAPUser,
		a.SMTPHost, a.SMTPPort, a.SMTPSecurity, a.SMTPUser, a.LastSync, a.LastError, false, nil}
	// nur ob beide Passwörter gleich sind – die Passwörter selbst verlassen den Server nie
	ip, err1 := s.box.Open(a.IMAPPass)
	sp, err2 := s.box.Open(a.SMTPPass)
	v.SMTPSamePass = err1 == nil && (len(a.SMTPPass) == 0 || (err2 == nil && subtle.ConstantTimeCompare([]byte(ip), []byte(sp)) == 1))
	return v
}

func (s *Server) myAccounts(ctx context.Context, userID int64) ([]*store.Account, error) {
	all, err := s.st.Accounts(ctx)
	if err != nil {
		return nil, err
	}
	var out []*store.Account
	for _, a := range all {
		if a.OwnerID == userID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (s *Server) handleMyAccounts(w http.ResponseWriter, r *http.Request) {
	accs, err := s.myAccounts(r.Context(), userFrom(r).ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := []accountView{}
	for _, a := range accs {
		out = append(out, s.viewOf(a))
	}
	writeJSON(w, map[string]any{"accounts": out, "allowed": s.ownAccountsAllowed(r.Context())})
}

// Erlaubte Ports für eigene Postfächer: übliche Mail-Ports. Verhindert, dass
// über den Verbindungstest beliebige Dienste im Netz abgefragt werden.
var (
	personalIMAPPorts = map[int]bool{993: true, 143: true}
	personalSMTPPorts = map[int]bool{465: true, 587: true, 25: true}
)

// checkPersonalHost: keine Verbindungen zu diesem Rechner selbst, ins interne
// Netz (192.168.x.x, 10.x.x.x …) oder zu internen Adressen von Cloud-Anbietern
// (169.254.x.x) – eigene Postfächer liegen bei Mail-Anbietern im Internet.
// Postfächer im Hausnetz richtet ein Administrator als Firmenpostfach ein.
func checkPersonalHost(ctx context.Context, host string) error {
	if host == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, strings.Trim(host, "[]"))
	if err != nil {
		return fmt.Errorf("Server „%s“ nicht gefunden.", host)
	}
	for _, ip := range ips {
		if ip.IP.IsLoopback() || ip.IP.IsPrivate() || ip.IP.IsLinkLocalUnicast() || ip.IP.IsLinkLocalMulticast() || ip.IP.IsUnspecified() || ip.IP.IsMulticast() {
			return fmt.Errorf("Server „%s“ ist für eigene Postfächer nicht erlaubt.", host)
		}
	}
	return nil
}

// personalAccount prüft Eingaben eines eigenen Postfachs (strenger als bei Firmenpostfächern).
func (s *Server) personalAccount(r *http.Request, in *accountIn) (*store.Account, error) {
	u := userFrom(r)
	if in.ID != 0 {
		old, err := s.st.Account(r.Context(), in.ID)
		if err != nil || old.OwnerID != u.ID {
			return nil, store.ErrNotFound
		}
	} else if !s.ownAccountsAllowed(r.Context()) {
		return nil, errors.New("Eigene Postfächer sind in dieser Firma abgeschaltet.")
	}
	a, err := s.toAccount(r, in)
	if err != nil {
		return nil, err
	}
	if a.IMAPSecurity == "none" || (a.SMTPHost != "" && a.SMTPSecurity == "none") {
		return nil, errors.New("Eigene Postfächer nur mit verschlüsselter Verbindung (SSL/TLS oder STARTTLS).")
	}
	if !personalIMAPPorts[a.IMAPPort] || (a.SMTPHost != "" && !personalSMTPPorts[a.SMTPPort]) {
		return nil, errors.New("Bitte die üblichen Ports verwenden: IMAP 993 oder 143, SMTP 465, 587 oder 25.")
	}
	for _, h := range []string{a.IMAPHost, a.SMTPHost} {
		if err := checkPersonalHost(r.Context(), h); err != nil {
			return nil, err
		}
	}
	a.OwnerID = u.ID
	return a, nil
}

func (s *Server) handleTestMyAccount(w http.ResponseWriter, r *http.Request) {
	var in accountIn
	if err := readJSON(w, r, &in, 8192); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if ip := s.clientIP(r); s.ipLim.Blocked(ip) {
		httpError(w, http.StatusTooManyRequests, "Zu viele Versuche – bitte 15 Minuten warten.")
		return
	}
	a, err := s.personalAccount(r, &in)
	if errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	ie, se := s.testAccount(a)
	if ie != "" {
		s.ipLim.Fail(s.clientIP(r)) // bremst das Durchprobieren von Servern
	}
	writeJSON(w, map[string]any{"imap": ie, "smtp": se, "smtpConfigured": a.SMTPHost != ""})
}

func (s *Server) handleSaveMyAccount(w http.ResponseWriter, r *http.Request) {
	var in accountIn
	if err := readJSON(w, r, &in, 8192); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if ip := s.clientIP(r); s.ipLim.Blocked(ip) {
		httpError(w, http.StatusTooManyRequests, "Zu viele Versuche – bitte 15 Minuten warten.")
		return
	}
	if in.UserIDs != nil {
		httpError(w, http.StatusBadRequest, "Eigene Postfächer lassen sich nicht freigeben.")
		return
	}
	a, err := s.personalAccount(r, &in)
	if errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	ie, se := s.testAccount(a)
	if ie != "" {
		s.ipLim.Fail(s.clientIP(r))
		httpError(w, http.StatusBadRequest, "IMAP-Verbindung fehlgeschlagen: "+ie)
		return
	}
	ctx := r.Context()
	u := userFrom(r)
	if a.ID == 0 {
		if a.ID, err = s.st.CreateAccount(ctx, a); err != nil {
			s.internalError(w, r, err)
			return
		}
		// Absender anlegen: Name des Mitarbeiters, Signatur = Firmensignatur
		email := a.Email
		if email == "" && strings.Contains(a.IMAPUser, "@") {
			email = a.IMAPUser
		}
		if email != "" {
			_ = s.st.SaveIdentity(ctx, &store.Identity{AccountID: a.ID, UserID: u.ID, Name: u.DisplayName, Email: email, IsDefault: true})
		}
		s.st.Audit(ctx, u.ID, "account.own.create", a.Name, s.clientIP(r))
	} else {
		if in.IMAPPass == "" {
			a.IMAPPass = nil
		}
		if in.SMTPPass == "" && !in.SMTPSamePass {
			a.SMTPPass = nil
		}
		if err := s.st.UpdateAccount(ctx, a); err != nil {
			s.internalError(w, r, err)
			return
		}
		s.pool.Forget(a.ID)
		s.st.Audit(ctx, u.ID, "account.own.update", a.Name, s.clientIP(r))
	}
	s.syncer.Trigger()
	writeJSON(w, map[string]any{"id": a.ID, "smtp": se})
}

func (s *Server) handleDeleteMyAccount(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	u := userFrom(r)
	if a, err := s.st.Account(r.Context(), id); err != nil || a.OwnerID != u.ID {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	s.pool.Forget(id)
	if err := s.st.DeleteAccount(r.Context(), id); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.cache.clear()
	s.st.Audit(r.Context(), u.ID, "account.own.delete", fmt.Sprintf("#%d", id), s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}

// --- Verwaltung: Freischaltung ---------------------------------------------------

func (s *Server) handleSaveOwnAccountsPolicy(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Allowed bool `json:"allowed"`
	}
	if err := readJSON(w, r, &in, 256); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	v := "0"
	if in.Allowed {
		v = ""
	}
	if err := s.st.SetSetting(r.Context(), SettingOwnAccounts, v); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "settings.own_accounts", fmt.Sprint(in.Allowed), s.clientIP(r))
	writeJSON(w, map[string]any{"allowed": in.Allowed})
}

func (s *Server) handleUserAccounts(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	ids, err := s.st.UserAccounts(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"accountIds": ids})
}

func (s *Server) handleAccountUsers(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil || !s.companyAccount(r, id) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	ids, err := s.st.AccountUsers(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"userIds": ids})
}
