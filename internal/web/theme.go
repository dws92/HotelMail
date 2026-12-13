package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
)

// SettingTheme: Standard-Darstellung für alle, die nichts Eigenes gewählt haben.
const SettingTheme = "theme_default"

// Theme beschreibt die Darstellung. Nur feste Werte und #rrggbb-Farben –
// so kann über die Einstellungen kein CSS eingeschleust werden.
type Theme struct {
	Accent string `json:"accent"` // #rrggbb
	Mode   string `json:"mode"`   // hell | dunkel
	Header string `json:"header"` // neutral | farbig
	Size   string `json:"size"`   // klein | normal | gross
	// Mailliste; leer bei Darstellungen, die vor diesen Einstellungen gespeichert wurden
	Density string `json:"density,omitempty"` // kompakt | normal | geraeumig
	Avatars string `json:"avatars,omitempty"` // aus | an
}

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (t *Theme) validate() error {
	if !colorRe.MatchString(t.Accent) {
		return errors.New("ungültige Farbe")
	}
	ok := func(v string, allowed ...string) bool {
		for _, a := range allowed {
			if v == a {
				return true
			}
		}
		return false
	}
	if !ok(t.Mode, "hell", "dunkel") || !ok(t.Header, "neutral", "farbig") || !ok(t.Size, "klein", "normal", "gross") ||
		!ok(t.Density, "", "kompakt", "normal", "geraeumig") || !ok(t.Avatars, "", "aus", "an") {
		return errors.New("ungültige Darstellung")
	}
	return nil
}

func (t *Theme) encode() string {
	b, _ := json.Marshal(t)
	return string(b)
}

// handleSaveTheme speichert die eigene Darstellung; Admins können sie zusätzlich
// als Standard für alle festlegen. reset=true kehrt zum Standard zurück.
func (s *Server) handleSaveTheme(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Theme     Theme `json:"theme"`
		Reset     bool  `json:"reset"`
		ForAll    bool  `json:"forAll"`
		ResetDflt bool  `json:"resetDefault"`
	}
	if err := readJSON(w, r, &in, 2048); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	u := userFrom(r)
	if (in.ForAll || in.ResetDflt) && !u.IsAdmin() {
		httpError(w, http.StatusForbidden, "nur für Administratoren")
		return
	}
	if in.ResetDflt {
		if err := s.st.SetSetting(r.Context(), SettingTheme, ""); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if in.Reset {
		if err := s.st.SetTheme(r.Context(), u.ID, ""); err != nil {
			s.internalError(w, r, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	if in.ResetDflt {
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	if err := in.Theme.validate(); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	enc := in.Theme.encode()
	if in.ForAll {
		if err := s.st.SetSetting(r.Context(), SettingTheme, enc); err != nil {
			s.internalError(w, r, err)
			return
		}
		s.st.Audit(r.Context(), u.ID, "settings.theme_default", enc, s.clientIP(r))
		// wer die Vorgabe macht, übernimmt sie selbst auch
		enc = ""
	}
	if err := s.st.SetTheme(r.Context(), u.ID, enc); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// defaultTheme liefert die Vorgabe des Administrators ("" = eingebaute Farben).
func (s *Server) defaultTheme(r *http.Request) string {
	return s.st.Setting(r.Context(), SettingTheme)
}
