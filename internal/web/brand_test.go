package web

import (
	"strings"
	"testing"
)

func TestBrand(t *testing.T) {
	e := newEnv(t)
	e.addUser(t, "max", "Max", "user")
	admin := e.client(t)
	admin.loginAs("anna")
	user := e.client(t)
	user.loginAs("max")
	anon := e.client(t)

	var info struct{ Brand brandInfo }
	anon.json("GET", "/api/info", "", &info)
	if info.Brand.Name != "HotelMail" || info.Brand.Logo != "" {
		t.Fatalf("Standard: %+v", info.Brand)
	}

	// nur Administratoren
	if code := user.json("POST", "/api/admin/brand", `{"name":"Fremd"}`, nil); code != 403 {
		t.Fatalf("Mitarbeiter darf Namen ändern: %d", code)
	}
	if res, _ := user.do("POST", "/api/admin/brand/logo", "\x89PNG\r\n\x1a\nxxxx", true); res.StatusCode != 403 {
		t.Fatalf("Mitarbeiter darf Logo hochladen: %d", res.StatusCode)
	}
	for _, bad := range []string{`{"name":"` + strings.Repeat("x", 41) + `"}`, `{"name":"a\u0007b"}`} {
		if code := admin.json("POST", "/api/admin/brand", bad, nil); code != 400 {
			t.Fatalf("ungültiger Name angenommen (%d): %s", code, bad)
		}
	}
	if code := admin.json("POST", "/api/admin/brand", `{"name":"  Hotel Seeblick  ","showName":true}`, nil); code != 200 {
		t.Fatalf("Name speichern: %d", code)
	}
	var me struct{ Brand brandInfo }
	user.json("GET", "/api/me", "", &me)
	if me.Brand.Name != "Hotel Seeblick" || !me.Brand.ShowName {
		t.Fatalf("me: %+v", me.Brand)
	}

	// Logo: Inhalt entscheidet, nicht der Dateiname
	for _, bad := range []string{"<html><script>alert(1)</script></html>", "GIF-nicht", "%PDF-1.4"} {
		if res, _ := admin.do("POST", "/api/admin/brand/logo", bad, true); res.StatusCode != 400 {
			t.Fatalf("kein Bild angenommen (%d): %q", res.StatusCode, bad)
		}
	}
	if res, _ := admin.do("POST", "/api/admin/brand/logo", strings.Repeat("A", maxLogoBytes+10), true); res.StatusCode != 413 {
		t.Fatalf("zu groß: %d", res.StatusCode)
	}
	if res, _ := admin.do("POST", "/api/admin/brand/logo", "\x89PNG\r\n\x1a\n0000IHDR", true); res.StatusCode != 200 {
		t.Fatalf("PNG: %d", res.StatusCode)
	}
	anon.json("GET", "/api/info", "", &info)
	if !strings.HasPrefix(info.Brand.Logo, "/api/brand/logo?v=") {
		t.Fatalf("Logo-URL: %+v", info.Brand)
	}
	res, body := anon.do("GET", info.Brand.Logo, "", false)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(body, "\x89PNG") {
		t.Fatalf("Logo ohne Anmeldung: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}

	// SVG nur in der Sandbox ohne Skripte
	svg := `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`
	if res, _ := admin.do("POST", "/api/admin/brand/logo", svg, true); res.StatusCode != 200 {
		t.Fatalf("SVG: %d", res.StatusCode)
	}
	res, _ = anon.do("GET", "/api/brand/logo", "", false)
	if res.Header.Get("Content-Type") != "image/svg+xml" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") ||
		res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("SVG-Header: %v", res.Header)
	}

	if code := admin.json("DELETE", "/api/admin/brand/logo", "", nil); code != 200 {
		t.Fatalf("entfernen: %d", code)
	}
	if res, _ := anon.do("GET", "/api/brand/logo", "", false); res.StatusCode != 404 {
		t.Fatalf("nach Entfernen: %d", res.StatusCode)
	}
	// Name zurück auf Standard
	admin.json("POST", "/api/admin/brand", `{"name":""}`, nil)
	anon.json("GET", "/api/info", "", &info)
	if info.Brand.Name != "HotelMail" {
		t.Fatalf("Standardname: %+v", info.Brand)
	}
}
