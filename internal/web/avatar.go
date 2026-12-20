package web

// Profilbilder: jeder Mitarbeiter kann ein Foto hochladen. HotelMail dekodiert
// es, schneidet es quadratisch zu, verkleinert es auf 256×256 und speichert es
// neu als JPEG – ohne Metadaten (keine Kamera- oder GPS-Angaben) und ohne
// fremde Dateiformate. In Signaturen setzt der Platzhalter {{profilbild}} das
// Bild des Absenders ein.

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // Formate zum Dekodieren registrieren
	"image/jpeg"
	_ "image/png"
	"net/http"
	"strconv"
	"strings"

	"hotelmail/internal/store"
)

const (
	avatarSize      = 256
	maxAvatarUpload = 10 << 20 // Bytes der Bilddatei
	maxAvatarPixels = 40_000_000
)

// makeAvatar macht aus einem hochgeladenen Bild das gespeicherte Profilbild.
func makeAvatar(data []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png" && format != "gif") {
		return nil, errors.New("Bitte ein Foto als JPG, PNG oder GIF hochladen.")
	}
	if cfg.Width < 32 || cfg.Height < 32 {
		return nil, errors.New("Das Bild ist zu klein (mindestens 32×32 Pixel).")
	}
	if cfg.Width*cfg.Height > maxAvatarPixels {
		return nil, errors.New("Das Bild ist zu groß (höchstens 40 Megapixel).")
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Das Bild ließ sich nicht lesen.")
	}
	// quadratisch aus der Mitte, auf weißem Grund (für durchsichtige PNGs)
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	x0, y0 := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
	sq := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(sq, sq.Bounds(), &image.Uniform{color.White}, image.Point{}, draw.Src)
	draw.Draw(sq, sq.Bounds(), src, image.Point{x0, y0}, draw.Over)
	out := shrink(sq, avatarSize)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 88}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// shrink verkleinert ein quadratisches Bild auf n×n (Mittelwert der Pixel je Feld).
func shrink(src *image.RGBA, n int) *image.RGBA {
	side := src.Bounds().Dx()
	if side <= n {
		n = side
	}
	dst := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := 0; y < n; y++ {
		sy0, sy1 := y*side/n, max((y+1)*side/n, y*side/n+1)
		for x := 0; x < n; x++ {
			sx0, sx1 := x*side/n, max((x+1)*side/n, x*side/n+1)
			var r, g, bl, cnt int
			for sy := sy0; sy < sy1; sy++ {
				i := sy*src.Stride + sx0*4
				for sx := sx0; sx < sx1; sx++ {
					r += int(src.Pix[i])
					g += int(src.Pix[i+1])
					bl += int(src.Pix[i+2])
					cnt++
					i += 4
				}
			}
			j := y*dst.Stride + x*4
			dst.Pix[j], dst.Pix[j+1], dst.Pix[j+2], dst.Pix[j+3] = uint8(r/cnt), uint8(g/cnt), uint8(bl/cnt), 255
		}
	}
	return dst
}

func (s *Server) handleSetAvatar(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Data string `json:"data"` // Base64
	}
	if err := readJSON(w, r, &in, maxAvatarUpload*4/3+1024); err != nil {
		httpError(w, http.StatusBadRequest, "Das Bild ist zu groß (höchstens 10 MB).")
		return
	}
	raw, err := base64.StdEncoding.DecodeString(in.Data)
	if err != nil || len(raw) == 0 {
		httpError(w, http.StatusBadRequest, "Das Bild ließ sich nicht lesen.")
		return
	}
	img, err := makeAvatar(raw)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	u := userFrom(r)
	ver, err := s.st.SetAvatar(r.Context(), u.ID, img)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	u.Avatar = ver
	s.st.Audit(r.Context(), u.ID, "profile.avatar", "Profilbild geändert", s.clientIP(r))
	s.handleMe(w, r)
}

func (s *Server) handleDeleteAvatar(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	if _, err := s.st.SetAvatar(r.Context(), u.ID, nil); err != nil {
		s.internalError(w, r, err)
		return
	}
	u.Avatar = 0
	s.st.Audit(r.Context(), u.ID, "profile.avatar", "Profilbild entfernt", s.clientIP(r))
	s.handleMe(w, r)
}

// handleAvatar liefert das Profilbild eines Mitarbeiters (für alle Angemeldeten sichtbar).
func (s *Server) handleAvatar(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	img, err := s.st.Avatar(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusNotFound, "kein Profilbild")
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(img)))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=604800") // Adresse enthält den Stand (?v=…)
	_, _ = w.Write(img)
}

// expandSig ersetzt die Platzhalter der Signatur, auch {{profilbild}}.
func (s *Server) expandSig(ctx context.Context, sig string, u *store.User) string {
	if strings.Contains(sig, "{{profilbild}}") {
		img := ""
		if b, err := s.st.Avatar(ctx, u.ID); err == nil {
			img = `<img src="data:image/jpeg;base64,` + base64.StdEncoding.EncodeToString(b) +
				`" alt="" width="72" height="72" style="width:72px;height:72px;border-radius:50%">`
		}
		sig = strings.ReplaceAll(sig, "{{profilbild}}", img)
	}
	return expandSignature(sig, u)
}
