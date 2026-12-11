package risk

import (
	"encoding/base64"
	"net/url"
	"strings"
)

// Link-Schutzdienste von Mail-Gateways (Sophos, Microsoft Defender, Proofpoint …)
// schreiben jeden Link einer Mail auf ihre eigene Adresse um, um ihn beim Klick zu
// prüfen. Antwortet jemand aus einer so geschützten Firma, stehen diese Links auch im
// zitierten Text. Ohne Entpacken sähe das aus wie „zeigt heidejaeger.de an, führt
// aber auf protection.sophos.com“ – ein Fehlalarm. Deshalb wird das eigentliche Ziel
// herausgelöst und geprüft. Das ist auch sicherer: Angreifer nutzen solche Dienste,
// um Phishing-Adressen zu verstecken – geprüft wird jetzt die versteckte Adresse.

// unwrapURL liefert das eigentliche Ziel eines Schutz-Links (auch mehrfach
// verpackt). ok=false: kein bekannter Schutzdienst oder Ziel nicht lesbar.
func unwrapURL(u *url.URL) (inner *url.URL, ok bool) {
	for range 4 {
		next := unwrapOnce(u)
		if next == nil {
			return u, ok
		}
		u, ok = next, true
	}
	return u, ok
}

func unwrapOnce(u *url.URL) *url.URL {
	host := strings.ToLower(u.Hostname())
	q := u.Query()
	switch {
	// Sophos Email: https://eu-central-1.protection.sophos.com?d=…&u=<base64(URL)>&…
	case strings.HasSuffix(host, ".protection.sophos.com"):
		if t := decodeB64(q.Get("u")); t != "" {
			return parseTarget(t)
		}
		return domainOnly(q.Get("d"))
	// Microsoft Defender Safe Links: https://eur01.safelinks.protection.outlook.com/?url=…
	case strings.HasSuffix(host, ".safelinks.protection.outlook.com"), strings.HasSuffix(host, ".safelinks.protection.office365.us"):
		return parseTarget(q.Get("url"))
	// Proofpoint v3: https://urldefense.com/v3/__https://ziel.de/pfad__;!!…
	case host == "urldefense.com" && strings.HasPrefix(u.Path, "/v3/__"):
		raw := u.EscapedPath()
		if u.RawQuery != "" {
			raw += "?" + u.RawQuery
		}
		raw = strings.TrimPrefix(raw, "/v3/__")
		if i := strings.Index(raw, "__;"); i >= 0 {
			raw = raw[:i]
		} else if i := strings.LastIndex(raw, "__"); i >= 0 {
			raw = raw[:i]
		}
		return parseTarget(raw)
	// Proofpoint v2: https://urldefense.proofpoint.com/v2/url?u=https-3A__ziel.de_pfad&…
	case (host == "urldefense.proofpoint.com" || host == "urldefense.com") && strings.HasPrefix(u.Path, "/v2/url"):
		t := strings.NewReplacer("-", "%", "_", "/").Replace(q.Get("u"))
		if d, err := url.PathUnescape(t); err == nil {
			return parseTarget(d)
		}
	// Barracuda: https://linkprotect.cudasvc.com/url?a=…
	case host == "linkprotect.cudasvc.com":
		return parseTarget(q.Get("a"))
	// Trend Micro: https://…trendmicro.com/wis/clicktime/v1/query?url=…
	case (strings.HasSuffix(host, ".trendmicro.com") || strings.HasSuffix(host, ".trendmicro.eu")) && strings.Contains(u.Path, "/clicktime/"):
		return parseTarget(q.Get("url"))
	// Mimecast: https://protect-eu.mimecast.com/s/…?domain=ziel.de (Ziel selbst verschlüsselt)
	case strings.HasPrefix(host, "protect") && strings.HasSuffix(host, ".mimecast.com"):
		return domainOnly(q.Get("domain"))
	}
	return nil
}

func parseTarget(s string) *url.URL {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	t, err := url.Parse(s)
	if err != nil || (t.Scheme != "http" && t.Scheme != "https") || t.Hostname() == "" {
		return nil
	}
	return t
}

// domainOnly: Dienste, die nur die Ziel-Domain verraten.
func domainOnly(d string) *url.URL {
	d = strings.ToLower(strings.TrimSpace(d))
	if d == "" || strings.ContainsAny(d, "/?#@: ") {
		return nil
	}
	return &url.URL{Scheme: "https", Host: d}
}

func decodeB64(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return string(b)
		}
	}
	return ""
}
