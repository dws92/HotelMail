package web

import (
	"net/http"

	"hotelmail/internal/update"
	"hotelmail/internal/version"
)

// LicenseNotices liefert die Liste der enthaltenen Fremdsoftware mit allen
// Lizenztexten (erzeugt von scripts/notices, eingebettet ins Programm).
func LicenseNotices() []byte {
	b, _ := staticFS.ReadFile("static/lizenzen.txt")
	return b
}

// handleAbout: Angaben für „Über HotelMail“ (nur angemeldet – die Version
// verrät sonst Fremden, welche Lücken eventuell offen sind).
func (s *Server) handleAbout(w http.ResponseWriter, r *http.Request) {
	repo := s.cfg.Update.Repo
	if repo == "" {
		repo = update.DefaultRepo
	}
	writeJSON(w, map[string]any{"version": version.Version, "source": "https://github.com/" + repo})
}
