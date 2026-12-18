package web

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"hotelmail/internal/store"
)

// Automatische Abmeldung nach Inaktivität.
//
// Die Firma legt eine Zeit fest (Einstellungen → System). Jeder Mitarbeiter
// kann eine eigene, kürzere Zeit wählen – eine längere nur, wenn der
// Administrator das erlaubt. Der Server setzt die Zeit durch; die Oberfläche
// warnt vorher und meldet ab, ohne dass man die Seite neu laden muss.
const (
	SettingIdleMinutes    = "idle_minutes"     // Vorgabe der Firma
	SettingIdleUserLonger = "idle_user_longer" // "1": Mitarbeiter dürfen länger einstellen
	maxIdleMinutes        = 24 * 60
)

type idleInfo struct {
	Minutes     int  `json:"minutes"`     // gilt für diesen Benutzer
	Company     int  `json:"company"`     // Vorgabe der Firma
	Own         int  `json:"own"`         // eigene Einstellung, 0 = Vorgabe
	AllowLonger bool `json:"allowLonger"` // darf länger als die Vorgabe sein
}

func (s *Server) companyIdle(ctx context.Context) int {
	if v, err := strconv.Atoi(s.st.Setting(ctx, SettingIdleMinutes)); err == nil && v >= 1 && v <= maxIdleMinutes {
		return v
	}
	m := int(s.cfg.SessionIdle.Minutes())
	return max(1, min(m, maxIdleMinutes))
}

func (s *Server) idleFor(ctx context.Context, u *store.User) idleInfo {
	in := idleInfo{Company: s.companyIdle(ctx), Own: u.IdleMinutes, AllowLonger: s.st.Setting(ctx, SettingIdleUserLonger) == "1"}
	in.Minutes = in.Company
	if u.IdleMinutes > 0 && (u.IdleMinutes <= in.Company || in.AllowLonger) {
		in.Minutes = min(u.IdleMinutes, maxIdleMinutes)
	}
	if u.SessionLocal {
		in.Minutes = s.localIdle(ctx, in.Minutes)
	}
	return in
}

func (s *Server) idleDuration(ctx context.Context) func(*store.User) time.Duration {
	return func(u *store.User) time.Duration { return time.Duration(s.idleFor(ctx, u).Minutes) * time.Minute }
}

// handleSession: verbleibende Zeit bis zur Abmeldung – für die Warnung in der
// Oberfläche. Wird als Hintergrund-Abfrage gestellt und verlängert nichts.
func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	c, _ := r.Cookie(s.cookieName())
	in := s.idleFor(r.Context(), u)
	last := s.st.SessionLastSeen(r.Context(), c.Value)
	remaining := last + int64(in.Minutes*60) - time.Now().Unix()
	writeJSON(w, map[string]any{"remaining": max(remaining, 0), "minutes": in.Minutes})
}

// handlePing: der Mitarbeiter ist aktiv (tippt, liest) – Sitzung verlängern.
func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"ok": true})
}

// handleOwnIdle: eigene Zeit bis zur Abmeldung (0 = Vorgabe der Firma).
func (s *Server) handleOwnIdle(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Minutes int `json:"minutes"`
	}
	if err := readJSON(w, r, &in, 256); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	u := userFrom(r)
	info := s.idleFor(r.Context(), u)
	switch {
	case in.Minutes < 0 || in.Minutes > maxIdleMinutes:
		httpError(w, http.StatusBadRequest, "Bitte 1 Minute bis 24 Stunden wählen.")
		return
	case in.Minutes > info.Company && !info.AllowLonger:
		httpError(w, http.StatusBadRequest, "Die Firma erlaubt höchstens "+fmtMinutes(info.Company)+" – eine kürzere Zeit können Sie jederzeit wählen.")
		return
	}
	if err := s.st.SetIdleMinutes(r.Context(), u.ID, in.Minutes); err != nil {
		s.internalError(w, r, err)
		return
	}
	u.IdleMinutes = in.Minutes
	writeJSON(w, s.idleFor(r.Context(), u))
}

func fmtMinutes(m int) string {
	switch {
	case m%60 == 0 && m >= 60:
		if m == 60 {
			return "1 Stunde"
		}
		return strconv.Itoa(m/60) + " Stunden"
	case m == 1:
		return "1 Minute"
	default:
		return strconv.Itoa(m) + " Minuten"
	}
}

// --- Vorgabe der Firma (nur Administratoren) --------------------------------

func (s *Server) handleCompanyIdle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	writeJSON(w, map[string]any{"minutes": s.companyIdle(ctx), "allowLonger": s.st.Setting(ctx, SettingIdleUserLonger) == "1"})
}

func (s *Server) handleSaveCompanyIdle(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Minutes     int  `json:"minutes"`
		AllowLonger bool `json:"allowLonger"`
	}
	if err := readJSON(w, r, &in, 256); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if in.Minutes < 1 || in.Minutes > maxIdleMinutes {
		httpError(w, http.StatusBadRequest, "Bitte 1 Minute bis 24 Stunden angeben.")
		return
	}
	ctx := r.Context()
	longer := ""
	if in.AllowLonger {
		longer = "1"
	}
	if err := s.st.SetSetting(ctx, SettingIdleMinutes, strconv.Itoa(in.Minutes)); err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.st.SetSetting(ctx, SettingIdleUserLonger, longer); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, userFrom(r).ID, "settings.idle", strconv.Itoa(in.Minutes)+" min, länger="+strconv.FormatBool(in.AllowLonger), s.clientIP(r))
	writeJSON(w, map[string]any{"minutes": in.Minutes, "allowLonger": in.AllowLonger, "me": s.idleFor(ctx, userFrom(r))})
}
