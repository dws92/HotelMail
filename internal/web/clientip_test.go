package web

import (
	"net/http/httptest"
	"testing"
)

func TestClientIPProxyTrust(t *testing.T) {
	s := &Server{cfg: Config{TrustProxy: true}}
	req := func(peer, realIP, xff string) string {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = peer
		if realIP != "" {
			r.Header.Set("X-Real-IP", realIP)
		}
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		return s.clientIP(r)
	}
	// vom Reverse-Proxy im Hausnetz: dessen Angabe zählt
	if ip := req("192.168.1.62:5000", "203.0.113.7", ""); ip != "203.0.113.7" {
		t.Errorf("Proxy-Angabe ignoriert: %s", ip)
	}
	if ip := req("172.17.0.1:5000", "", "198.51.100.1, 203.0.113.8"); ip != "203.0.113.8" {
		t.Errorf("X-Forwarded-For: %s", ip)
	}
	// direkt aus dem Internet: selbst gesetzte Angaben zählen nicht (sonst Sperre umgehbar)
	if ip := req("203.0.113.50:5000", "10.0.0.1", "192.168.1.5"); ip != "203.0.113.50" {
		t.Errorf("gefälschte Adresse übernommen: %s", ip)
	}
	// Unsinn im Kopf wird nicht als Schlüssel benutzt
	if ip := req("192.168.1.62:5000", "x\nlevel=INFO", ""); ip != "192.168.1.62" {
		t.Errorf("ungültige Angabe übernommen: %q", ip)
	}
	s.cfg.TrustProxy = false
	if ip := req("192.168.1.62:5000", "203.0.113.7", ""); ip != "192.168.1.62" {
		t.Errorf("ohne HM_TRUST_PROXY übernommen: %s", ip)
	}
}

func TestSameOriginForwardedHost(t *testing.T) {
	s := &Server{cfg: Config{TrustProxy: true}}
	r := httptest.NewRequest("POST", "http://hotelmail:8080/api/x", nil)
	r.Header.Set("X-Forwarded-Host", "mail.example.de")
	r.RemoteAddr = "192.168.1.62:1"
	if !s.sameOrigin("https://mail.example.de", r) {
		t.Error("Proxy-Host nicht anerkannt")
	}
	r.RemoteAddr = "203.0.113.50:1"
	if s.sameOrigin("https://mail.example.de", r) {
		t.Error("Host-Angabe von außen anerkannt")
	}
}

func TestNoStaticListing(t *testing.T) {
	s := &Server{cfg: Config{}}
	h := s.Handler()
	for _, p := range []string{"/static/", "/static/icons/"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != 404 {
			t.Errorf("%s: %d – Verzeichnisliste?", p, w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/static/app.js", nil))
	if w.Code != 200 {
		t.Errorf("app.js: %d", w.Code)
	}
}

func TestPersonalHostBlocksInternal(t *testing.T) {
	for _, h := range []string{"127.0.0.1", "192.168.1.18", "10.0.0.5", "172.16.3.4", "169.254.169.254", "[::1]", "fd00::1"} {
		if err := checkPersonalHost(t.Context(), h); err == nil {
			t.Errorf("%s für eigenes Postfach erlaubt", h)
		}
	}
	if err := checkPersonalHost(t.Context(), "203.0.113.10"); err != nil {
		t.Errorf("öffentliche Adresse abgelehnt: %v", err)
	}
}
