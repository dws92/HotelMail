package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Name und Logo des Hauses: ersetzen "HotelMail" in Kopfzeile, Anmeldeseite
// und Browser-Tab. Nur Administratoren dürfen sie ändern.
const (
	SettingBrandName     = "brand_name"
	SettingBrandShowName = "brand_show_name" // "1": Name neben dem Logo zeigen
	SettingBrandLogo     = "brand_logo"      // Base64
	SettingBrandLogoType = "brand_logo_type"

	defaultBrandName = "HotelMail"
	maxBrandName     = 40
	maxLogoBytes     = 512 << 10
)

type brandInfo struct {
	Name     string `json:"name"`
	Logo     string `json:"logo"` // URL mit Versionsanhang, leer = kein Logo
	ShowName bool   `json:"showName"`
}

func (s *Server) brand(ctx context.Context) brandInfo {
	b := brandInfo{Name: s.st.Setting(ctx, SettingBrandName), ShowName: s.st.Setting(ctx, SettingBrandShowName) == "1"}
	if b.Name == "" {
		b.Name = defaultBrandName
	}
	if logo := s.st.Setting(ctx, SettingBrandLogo); logo != "" {
		sum := sha256.Sum256([]byte(logo))
		b.Logo = "/api/brand/logo?v=" + hex.EncodeToString(sum[:6])
	}
	return b
}

func cleanBrandName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > maxBrandName {
		return "", errors.New("Der Name darf höchstens 40 Zeichen lang sein.")
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return "", errors.New("Der Name enthält ungültige Zeichen.")
		}
	}
	return v, nil
}

// handleSaveBrand speichert Name und "Name neben Logo".
func (s *Server) handleSaveBrand(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		ShowName bool   `json:"showName"`
	}
	if err := readJSON(w, r, &in, 1024); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	name, err := cleanBrandName(in.Name)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if name == defaultBrandName {
		name = ""
	}
	show := ""
	if in.ShowName {
		show = "1"
	}
	ctx := r.Context()
	if err := s.st.SetSetting(ctx, SettingBrandName, name); err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.st.SetSetting(ctx, SettingBrandShowName, show); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, userFrom(r).ID, "settings.brand", name, s.clientIP(r))
	writeJSON(w, s.brand(ctx))
}

// logoType erkennt das Bildformat am Inhalt – nicht an Dateiname oder
// Content-Type des Browsers.
func logoType(b []byte) string {
	switch ct := http.DetectContentType(b); ct {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return ct
	}
	head := bytes.TrimLeft(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), " \t\r\n")
	if len(head) > 2048 {
		head = head[:2048]
	}
	if bytes.HasPrefix(head, []byte("<")) && bytes.Contains(bytes.ToLower(head), []byte("<svg")) {
		return "image/svg+xml"
	}
	return ""
}

// handleUploadLogo nimmt das Bild als rohen Request-Body an (max. 512 KB).
func (s *Server) handleUploadLogo(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLogoBytes+1))
	if err != nil || len(b) > maxLogoBytes {
		httpError(w, http.StatusRequestEntityTooLarge, "Das Logo darf höchstens 512 KB groß sein.")
		return
	}
	ct := logoType(b)
	if ct == "" {
		httpError(w, http.StatusBadRequest, "Bitte ein Bild als PNG, JPG, WebP, GIF oder SVG wählen.")
		return
	}
	ctx := r.Context()
	if err := s.st.SetSetting(ctx, SettingBrandLogoType, ct); err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.st.SetSetting(ctx, SettingBrandLogo, base64.StdEncoding.EncodeToString(b)); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, userFrom(r).ID, "settings.logo", ct, s.clientIP(r))
	writeJSON(w, s.brand(ctx))
}

func (s *Server) handleDeleteLogo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := s.st.SetSetting(ctx, SettingBrandLogo, ""); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, userFrom(r).ID, "settings.logo", "entfernt", s.clientIP(r))
	writeJSON(w, s.brand(ctx))
}

// handleLogo liefert das Logo aus – ohne Anmeldung, weil es schon auf der
// Anmeldeseite erscheint. SVG läuft in einer Sandbox ohne Skripte.
func (s *Server) handleLogo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := base64.StdEncoding.DecodeString(s.st.Setting(ctx, SettingBrandLogo))
	ct := s.st.Setting(ctx, SettingBrandLogoType)
	if err != nil || len(b) == 0 || logoType(b) != ct {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox")
	h.Set("Cache-Control", "public, max-age=86400")
	w.Write(b)
}
