package web

import (
	"strings"
	"testing"

	"hotelmail/internal/risk"
)

func TestSenderListAPI(t *testing.T) {
	t.Cleanup(func() { risk.SetCustom(nil) })
	e := newEnv(t)
	e.addUser(t, "max", "Max", "user")
	user := e.client(t)
	user.loginAs("max")
	if code := user.json("GET", "/api/admin/senderlist", "", nil); code != 403 {
		t.Fatalf("Mitarbeiter darf Liste sehen: %d", code)
	}
	if code := user.json("POST", "/api/admin/senderlist", `{"custom":[]}`, nil); code != 403 {
		t.Fatalf("Mitarbeiter darf Liste ändern: %d", code)
	}

	c := e.client(t)
	c.loginAs("anna")
	var list struct {
		Custom  []risk.Brand
		Builtin []risk.Brand
	}
	if code := c.json("GET", "/api/admin/senderlist", "", &list); code != 200 || len(list.Custom) != 0 || len(list.Builtin) < 20 {
		t.Fatalf("Liste laden: %d %+v", code, list)
	}
	for _, bad := range []string{
		`{"custom":[{"name":"Firma","domains":["nicht gültig"]}]}`,
		`{"custom":[{"name":"Firma","domains":[]}]}`,
		`{"custom":[{"name":"Firma","domains":["a.de"]},{"name":"firma","domains":["b.de"]}]}`,
		`{"custom":[{"name":"Firma","domains":["a.de"],"extra":1}]}`,
	} {
		if code := c.json("POST", "/api/admin/senderlist", bad, nil); code != 400 {
			t.Fatalf("ungültige Liste angenommen (%d): %s", code, bad)
		}
	}

	var check risk.Result
	probe := `{"from":"Muster PMS <support@muster-pms-hilfe.com>"}`
	c.json("POST", "/api/admin/senderlist/check", probe, &check)
	if check.Phish >= risk.Suspicious {
		t.Fatalf("vorher schon Warnung: %+v", check)
	}
	if code := c.json("POST", "/api/admin/senderlist", `{"custom":[{"name":"Muster PMS","domains":["https://muster-pms.de/"]}]}`, &list); code != 200 ||
		len(list.Custom) != 1 || list.Custom[0].Domains[0] != "muster-pms.de" {
		t.Fatalf("speichern: %d %+v", code, list)
	}
	c.json("POST", "/api/admin/senderlist/check", probe, &check)
	if check.Phish < risk.Suspicious || !strings.Contains(strings.Join(check.Reasons, " "), "Muster PMS") {
		t.Fatalf("nach dem Speichern keine Warnung: %+v", check)
	}
	if code := c.json("POST", "/api/admin/senderlist/check", `{"from":"kein absender"}`, nil); code != 400 {
		t.Fatalf("ungültiger Probe-Absender: %d", code)
	}

	// Nach einem Neustart wird die gespeicherte Liste wieder geladen.
	risk.SetCustom(nil)
	New(Config{}, e.st, nil, nil, nil, e.srv.log)
	if r := risk.Analyze(risk.Input{FromName: "Muster PMS", FromAddr: "a@muster-pms-hilfe.com"}); r.Phish < risk.Suspicious {
		t.Fatalf("Liste nach Neustart nicht geladen: %+v", r)
	}
}
