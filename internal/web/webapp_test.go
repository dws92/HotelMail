package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWebAppManifestAndIcons(t *testing.T) {
	env := newEnv(t)
	h := env.srv.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	// ohne Anmeldung erreichbar (Browser holen Manifest und Symbole ohne Cookies)
	rec := get("/manifest.webmanifest")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/manifest+json; charset=utf-8" {
		t.Fatalf("Manifest: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if raw["name"] != "HotelMail" || raw["display"] != "standalone" || raw["start_url"] != "/" {
		t.Errorf("Manifest: %v", raw)
	}
	icons, _ := raw["icons"].([]any)
	if len(icons) != 4 {
		t.Fatalf("Symbole: %v", icons)
	}
	for _, ic := range icons {
		src := ic.(map[string]any)["src"].(string)
		if r := get(src); r.Code != 200 || r.Header().Get("Content-Type") != "image/png" {
			t.Errorf("%s: %d %s", src, r.Code, r.Header().Get("Content-Type"))
		}
	}
	for _, p := range []string{"/favicon.ico", "/apple-touch-icon.png", "/apple-touch-icon-precomposed.png", "/static/icons/icon.svg"} {
		if r := get(p); r.Code != 200 || r.Body.Len() < 100 {
			t.Errorf("%s: %d (%d Bytes)", p, r.Code, r.Body.Len())
		}
	}
}

func TestWebAppManifestBrandName(t *testing.T) {
	env := newEnv(t)
	env.st.SetSetting(t.Context(), SettingBrandName, "Hotel Heidejäger")
	rec := httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil))
	var raw map[string]any
	json.Unmarshal(rec.Body.Bytes(), &raw)
	if raw["name"] != "Hotel Heidejäger" || raw["short_name"] != "HotelMail" {
		t.Errorf("Name: %v / %v", raw["name"], raw["short_name"])
	}
}
