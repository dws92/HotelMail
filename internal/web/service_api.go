package web

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"time"

	"hotelmail/internal/winsvc"
)

// ServiceControl: Windows-Dienst abfragen und einrichten (siehe internal/winsvc).
type ServiceControl interface {
	Status() winsvc.Status
	// Install richtet den Dienst ein (Windows fragt am Server nach Administratorrechten)
	// und kehrt zurück, sobald er angelegt ist. firewallPort > 0: Port freigeben.
	Install(ctx context.Context, firewallPort int) error
}

func (s *Server) handleServiceStatus(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"available": false}
	if s.cfg.Service != nil {
		st := s.cfg.Service.Status()
		out = map[string]any{
			"available": st.Available, "installed": st.Installed, "running": st.Running,
			"isService": st.IsService, "account": st.Account, "error": st.Error,
			"canInstall": st.Available && !st.IsService && s.cfg.Shutdown != nil,
		}
	}
	writeJSON(w, out)
}

func (s *Server) handleServiceInstall(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Service == nil || s.cfg.Shutdown == nil || !s.cfg.Service.Status().Available {
		httpError(w, http.StatusNotFound, "Der Windows-Dienst ist nur unter Windows verfügbar")
		return
	}
	if s.cfg.Service.Status().IsService {
		httpError(w, http.StatusConflict, "HotelMail läuft bereits als Windows-Dienst")
		return
	}
	// Läuft HotelMail im Netzwerk, gleich die Firewall für den Port öffnen
	port := 0
	if s.lst != nil {
		if host, p, err := net.SplitHostPort(s.lst.Addr()); err == nil {
			if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
				port, _ = strconv.Atoi(p)
			}
		}
	}
	// Die Abfrage am Server kann dauern; die Anfrage wartet so lange
	// (länger als die übliche Schreib-Zeitgrenze des Servers).
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
	defer cancel()
	if err := s.cfg.Service.Install(ctx, port); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "settings.service", "Windows-Dienst eingerichtet", s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
	// Dieses Fenster beenden; der Dienst übernimmt (die Einrichtung wartet darauf).
	time.AfterFunc(1500*time.Millisecond, s.cfg.Shutdown)
}
