package web

import (
	"net/http"
	"strings"
)

// --- HTTPS-Einstellungen (Admin) -------------------------------------------------

func (s *Server) handleTLS(w http.ResponseWriter, r *http.Request) {
	if s.tlsm == nil {
		writeJSON(w, map[string]any{"available": false})
		return
	}
	mode, info, lastErr := s.tlsm.Status()
	writeJSON(w, map[string]any{
		"available": true, "mode": mode, "locked": s.tlsm.Locked, "cert": info, "error": lastErr,
		"trustProxy": s.cfg.TrustProxy,
	})
}

func (s *Server) handleSaveTLS(w http.ResponseWriter, r *http.Request) {
	if s.tlsm == nil {
		httpError(w, http.StatusNotFound, "HTTPS ist in dieser Betriebsart nicht verfügbar")
		return
	}
	if s.tlsm.Locked {
		httpError(w, http.StatusConflict, "die HTTPS-Einstellung ist über HM_TLS bzw. HM_TLS_CERT/HM_TLS_KEY fest vorgegeben")
		return
	}
	var in struct {
		Mode string `json:"mode"`
		Cert string `json:"cert"` // nur bei mode=custom: neues Zertifikat (PEM, mit Zwischenzertifikaten)
		Key  string `json:"key"`
	}
	if err := readJSON(w, r, &in, 256<<10); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage (Dateien zu groß?)")
		return
	}
	ctx := r.Context()
	var err error
	switch {
	case in.Mode == TLSCustom && (in.Cert != "" || in.Key != ""):
		if in.Cert == "" || in.Key == "" {
			httpError(w, http.StatusBadRequest, "bitte Zertifikat und Schlüssel angeben")
			return
		}
		err = s.tlsm.SetCustom([]byte(strings.TrimSpace(in.Cert)+"\n"), []byte(strings.TrimSpace(in.Key)+"\n"))
	case in.Mode == TLSOff || in.Mode == TLSSelf || in.Mode == TLSCustom:
		err = s.tlsm.SetMode(in.Mode)
	default:
		httpError(w, http.StatusBadRequest, "unbekannte Einstellung")
		return
	}
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.st.SetSetting(ctx, SettingTLSMode, in.Mode); err != nil {
		s.internalError(w, r, err)
		return
	}
	detail := in.Mode
	if _, info, _ := s.tlsm.Status(); info != nil {
		detail += " " + info.Fingerprint
	}
	s.st.Audit(ctx, userFrom(r).ID, "settings.tls", detail, s.clientIP(r))
	s.handleTLS(w, r)
}

// handleTLSCert: das aktive Zertifikat (öffentlicher Teil) zum Verteilen auf die
// Arbeitsplätze – dort als vertrauenswürdig hinterlegt, verschwindet die Warnung.
func (s *Server) handleTLSCert(w http.ResponseWriter, r *http.Request) {
	if s.tlsm == nil || !s.tlsm.Enabled() {
		httpError(w, http.StatusNotFound, "HTTPS ist ausgeschaltet")
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="hotelmail-zertifikat.crt"`)
	_, _ = w.Write(s.tlsm.CertPEM())
}
