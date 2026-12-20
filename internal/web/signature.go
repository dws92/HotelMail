package web

import (
	"context"
	"net/http"
	"strings"

	"hotelmail/internal/mailparse"
	"hotelmail/internal/store"
)

// Firmensignatur: zentral für alle Mitarbeiter, mit Platzhaltern wie
// {{name}} und {{position}}. Sie gilt für alle Absender ohne eigene Signatur
// (auch für die eigenen Postfächer der Mitarbeiter) – oder, wenn der
// Administrator das festlegt, für ausnahmslos alle Absender.
const (
	SettingCompanySignature = "company_signature"
	SettingSignatureForce   = "company_signature_force" // "1": eigene Signaturen der Absender ignorieren
)

func (s *Server) signatureOf(ctx context.Context, i *store.Identity) string {
	company := s.st.Setting(ctx, SettingCompanySignature)
	if company != "" && (s.st.Setting(ctx, SettingSignatureForce) == "1" || strings.TrimSpace(i.SignatureHTML) == "") {
		return company
	}
	return i.SignatureHTML
}

func (s *Server) handleCompanySignature(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	writeJSON(w, map[string]any{"html": s.st.Setting(ctx, SettingCompanySignature), "force": s.st.Setting(ctx, SettingSignatureForce) == "1"})
}

func (s *Server) handleSaveCompanySignature(w http.ResponseWriter, r *http.Request) {
	var in struct {
		HTML  string `json:"html"`
		Force bool   `json:"force"`
	}
	if err := readJSON(w, r, &in, 3<<20); err != nil { // darf Bilder (Logo) enthalten
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	html := mailparse.SanitizeSignature(in.HTML)
	if strings.TrimSpace(mailparse.HTMLToText(html)) == "" && !strings.Contains(html, "<img") {
		html = ""
	}
	force := ""
	if in.Force && html != "" {
		force = "1"
	}
	ctx := r.Context()
	if err := s.st.SetSetting(ctx, SettingCompanySignature, html); err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.st.SetSetting(ctx, SettingSignatureForce, force); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, userFrom(r).ID, "settings.signature", "force="+force, s.clientIP(r))
	writeJSON(w, map[string]any{"html": html, "force": force == "1"})
}

// handleCompanySignaturePreview zeigt die Firmensignatur mit den Daten des
// angemeldeten Mitarbeiters – im selben abgeschotteten Dokument wie bei Absendern.
func (s *Server) handleCompanySignaturePreview(w http.ResponseWriter, r *http.Request) {
	writeSignaturePreview(w, s.expandSig(r.Context(), s.st.Setting(r.Context(), SettingCompanySignature), userFrom(r)))
}
