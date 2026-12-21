package web

// Anmeldung mit PIN im Hotelnetz.
//
// Im eigenen Netz (z. B. 192.168.1.0/24) wählen Mitarbeiter auf der
// Anmeldeseite ihren Namen aus einer Liste und geben ihre PIN ein – ohne
// Authelia und ohne Passwort. Von außen gibt es weder die Liste noch die PIN.
//
// Sicherheitsregeln:
//   - „Im Hotelnetz“ heißt: die Absenderadresse liegt in einem der eingetragenen
//     internen Netze. Hinter einem Reverse-Proxy (HM_TRUST_PROXY) zählt dessen
//     Angabe (X-Real-IP) nur, wenn die Verbindung selbst von einer internen
//     Adresse kommt – also wirklich vom Proxy.
//   - Mit PIN begonnene Sitzungen gelten nur im Hotelnetz. Kommt eine Anfrage
//     mit diesem Cookie von außen, endet die Sitzung sofort.
//   - Nach 5 falschen PINs ist der Benutzer 15 Minuten gesperrt; jeder Versuch
//     steht im Protokoll. PINs werden wie Passwörter nur als Argon2id-Hash
//     gespeichert.
//   - Administratoren können die PIN-Anmeldung nur nutzen, wenn das
//     ausdrücklich erlaubt ist.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"hotelmail/internal/auth"
	"hotelmail/internal/store"
)

const (
	SettingLocalLogin = "local_login" // JSON: localConfig
	maxLocalNetworks  = 20
)

type localConfig struct {
	Enabled     bool     `json:"enabled"`
	Networks    []string `json:"networks"`    // z. B. ["192.168.1.0/24"]
	Admins      bool     `json:"admins"`      // Administratoren dürfen sich mit PIN anmelden
	IdleMinutes int      `json:"idleMinutes"` // Abmeldung nach … bei PIN-Sitzungen, 0 = wie sonst
	prefixes    []netip.Prefix
}

func (s *Server) localConfig(ctx context.Context) localConfig {
	var c localConfig
	if v := s.st.Setting(ctx, SettingLocalLogin); v != "" {
		if err := json.Unmarshal([]byte(v), &c); err != nil {
			s.log.Warn("Einstellungen zur PIN-Anmeldung nicht lesbar", "err", err)
			return localConfig{}
		}
	}
	for _, n := range c.Networks {
		if p, err := parseNetwork(n); err == nil {
			c.prefixes = append(c.prefixes, p)
		}
	}
	return c
}

// parseNetwork akzeptiert Netze ("192.168.1.0/24") und einzelne Adressen.
// Nur interne Adressen sind erlaubt – ein öffentliches Netz (oder gar
// 0.0.0.0/0) würde die PIN-Anmeldung ins Internet öffnen.
func parseNetwork(v string) (netip.Prefix, error) {
	v = strings.TrimSpace(v)
	var p netip.Prefix
	var err error
	if strings.Contains(v, "/") {
		p, err = netip.ParsePrefix(v)
	} else {
		var a netip.Addr
		if a, err = netip.ParseAddr(v); err == nil {
			p = netip.PrefixFrom(a, a.BitLen())
		}
	}
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("„%s“ ist keine gültige Adresse oder kein gültiges Netz (z. B. 192.168.1.0/24)", v)
	}
	if p.Addr().Is4In6() {
		return netip.Prefix{}, fmt.Errorf("„%s“: bitte die IPv4-Schreibweise verwenden (z. B. 192.168.1.0/24)", v)
	}
	p = p.Masked()
	a := p.Addr()
	minBits := 8
	if a.Is6() {
		minBits = 7 // fc00::/7 (ULA)
	}
	if !(a.IsPrivate() || a.IsLoopback()) || p.Bits() < minBits {
		return netip.Prefix{}, fmt.Errorf("„%s“ ist kein internes Netz – erlaubt sind nur Adressen wie 192.168.x.x, 10.x.x.x oder 172.16–31.x.x", v)
	}
	return p, nil
}

func internalAddr(a netip.Addr) bool { a = a.Unmap(); return a.IsPrivate() || a.IsLoopback() }

