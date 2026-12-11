package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/mail"
	"strings"

	"hotelmail/internal/risk"
)

// Bekannte Absender: eigene Ergänzungen zur eingebauten Markenliste der
// Phishing-Prüfung (Channel-Manager, Bank, Lieferanten …). Steht einer dieser
// Namen im Absendernamen, muss die Mail von einer der echten Domains kommen.
// Nur Administratoren dürfen die Liste ändern – sie wirkt für alle.
const SettingSenderList = "risk_brands"

func (s *Server) customSenders(ctx context.Context) []risk.Brand {
	var list []risk.Brand
	if v := s.st.Setting(ctx, SettingSenderList); v != "" {
		if err := json.Unmarshal([]byte(v), &list); err != nil {
			s.log.Warn("Liste bekannter Absender nicht lesbar", "err", err)
			return nil
		}
	}
	return list
}

// loadSenderList überträgt die gespeicherte Liste in die Prüfung.
func (s *Server) loadSenderList(ctx context.Context) {
	risk.SetCustom(s.customSenders(ctx))
}

func (s *Server) handleSenderList(w http.ResponseWriter, r *http.Request) {
	custom := s.customSenders(r.Context())
	if custom == nil {
		custom = []risk.Brand{}
	}
	writeJSON(w, map[string]any{"custom": custom, "builtin": risk.Builtin()})
}

func (s *Server) handleSaveSenderList(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Custom []risk.Brand `json:"custom"`
	}
	if err := readJSON(w, r, &in, 512<<10); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if len(in.Custom) > risk.MaxBrands {
		httpError(w, http.StatusBadRequest, "Höchstens 300 Einträge.")
		return
	}
	out := make([]risk.Brand, 0, len(in.Custom))
	seen := map[string]bool{}
	for _, b := range in.Custom {
		c, err := risk.CleanBrand(b)
		if err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
		key := strings.ToLower(c.Name)
		if seen[key] {
			httpError(w, http.StatusBadRequest, "„"+c.Name+"“ steht doppelt in der Liste.")
			return
		}
		seen[key] = true
		out = append(out, c)
	}
	raw, _ := json.Marshal(out)
	ctx := r.Context()
	if err := s.st.SetSetting(ctx, SettingSenderList, string(raw)); err != nil {
		s.internalError(w, r, err)
		return
	}
	risk.SetCustom(out)
	s.st.Audit(ctx, userFrom(r).ID, "settings.senderlist", strings.Join(names(out), ", "), s.clientIP(r))
	writeJSON(w, map[string]any{"custom": out, "builtin": risk.Builtin()})
}

func names(list []risk.Brand) []string {
	n := make([]string, len(list))
	for i, b := range list {
		n[i] = b.Name
	}
	return n
}

// handleCheckSender: Probe mit einem Absender wie „Booking.com <info@fremd.de>“.
func (s *Server) handleCheckSender(w http.ResponseWriter, r *http.Request) {
	var in struct {
		From string `json:"from"`
	}
	if err := readJSON(w, r, &in, 2048); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	name, addr := "", strings.TrimSpace(in.From)
	if a, err := mail.ParseAddress(addr); err == nil {
		name, addr = a.Name, a.Address
	}
	if !strings.Contains(addr, "@") {
		httpError(w, http.StatusBadRequest, "Bitte einen Absender wie „Booking.com <info@booking.com>“ eingeben.")
		return
	}
	writeJSON(w, risk.Analyze(risk.Input{FromName: name, FromAddr: addr}))
}
