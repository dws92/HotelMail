package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"hotelmail/internal/risk"
	"hotelmail/internal/store"
)

// Keine KI-Vorschläge für bestimmte Absender: ganze Adressen („info@firma.de“)
// oder Domains („@firma.de“, gilt auch für Unterdomains). Gepflegt in den
// KI-Einstellungen; jeder Mitarbeiter kann aus dem KI-Feld einer Mail heraus
// den Absender ergänzen oder wieder freigeben.
const (
	SettingAIBlocked = "ai_blocked" // JSON: []string
	maxAIBlocked     = 1000
)

var (
	blockDomainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	blockLocalRe  = regexp.MustCompile(`^[a-z0-9.!#$%&'*+/=?^_{|}~-]{1,64}$`)
)

// cleanBlockEntry: „Name <a@b.de>“, „a@b.de“, „@b.de“ oder „b.de“ → „a@b.de“ bzw. „@b.de“.
func cleanBlockEntry(raw string) (string, error) {
	e := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.LastIndex(e, "<"); i >= 0 && strings.HasSuffix(e, ">") {
		e = e[i+1 : len(e)-1]
	}
	e = strings.TrimSuffix(strings.TrimSpace(e), ".")
	bad := errors.New("„" + strings.TrimSpace(raw) + "“ ist keine Mail-Adresse oder Domain")
	local, domain, hasAt := strings.Cut(e, "@")
	if !hasAt {
		local, domain = "", e
	}
	if !blockDomainRe.MatchString(domain) || (local != "" && !blockLocalRe.MatchString(local)) {
		return "", bad
	}
	return local + "@" + domain, nil
}

func (s *Server) aiBlocked(ctx context.Context) []string {
	var list []string
	_ = json.Unmarshal([]byte(s.st.Setting(ctx, SettingAIBlocked)), &list)
	if list == nil {
		list = []string{}
	}
	return list
}

func (s *Server) setAIBlocked(ctx context.Context, list []string) error {
	slices.Sort(list)
	list = slices.Compact(list)
	if list == nil {
		list = []string{}
	}
	b, _ := json.Marshal(list)
	return s.st.SetSetting(ctx, SettingAIBlocked, string(b))
}

// cleanBlockList prüft die Liste aus den Einstellungen (leere Zeilen fallen weg).
func cleanBlockList(in []string) ([]string, error) {
	out := []string{}
	for _, raw := range in {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		e, err := cleanBlockEntry(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if len(out) > maxAIBlocked {
		return nil, errors.New("höchstens 1000 Einträge")
	}
	return out, nil
}

// blockedBy: der Eintrag, der für diese Absenderadresse greift ("" = keiner).
func blockedBy(list []string, from string) string {
	from = strings.ToLower(strings.TrimSpace(from))
	_, dom, ok := strings.Cut(from, "@")
	if !ok || dom == "" {
		return ""
	}
	for _, e := range list {
		if e == from {
			return e
		}
		if d, ok := strings.CutPrefix(e, "@"); ok && (dom == d || strings.HasSuffix(dom, "."+d)) {
			return e
		}
	}
	return ""
}

// handleAIBlock: aus dem KI-Feld einer Mail – Absender (Adresse oder Domain)
// sperren bzw. wieder freigeben. Der Eintrag ergibt sich aus der Mail selbst.
func (s *Server) handleAIBlock(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	var in struct {
		Scope string `json:"scope"` // address | domain
		Off   bool   `json:"off"`   // wieder freigeben
	}
	if err := readJSON(w, r, &in, 256); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	m, f, err := s.allowedMessage(r, id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Nachricht nicht gefunden")
		return
	}
	ctx := r.Context()
	list := s.aiBlocked(ctx)
	var what string
	if in.Off {
		e := blockedBy(list, m.FromAddr)
		if e == "" {
			writeJSON(w, s.aiView(ctx, m, f))
			return
		}
		list = slices.DeleteFunc(list, func(x string) bool { return x == e })
		what = "freigegeben: " + e
	} else {
		e, err := cleanBlockEntry(m.FromAddr)
		if err != nil {
			httpError(w, http.StatusBadRequest, "Die Absenderadresse dieser Mail ist ungültig.")
			return
		}
		if in.Scope == "domain" {
			dom := e[strings.Index(e, "@")+1:]
			if risk.Freemail(dom) {
				httpError(w, http.StatusBadRequest, "„"+dom+"“ ist ein allgemeiner Mail-Anbieter – bitte nur die Adresse sperren.")
				return
			}
			e = "@" + dom
		} else if in.Scope != "address" {
			httpError(w, http.StatusBadRequest, "ungültige Anfrage")
			return
		}
		if len(list) >= maxAIBlocked {
			httpError(w, http.StatusBadRequest, "Die Liste ist voll (höchstens 1000 Einträge).")
			return
		}
		list = append(list, e)
		what = "gesperrt: " + e
		// angefangene oder fertige automatische Vorschläge zu dieser Mail verwerfen
		if d, err := s.st.AIDraft(ctx, f.AccountID, m.MessageID); err == nil && m.MessageID != "" && d.Status != store.AIWorking {
			_ = s.st.DeleteAIDraft(ctx, f.AccountID, m.MessageID)
		}
	}
	if err := s.setAIBlocked(ctx, list); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, userFrom(r).ID, "ai.block", what, s.clientIP(r))
	writeJSON(w, s.aiView(ctx, m, f))
}
