package web

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"hotelmail/internal/update"
	"hotelmail/internal/version"
)

// Automatische Updates: HotelMail fragt regelmäßig bei GitHub nach einem neuen
// Release. Installiert wird nur, was mit dem Projektschlüssel signiert ist
// (siehe internal/update). Je nach Einstellung wird das Update nur angezeigt
// oder nach einer Wartezeit nachts selbst installiert.

const (
	SettingUpdateMode  = "update_mode"       // "notify" (Standard) | "auto" | "off"
	SettingUpdateDelay = "update_delay_days" // Wartezeit nach Veröffentlichung
	defaultUpdateDelay = 3
	updateCheckEvery   = 6 * time.Hour
)

// UpdateOptions kommen aus main.
type UpdateOptions struct {
	DataDir    string
	Repo       string
	API        string // nur für Tests (HM_UPDATE_API); leer = api.github.com
	SelfUpdate bool   // false z. B. in Docker: nur anzeigen
	Restart    func() // Server sauber beenden und neu starten lassen
}

type updateState struct {
	mu         sync.Mutex
	client     *update.Client
	latest     *update.Release
	lastCheck  time.Time
	lastErr    string
	installing bool
	installed  string // heruntergeladen, wird beim Neustart aktiv
}

func (s *Server) updateMode(ctx context.Context) string {
	switch m := s.st.Setting(ctx, SettingUpdateMode); m {
	case "auto", "off":
		return m
	}
	return "notify"
}

func (s *Server) updateDelay(ctx context.Context) int {
	if n, err := strconv.Atoi(s.st.Setting(ctx, SettingUpdateDelay)); err == nil && n >= 0 && n <= 60 {
		return n
	}
	return defaultUpdateDelay
}

// canInstall: Schlüssel eingebaut, offizielle Version, Selbst-Update erlaubt.
func (s *Server) canInstall() bool {
	return s.cfg.Update.SelfUpdate && update.Supported(version.Version)
}

func (s *Server) checkUpdate(ctx context.Context) {
	u := &s.upd
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	rel, err := u.client.Latest(ctx)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.lastCheck = time.Now()
	if err != nil {
		u.lastErr = err.Error()
		return
	}
	u.lastErr = ""
	u.latest = rel
}

// RunUpdates prüft regelmäßig auf neue Versionen und installiert sie bei
// „automatisch“ nach Ablauf der Wartezeit – bevorzugt nachts (2–5 Uhr), damit
// niemand mitten in der Arbeit kurz rausfliegt. Läuft der Rechner nachts nicht,
// wird spätestens drei Tage nach Fälligkeit tagsüber installiert.
func (s *Server) RunUpdates(ctx context.Context) {
	if version.Version == "dev" {
		return // eigene Builds fragen nicht bei GitHub nach
	}
	t := time.NewTimer(2 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		t.Reset(time.Hour)
		mode := s.updateMode(ctx)
		if mode == "off" {
			continue
		}
		s.upd.mu.Lock()
		stale := time.Since(s.upd.lastCheck) >= updateCheckEvery
		s.upd.mu.Unlock()
		if stale {
			s.checkUpdate(ctx)
		}
		if mode != "auto" || !s.canInstall() {
			continue
		}
		rel, due := s.updateDue(ctx)
		if rel == nil || time.Now().Before(due) || update.IsBad(s.cfg.Update.DataDir, rel.Tag) {
			continue
		}
		if h := time.Now().Hour(); (h < 2 || h >= 5) && time.Since(due) < 72*time.Hour {
			continue
		}
		s.log.Info("installiere Update automatisch", "version", rel.Tag)
		if err := s.installUpdate(ctx, rel, 0); err != nil {
			s.log.Error("automatisches Update fehlgeschlagen", "version", rel.Tag, "err", err)
		}
	}
}

// updateDue liefert das verfügbare Release und ab wann es automatisch installiert wird.
func (s *Server) updateDue(ctx context.Context) (*update.Release, time.Time) {
	s.upd.mu.Lock()
	rel := s.upd.latest
	installed := s.upd.installed
	s.upd.mu.Unlock()
	if rel == nil || !update.Newer(rel.Tag, version.Version) || rel.Tag == installed || !rel.Ready() {
		return nil, time.Time{}
	}
	return rel, rel.Published.Add(time.Duration(s.updateDelay(ctx)) * 24 * time.Hour)
}

