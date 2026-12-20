package web

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"unicode/utf8"
)

// Web-App: Symbole und Manifest, damit sich HotelMail auf Android (Chrome),
// iPhone/iPad (Safari) und am PC als App installieren lässt.

const appColor = "#12294a" // Marineblau wie im Symbol

// handleManifest liefert das Web-App-Manifest. Der Name kommt aus den
// Einstellungen (Hausname), damit die App z. B. „Hotel Heidejäger“ heißt.
func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(s.brand(r.Context()).Name)
	if name == "" {
		name = "HotelMail"
	}
	short := name
	if utf8.RuneCountInString(short) > 12 { // passt unter das Symbol auf dem Startbildschirm
		short = "HotelMail"
	}
	icon := func(src, size, purpose string) map[string]string {
		return map[string]string{"src": src, "sizes": size, "type": "image/png", "purpose": purpose}
	}
	m := map[string]any{
		"id":               "/",
		"name":             name,
		"short_name":       short,
		"description":      "E-Mail für Hotel und Restaurant",
		"lang":             "de",
		"dir":              "ltr",
		"start_url":        "/",
		"scope":            "/",
		"display":          "standalone",
		"orientation":      "any",
		"background_color": appColor,
		"theme_color":      appColor,
		"categories":       []string{"business", "productivity"},
		"icons": []map[string]string{
			icon("/static/icons/icon-192.png", "192x192", "any"),
			icon("/static/icons/icon-512.png", "512x512", "any"),
			icon("/static/icons/icon-maskable-192.png", "192x192", "maskable"),
			icon("/static/icons/icon-maskable-512.png", "512x512", "maskable"),
		},
	}
	w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_ = json.NewEncoder(w).Encode(m)
}

// rootIcon: Adressen, die Browser und iOS ohne Hinweis im HTML abfragen.
func rootIcon(sub fs.FS, file string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=604800")
		http.ServeFileFS(w, r, sub, "icons/"+file)
	}
}

// serviceWorker liefert den Service Worker für Benachrichtigungen unter /sw.js, damit
// er für die ganze Seite gilt. Kein Zwischenspeichern, damit Updates sofort greifen.
func serviceWorker(sub fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		http.ServeFileFS(w, r, sub, "sw.js")
	}
}