// isLocal: kommt die Anfrage aus dem Hotelnetz (und ist die PIN-Anmeldung an)?
func (s *Server) isLocal(r *http.Request, c localConfig) bool {
	if !c.Enabled || len(c.prefixes) == 0 {
		return false
	}
	ip, ok := s.trustedClientAddr(r)
	if !ok {
		return false
	}
	for _, p := range c.prefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// trustedClientAddr: Absenderadresse, der für die Netz-Prüfung zu trauen ist.
// Angaben des Reverse-Proxys zählen nur, wenn die Verbindung selbst von einer
// internen Adresse kommt; sonst könnte jeder, der HotelMail direkt erreicht,
// mit einem selbst gesetzten X-Real-IP „ins Hotelnetz“ springen.
func (s *Server) trustedClientAddr(r *http.Request) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	if !s.cfg.TrustProxy {
		return peer.Unmap(), true
	}
	if !internalAddr(peer) {
		return netip.Addr{}, false
	}
	ip, err := netip.ParseAddr(s.clientIP(r))
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

// localSessionValid: darf eine mit PIN begonnene Sitzung diese Anfrage stellen?
func (s *Server) localSessionValid(r *http.Request, u *store.User) bool {
	c := s.localConfig(r.Context())
	return s.isLocal(r, c) && (c.Admins || !u.IsAdmin())
}

// localIdle verkürzt die Zeit bis zur Abmeldung bei PIN-Sitzungen.
func (s *Server) localIdle(ctx context.Context, minutes int) int {
	if c := s.localConfig(ctx); c.IdleMinutes > 0 && c.IdleMinutes < minutes {
		return c.IdleMinutes
	}
	return minutes
}

// --- Anmeldeseite ----------------------------------------------------------------

// handlePINUsers: Auswahlliste für die Anmeldeseite – nur im Hotelnetz.
func (s *Server) handlePINUsers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c := s.localConfig(ctx)
	if !s.isLocal(r, c) {
		httpError(w, http.StatusForbidden, "Die Anmeldung mit PIN ist nur im Hotelnetz möglich.")
		return
	}
	us, err := s.st.PINUsers(ctx, c.Admins)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, us)
}

func (s *Server) handlePINLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID int64  `json:"userId"`
		PIN    string `json:"pin"`
	}
	if err := readJSON(w, r, &req, 1024); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	ctx := r.Context()
	c := s.localConfig(ctx)
	if !s.isLocal(r, c) {
		httpError(w, http.StatusForbidden, "Die Anmeldung mit PIN ist nur im Hotelnetz möglich.")
		return
	}
	ip := s.clientIP(r)
	key := fmt.Sprintf("#%d", req.UserID)
	if s.ipLim.Blocked(ip) || s.pinLim.Blocked(key) {
		s.st.Audit(ctx, 0, "login.pin.blocked", key, ip)
		httpError(w, http.StatusTooManyRequests, "Zu oft eine falsche PIN – dieser Zugang ist für 15 Minuten gesperrt. "+
			"Die Anmeldung mit Passwort oder Authelia ist weiterhin möglich.")
		return
	}
	u, err := s.st.UserByID(ctx, req.UserID)
	ok := false
	if err == nil && !u.Disabled && u.PINHash() != "" && (c.Admins || !u.IsAdmin()) && len(req.PIN) <= auth.MaxPIN {
		ok, _ = auth.VerifyPassword(req.PIN, u.PINHash())
	} else {
		auth.BurnTime(req.PIN) // gleiche Antwortzeit
	}
	if !ok {
		who := key
		if u != nil {
			who = u.Username
		}
		s.authFailed(r, "pin", ip, who, s.pinLim, key)
		s.st.Audit(ctx, 0, "login.pin.failed", who, ip)
		time.Sleep(300 * time.Millisecond)
		httpError(w, http.StatusUnauthorized, "PIN falsch")
		return
	}
	s.pinLim.Reset(key)
	if err := s.startSession(w, r, u.ID, true); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, u.ID, "login.pin", "", ip)
	writeJSON(w, map[string]any{"ok": true})
}

// --- eigene PIN ------------------------------------------------------------------

