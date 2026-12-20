package web

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strconv"
	"strings"
	"testing"
)

func TestAvatar(t *testing.T) {
	e := newEnv(t)
	c := e.client(t)
	c.loginAs("anna")

	// 600×400-PNG mit Rand → quadratisches JPEG 256×256
	src := image.NewRGBA(image.Rect(0, 0, 600, 400))
	for y := 0; y < 400; y++ {
		for x := 0; x < 600; x++ {
			src.Set(x, y, color.RGBA{200, 30, 30, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	var resp0 struct {
		User struct {
			ID     int64 `json:"id"`
			Avatar int64 `json:"avatar"`
		} `json:"user"`
	}
	me := &resp0.User
	body := `{"data":"` + base64.StdEncoding.EncodeToString(buf.Bytes()) + `"}`
	if code := c.json("POST", "/api/profile/avatar", body, &resp0); code != 200 || me.Avatar == 0 {
		t.Fatalf("hochladen: %d %+v", code, me)
	}
	resp, img := c.do("GET", "/api/users/"+strconv.FormatInt(me.ID, 10)+"/avatar", "", false)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("abrufen: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	cfg, err := jpeg.DecodeConfig(strings.NewReader(img))
	if err != nil || cfg.Width != 256 || cfg.Height != 256 {
		t.Fatalf("Profilbild: %v %+v", err, cfg)
	}

	// {{profilbild}} in der Signatur
	var ident struct {
		ID int64 `json:"id"`
	}
	acc := strconv.FormatInt(e.accID, 10)
	if code := c.json("POST", "/api/identities", `{"accountId":`+acc+`,"name":"Hotel","email":"info@hotel.de","signatureHtml":"<p>{{profilbild}} Gruß {{name}}</p>"}`, &ident); code != 200 {
		t.Fatalf("Absender: %d", code)
	}
	var sig struct {
		HTML string `json:"html"`
	}
	c.json("GET", "/api/identities/"+strconv.FormatInt(ident.ID, 10)+"/signature", "", &sig)
	if !strings.Contains(sig.HTML, `src="data:image/jpeg;base64,`) || strings.Contains(sig.HTML, "{{profilbild}}") {
		t.Errorf("Profilbild nicht in der Signatur: %.300s", sig.HTML)
	}

	// Ungültige Daten
	for _, b := range []string{`{"data":"kein-base64!"}`, `{"data":"` + base64.StdEncoding.EncodeToString([]byte("<svg/>")) + `"}`} {
		if code := c.json("POST", "/api/profile/avatar", b, nil); code != 400 {
			t.Errorf("ungültiges Bild angenommen: %d", code)
		}
	}

	// Entfernen: Signatur ohne Bild, Abruf 404
	if code := c.json("POST", "/api/profile/avatar/delete", `{}`, &resp0); code != 200 || me.Avatar != 0 {
		t.Fatalf("entfernen: %d %+v", code, me)
	}
	if resp, _ := c.do("GET", "/api/users/"+strconv.FormatInt(me.ID, 10)+"/avatar", "", false); resp.StatusCode != 404 {
		t.Errorf("nach Entfernen: %d", resp.StatusCode)
	}
	c.json("GET", "/api/identities/"+strconv.FormatInt(ident.ID, 10)+"/signature", "", &sig)
	if strings.Contains(sig.HTML, "<img") || strings.Contains(sig.HTML, "{{profilbild}}") {
		t.Errorf("Signatur nach Entfernen: %s", sig.HTML)
	}
}
