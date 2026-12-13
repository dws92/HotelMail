package web

import (
	"strings"
	"testing"
)

func TestTheme(t *testing.T) {
	e := newEnv(t)
	e.addUser(t, "max", "Max", "user")
	admin := e.client(t)
	admin.loginAs("anna")
	user := e.client(t)
	user.loginAs("max")

	// nur feste Werte – kein CSS einschleusen
	for _, bad := range []string{
		`{"theme":{"accent":"red;}body{display:none","mode":"hell","header":"neutral","size":"normal"}}`,
		`{"theme":{"accent":"#123456","mode":"pink","header":"neutral","size":"normal"}}`,
		`{"theme":{"accent":"#12345","mode":"hell","header":"neutral","size":"normal"}}`,
		`{"theme":{"accent":"#123456","mode":"hell","header":"neutral","size":"normal","density":"riesig"}}`,
		`{"theme":{"accent":"#123456","mode":"hell","header":"neutral","size":"normal","avatars":"x;}"}}`,
	} {
		if code := user.json("POST", "/api/theme", bad, nil); code != 400 {
			t.Fatalf("ungültiges Design angenommen (%d): %s", code, bad)
		}
	}
	good := `{"theme":{"accent":"#8a2846","mode":"dunkel","header":"farbig","size":"gross","density":"geraeumig","avatars":"an"}}`
	if code := user.json("POST", "/api/theme", good, nil); code != 200 {
		t.Fatalf("eigene Farben: %d", code)
	}
	var me struct {
		User         struct{ Theme string }
		DefaultTheme string
	}
	user.json("GET", "/api/me", "", &me)
	if !strings.Contains(me.User.Theme, "#8a2846") || !strings.Contains(me.User.Theme, `"density":"geraeumig"`) || me.DefaultTheme != "" {
		t.Fatalf("me: %+v", me)
	}

	// Standard für alle nur durch Admins
	forAll := `{"theme":{"accent":"#1f6f6b","mode":"hell","header":"neutral","size":"normal"},"forAll":true}`
	if code := user.json("POST", "/api/theme", forAll, nil); code != 403 {
		t.Fatalf("Mitarbeiter setzt Standard: %d", code)
	}
	if code := admin.json("POST", "/api/theme", forAll, nil); code != 200 {
		t.Fatalf("Admin setzt Standard: %d", code)
	}
	var info struct{ Theme string }
	e.client(t).json("GET", "/api/info", "", &info)
	if !strings.Contains(info.Theme, "#1f6f6b") {
		t.Fatalf("Anmeldeseite ohne Hausfarbe: %q", info.Theme)
	}
	// eigene Farben bleiben, bis man zurücksetzt
	user.json("GET", "/api/me", "", &me)
	if !strings.Contains(me.User.Theme, "#8a2846") || !strings.Contains(me.DefaultTheme, "#1f6f6b") {
		t.Fatalf("nach Standard: %+v", me)
	}
	if code := user.json("POST", "/api/theme", `{"reset":true}`, nil); code != 200 {
		t.Fatalf("zurücksetzen: %d", code)
	}
	user.json("GET", "/api/me", "", &me)
	if me.User.Theme != "" {
		t.Fatal("eigene Farben nicht zurückgesetzt")
	}
}