// handleOwnPIN setzt, ändert oder entfernt die eigene PIN. Ist schon eine PIN
// gesetzt, muss sie zur Bestätigung eingegeben werden.
func (s *Server) handleOwnPIN(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Old string `json:"old"`
		New string `json:"new"` // leer = PIN entfernen
	}
	if err := readJSON(w, r, &in, 1024); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	ctx := r.Context()
	u := userFrom(r)
	key := fmt.Sprintf("#%d", u.ID)
	if u.PINHash() != "" {
		if s.pinLim.Blocked(key) {
			httpError(w, http.StatusTooManyRequests, "Zu oft eine falsche PIN – bitte 15 Minuten warten.")
			return
		}
		if ok, _ := auth.VerifyPassword(in.Old, u.PINHash()); !ok || len(in.Old) > auth.MaxPIN {
			s.pinLim.Fail(key)
			s.st.Audit(ctx, u.ID, "pin.failed", "", s.clientIP(r))
			httpError(w, http.StatusForbidden, "Die bisherige PIN ist falsch.")
			return
		}
	}
	hash := ""
	if in.New != "" {
		var err error
		if hash, err = auth.HashPIN(in.New); err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
	} else if u.PINHash() == "" {
		writeJSON(w, map[string]any{"ok": true, "hasPin": false})
		return
	}
	// beendet alle PIN-Sitzungen – die eigene wird gleich neu angelegt
	if err := s.st.SetPIN(ctx, u.ID, hash); err != nil {
		s.internalError(w, r, err)
		return
	}
	action := "pin.changed"
	if hash == "" {
		action = "pin.removed"
	}
	s.st.Audit(ctx, u.ID, action, "", s.clientIP(r))
	if u.SessionLocal && hash != "" {
		if err := s.startSession(w, r, u.ID, true); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	writeJSON(w, map[string]any{"ok": true, "hasPin": hash != ""})
}

// --- Verwaltung ------------------------------------------------------------------

// handleAdminPIN: Administrator setzt die PIN eines Mitarbeiters (z. B. die
// erste PIN für neue Kollegen) oder entfernt sie ("pin": "").
func (s *Server) handleAdminPIN(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	var in struct {
		PIN string `json:"pin"`
	}
	if err := readJSON(w, r, &in, 1024); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	hash := ""
	if in.PIN != "" {
		if hash, err = auth.HashPIN(in.PIN); err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	ctx := r.Context()
	if err := s.st.SetPIN(ctx, id, hash); errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusNotFound, "Benutzer nicht gefunden")
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	me := userFrom(r)
	action := "user.pin_set"
	if hash == "" {
		action = "user.pin_removed"
	}
	s.st.Audit(ctx, me.ID, action, fmt.Sprintf("#%d", id), s.clientIP(r))
	if id == me.ID && me.SessionLocal && hash != "" {
		_ = s.startSession(w, r, me.ID, true)
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleLocalLoginSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c := s.localConfig(ctx)
	if c.Networks == nil {
		c.Networks = []string{}
	}
	ip, _ := s.trustedClientAddr(r)
	addr := ""
	if ip.IsValid() {
		addr = ip.String()
	}
	writeJSON(w, map[string]any{"config": c, "clientIp": addr, "isLocal": s.isLocal(r, localConfig{Enabled: true, prefixes: c.prefixes}),
		"behindProxy": s.cfg.TrustProxy})
}

func (s *Server) handleSaveLocalLogin(w http.ResponseWriter, r *http.Request) {
	var in localConfig
	if err := readJSON(w, r, &in, 8192); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	bad := func(msg string) { httpError(w, http.StatusBadRequest, msg) }
	var nets []string
	for _, n := range in.Networks {
		if strings.TrimSpace(n) == "" {
			continue
		}
		p, err := parseNetwork(n)
		if err != nil {
			bad(err.Error())
			return
		}
		nets = append(nets, p.String())
	}
	if len(nets) > maxLocalNetworks {
		bad(fmt.Sprintf("Höchstens %d Netze.", maxLocalNetworks))
		return
	}
	if in.Enabled && len(nets) == 0 {
		bad("Bitte mindestens ein internes Netz angeben, z. B. 192.168.1.0/24.")
		return
	}
	if in.IdleMinutes < 0 || in.IdleMinutes > maxIdleMinutes {
		bad("Bitte 1 Minute bis 24 Stunden wählen (0 = wie sonst).")
		return
	}
	c := localConfig{Enabled: in.Enabled, Networks: nets, Admins: in.Admins, IdleMinutes: in.IdleMinutes}
	b, _ := json.Marshal(c)
	ctx := r.Context()
	if err := s.st.SetSetting(ctx, SettingLocalLogin, string(b)); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, userFrom(r).ID, "settings.pin", string(b), s.clientIP(r))
	s.handleLocalLoginSettings(w, r)
}
