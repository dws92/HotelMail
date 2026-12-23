package web

import (
	"html/template"
	"net/http"
	"regexp"
	"strings"
)

// Seite /verbinden: ein Gerät einmalig mit HotelMail verbinden.
// Sie ist ohne Anmeldung und auch über http:// erreichbar (vor dem Vertrauen gibt
// es ja noch kein HTTPS ohne Warnung). Angeboten wird nur das öffentliche
// Stammzertifikat – nie ein Schlüssel. Zur Sicherheit zeigt die Seite den
// Fingerabdruck, den man mit dem am Server angezeigten vergleichen kann.

const connectPath = "/verbinden"
const connectCertPath = "/verbinden/hotelmail.crt"

var connectHostRe = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]{1,5})?$|^\[[0-9A-Fa-f:.]+\](:[0-9]{1,5})?$`)

type connectView struct {
	Name     string
	Device   string // windows | mac | iphone | android | anders
	HasCA    bool
	FP       string // kurzer Fingerabdruck zum Vergleichen
	FPFull   string
	Continue string // Adresse von HotelMail über https://
	Secure   bool   // diese Seite wurde schon über https geladen
}

func deviceOf(ua string) string {
	switch {
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"):
		return "iphone"
	case strings.Contains(ua, "Android"):
		return "android"
	case strings.Contains(ua, "Macintosh"):
		return "mac"
	case strings.Contains(ua, "Windows"):
		return "windows"
	}
	return "anders"
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	v := connectView{Name: strings.TrimSpace(s.brand(r.Context()).Name), Device: deviceOf(r.UserAgent()), Secure: r.TLS != nil}
	if v.Name == "" {
		v.Name = "HotelMail"
	}
	host := r.Host
	if !connectHostRe.MatchString(host) {
		host = ""
	}
	if host != "" {
		s.tlsm.Learn(host) // z. B. IP der NAS bei Docker ins Zertifikat aufnehmen
	}
	if s.tlsm != nil && s.tlsm.Enabled() && host != "" {
		v.Continue = "https://" + host + "/"
	} else {
		v.Continue = "/"
	}
	if _, fp := s.tlsm.CADER(); fp != "" {
		v.HasCA, v.FPFull = true, fp
		v.FP = fp[:23] // die ersten 8 Bytes – reicht zum Vergleichen
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = connectTpl.Execute(w, v)
}

func (s *Server) handleConnectCert(w http.ResponseWriter, r *http.Request) {
	der, _ := s.tlsm.CADER()
	if der == nil {
		http.NotFound(w, r)
		return
	}
	// DER mit diesem Typ: Windows, macOS, iPhone und Android erkennen die Datei als Zertifikat
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="hotelmail.crt"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(der)
}

var connectTpl = template.Must(template.New("v").Parse(`<!DOCTYPE html>
<html lang="de"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Mit {{.Name}} verbinden</title><link rel="stylesheet" href="/static/verbinden.css"></head>
<body><main>
<h1>Mit {{.Name}} verbinden</h1>
{{if not .HasCA}}
<p>Für dieses Gerät ist nichts einzurichten.</p>
<p><a class="btn primary" href="{{.Continue}}">Weiter zu {{.Name}}</a></p>
{{else}}
<p class="lead">Einmal pro Gerät: das Sicherheitszertifikat von {{.Name}} installieren. Danach öffnet sich {{.Name}}
ohne Warnung – dauerhaft.</p>

<section class="step"><h2><span>1</span> Zertifikat laden</h2>
<p><a class="btn primary" href="/verbinden/hotelmail.crt" download>Zertifikat herunterladen</a></p>
<p class="fp">Prüfcode: <b>{{.FP}}</b><br><small>Muss mit dem Prüfcode in {{.Name}} übereinstimmen (Einstellungen → System &amp; Port,
oder bei der Person, die {{.Name}} eingerichtet hat).</small></p>
</section>

<section class="step"><h2><span>2</span> Installieren</h2>
<details {{if eq .Device "windows"}}open{{end}}><summary>Windows (Edge, Chrome)</summary><ol>
<li>Die heruntergeladene Datei <b>hotelmail.crt</b> öffnen → <b>Zertifikat installieren …</b></li>
<li><b>Aktueller Benutzer</b> → Weiter</li>
<li><b>Alle Zertifikate in folgendem Speicher speichern</b> → Durchsuchen → <b>Vertrauenswürdige Stammzertifizierungsstellen</b> → OK → Weiter → Fertig stellen</li>
<li>Die Sicherheitswarnung mit <b>Ja</b> bestätigen. Den Browser einmal schließen und neu öffnen.</li>
</ol></details>
<details><summary>Firefox (alle Systeme)</summary><ol>
<li>Firefox-Menü → <b>Einstellungen</b> → <b>Datenschutz &amp; Sicherheit</b> → ganz unten <b>Zertifikate anzeigen …</b></li>
<li>Reiter <b>Zertifizierungsstellen</b> → <b>Importieren …</b> → <b>hotelmail.crt</b> wählen</li>
<li>Haken bei <b>Dieser CA vertrauen, um Websites zu identifizieren</b> → OK</li>
</ol></details>
<details {{if eq .Device "iphone"}}open{{end}}><summary>iPhone / iPad</summary><ol>
<li>Diese Seite in <b>Safari</b> öffnen und oben auf „Zertifikat herunterladen“ tippen → <b>Erlauben</b></li>
<li><b>Einstellungen</b> öffnen → oben <b>Profil geladen</b> → <b>Installieren</b> (Code eingeben)</li>
<li><b>Einstellungen → Allgemein → Info → Zertifikatsvertrauenseinstellungen</b> → bei „HotelMail …“ den Schalter einschalten</li>
</ol></details>
<details {{if eq .Device "android"}}open{{end}}><summary>Android</summary><ol>
<li>Zertifikat herunterladen (oben)</li>
<li><b>Einstellungen</b> → im Suchfeld <b>Zertifikat</b> eingeben → <b>CA-Zertifikat</b> (bzw. „Zertifikat installieren“)</li>
<li><b>Trotzdem installieren</b> → die Datei <b>hotelmail.crt</b> aus „Downloads“ wählen</li>
</ol></details>
<details {{if eq .Device "mac"}}open{{end}}><summary>Mac (Safari, Chrome)</summary><ol>
<li>Die Datei <b>hotelmail.crt</b> öffnen – die Schlüsselbundverwaltung startet → <b>Hinzufügen</b></li>
<li>Im Schlüsselbund „Anmeldung“ den Eintrag <b>HotelMail …</b> doppelklicken → <b>Vertrauen</b> → „Bei Verwendung dieses Zertifikats“: <b>Immer vertrauen</b></li>
</ol></details>
</section>

<section class="step"><h2><span>3</span> Fertig</h2>
<p><a class="btn primary" href="{{.Continue}}">Weiter zu {{.Name}}</a></p>
<p><small>Erscheint noch eine Warnung, ist das Zertifikat noch nicht installiert oder der Browser noch nicht neu gestartet.
Am besten danach die Adresse als Lesezeichen speichern.</small></p>
</section>
<p class="note"><small>Das Zertifikat gilt nur für {{.Name}} im eigenen Netz (Rechnername, private IP-Adressen) – es kann keine anderen
Webseiten bestätigen. Vollständiger Fingerabdruck (SHA-256): <code>{{.FPFull}}</code></small></p>
{{end}}
</main></body></html>
`))