func (s *Server) installUpdate(ctx context.Context, rel *update.Release, by int64) error {
	u := &s.upd
	u.mu.Lock()
	if u.installing {
		u.mu.Unlock()
		return errBusy
	}
	u.installing = true
	u.mu.Unlock()
	defer func() { u.mu.Lock(); u.installing = false; u.mu.Unlock() }()

	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := u.client.Install(ctx, rel, s.cfg.Update.DataDir, version.Version); err != nil {
		s.st.Audit(context.Background(), by, "update.failed", rel.Tag+": "+err.Error(), "")
		return err
	}
	u.mu.Lock()
	u.installed = rel.Tag
	u.mu.Unlock()
	s.st.Audit(context.Background(), by, "update.installed", rel.Tag, "")
	s.log.Info("Update heruntergeladen und geprüft", "version", rel.Tag)
	if update.Supervised() && s.cfg.Update.Restart != nil {
		// Antwort an den Browser noch ausliefern, dann neu starten
		time.AfterFunc(time.Second, s.cfg.Update.Restart)
	}
	return nil
}

type busyError struct{}

func (busyError) Error() string { return "Ein Update wird bereits installiert." }

var errBusy error = busyError{}

func (s *Server) updateStatus(ctx context.Context) map[string]any {
	u := &s.upd
	u.mu.Lock()
	out := map[string]any{
		"version":    version.Version,
		"repo":       u.client.Repo,
		"keys":       len(update.TrustedKeys) > 0,
		"official":   version.Version != "dev",
		"selfUpdate": s.cfg.Update.SelfUpdate,
		"canInstall": s.canInstall(),
		"supervised": update.Supervised(),
		"installing": u.installing,
		"installed":  u.installed,
		"error":      u.lastErr,
		"lastCheck":  unixOrZero(u.lastCheck),
	}
	rel := u.latest
	u.mu.Unlock()
	out["mode"] = s.updateMode(ctx)
	out["delayDays"] = s.updateDelay(ctx)
	out["available"] = false
	if rel != nil {
		out["latest"] = map[string]any{"tag": rel.Tag, "name": rel.Name, "notes": rel.Notes, "url": rel.URL,
			"published": rel.Published.Unix(), "ready": rel.Ready()}
		newer := update.Newer(rel.Tag, version.Version)
		out["available"] = newer
		out["bad"] = newer && update.IsBad(s.cfg.Update.DataDir, rel.Tag)
		if _, due := s.updateDue(ctx); !due.IsZero() {
			out["dueAt"] = due.Unix()
		}
	}
	return out
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.updateStatus(r.Context()))
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	// GitHub erlaubt ohne Anmeldung 60 Anfragen pro Stunde – höchstens alle 30 s fragen
	s.upd.mu.Lock()
	recent := time.Since(s.upd.lastCheck) < 30*time.Second
	s.upd.mu.Unlock()
	if !recent {
		s.checkUpdate(r.Context())
	}
	writeJSON(w, s.updateStatus(r.Context()))
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode      string `json:"mode"`
		DelayDays int    `json:"delayDays"`
	}
	if err := readJSON(w, r, &in, 256); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if in.Mode != "notify" && in.Mode != "auto" && in.Mode != "off" {
		httpError(w, http.StatusBadRequest, "unbekannte Einstellung")
		return
	}
	if in.DelayDays < 0 || in.DelayDays > 60 {
		httpError(w, http.StatusBadRequest, "Wartezeit: 0 bis 60 Tage")
		return
	}
	ctx := r.Context()
	if err := s.st.SetSetting(ctx, SettingUpdateMode, in.Mode); err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.st.SetSetting(ctx, SettingUpdateDelay, strconv.Itoa(in.DelayDays)); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, userFrom(r).ID, "settings.update", in.Mode+" / "+strconv.Itoa(in.DelayDays)+" Tage", s.clientIP(r))
	writeJSON(w, s.updateStatus(ctx))
}

func (s *Server) handleUpdateInstall(w http.ResponseWriter, r *http.Request) {
	if !s.canInstall() {
		httpError(w, http.StatusBadRequest, "Dieses Programm kann sich nicht selbst aktualisieren (siehe Hinweis).")
		return
	}
	s.upd.mu.Lock()
	rel := s.upd.latest
	s.upd.mu.Unlock()
	if rel == nil || !update.Newer(rel.Tag, version.Version) {
		httpError(w, http.StatusBadRequest, "Es ist kein neueres Update bekannt – zuerst „Jetzt suchen“.")
		return
	}
	// Download läuft unabhängig von der Browser-Verbindung weiter
	if err := s.installUpdate(context.WithoutCancel(r.Context()), rel, userFrom(r).ID); err != nil {
		httpError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, map[string]any{"installed": rel.Tag, "restarting": update.Supervised()})
}
