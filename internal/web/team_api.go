package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"hotelmail/internal/mailparse"
	"hotelmail/internal/risk"
	"hotelmail/internal/store"
)

// --- Wer bearbeitet gerade was? (Kollisionswarnung) --------------------------------
// Nur im Arbeitsspeicher: „Anna antwortet gerade“ gilt 3 Minuten und wird vom
// Browser regelmäßig erneuert, solange das Antwortfenster offen ist.

type presence struct {
	mu sync.Mutex
	m  map[string]map[int64]presenceEntry
}

type presenceEntry struct {
	name  string
	until time.Time
}

func (p *presence) set(key string, u *store.User, on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string]map[int64]presenceEntry{}
	}
	if !on {
		delete(p.m[key], u.ID)
		return
	}
	if p.m[key] == nil {
		p.m[key] = map[int64]presenceEntry{}
	}
	p.m[key][u.ID] = presenceEntry{name: u.DisplayName, until: time.Now().Add(3 * time.Minute)}
}

func (p *presence) others(key string, self int64) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []string{}
	for id, e := range p.m[key] {
		if time.Now().After(e.until) {
			delete(p.m[key], id)
			continue
		}
		if id != self {
			out = append(out, e.name)
		}
	}
	sort.Strings(out)
	return out
}

// --- Benutzer & Profil -------------------------------------------------------------------

func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	us, err := s.st.ListUsers(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := []map[string]any{}
	for _, u := range us {
		if !u.Disabled {
			out = append(out, map[string]any{"id": u.ID, "username": u.Username, "displayName": u.DisplayName, "position": u.Position})
		}
	}
	writeJSON(w, out)
}

func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var in struct {
		DisplayName string `json:"displayName"`
		Position    string `json:"position"`
		Phone       string `json:"phone"`
		Email       string `json:"email"`
	}
	if err := readJSON(w, r, &in, 4096); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if in.DisplayName == "" || len(in.DisplayName) > 100 || len(in.Position) > 100 || len(in.Phone) > 50 {
		httpError(w, http.StatusBadRequest, "Name fehlt oder Angaben zu lang")
		return
	}
	if in.Email != "" {
		a, err := mail.ParseAddress(in.Email)
		if err != nil {
			httpError(w, http.StatusBadRequest, "ungültige E-Mail-Adresse")
			return
		}
		in.Email = a.Address
	}
	if err := s.st.UpdateProfile(r.Context(), u.ID, in.DisplayName, strings.TrimSpace(in.Position), strings.TrimSpace(in.Phone), in.Email); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// --- Interne Kommunikation pro Mail -----------------------------------------------------

func (s *Server) messageFor(w http.ResponseWriter, r *http.Request) (*store.Message, bool) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return nil, false
	}
	m, _, err := s.allowedMessage(r, id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Nachricht nicht gefunden")
		return nil, false
	}
	return m, true
}

// teamMessage: wie messageFor, aber nur in Firmenpostfächern – in eigenen
// Postfächern gibt es keine Notizen, Zuständigkeiten oder Prioritäten.
func (s *Server) teamMessage(w http.ResponseWriter, r *http.Request) (*store.Message, bool) {
	m, ok := s.messageFor(w, r)
	if !ok {
		return nil, false
	}
	if a, err := s.access(r); err != nil || a.PersonalFolder(m.FolderID) {
		httpError(w, http.StatusBadRequest, "Im eigenen Postfach gibt es keine Team-Funktionen.")
		return nil, false
	}
	return m, true
}

func (s *Server) teamState(r *http.Request, m *store.Message) (map[string]any, error) {
	u := userFrom(r)
	key := m.Key()
	cs, err := s.st.Comments(r.Context(), key)
	if err != nil {
		return nil, err
	}
	a, err := s.st.Assignment(r.Context(), key)
	if err != nil {
		return nil, err
	}
	s.st.MarkNotificationsRead(r.Context(), u.ID, key)
	// Notizen der übrigen Mails desselben Gesprächs (auch aus anderen Ordnern)
	thread, err := s.st.Thread(r.Context(), m)
	if err != nil {
		return nil, err
	}
	acc, err := s.access(r)
	if err != nil {
		return nil, err
	}
	thread = visible(acc, thread)
	tc, err := s.st.ThreadComments(r.Context(), thread, m)
	if err != nil {
		return nil, err
	}
	return map[string]any{"comments": cs, "assignment": a, "replying": s.presence.others(key, u.ID),
		"priority": s.st.Priority(r.Context(), key), "threadComments": tc}, nil
}

// handleThread: alle Mails des Gesprächs, über alle Ordner hinweg.
func (s *Server) handleThread(w http.ResponseWriter, r *http.Request) {
	m, ok := s.messageFor(w, r)
	if !ok {
		return
	}
	thread, err := s.st.Thread(r.Context(), m)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	a, err := s.access(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"messages": visible(a, thread)})
}

func (s *Server) handlePriority(w http.ResponseWriter, r *http.Request) {
	m, ok := s.teamMessage(w, r)
	if !ok {
		return
	}
	var in struct {
		Level int `json:"level"`
	}
	if err := readJSON(w, r, &in, 256); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	switch in.Level {
	case 0, store.PrioUrgent, store.PrioHigh, store.PrioLow:
	default:
		httpError(w, http.StatusBadRequest, "ungültige Priorität")
		return
	}
	u := userFrom(r)
	if err := s.st.SetPriority(r.Context(), m.Key(), in.Level, u.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), u.ID, "priority", fmt.Sprintf("%d %s", in.Level, m.Subject), s.clientIP(r))
	writeJSON(w, map[string]any{"priority": in.Level})
}

// handleImportant: Ansicht „Wichtig“ – dringend und hoch, noch nicht erledigt.
func (s *Server) handleImportant(w http.ResponseWriter, r *http.Request) {
	a, err := s.access(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	msgs, err := s.st.Important(r.Context(), 0, teamFolders(a))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"messages": visible(a, msgs), "more": false})
}

func (s *Server) handleTeam(w http.ResponseWriter, r *http.Request) {
	m, ok := s.messageFor(w, r)
	if !ok {
		return
	}
	if a, err := s.access(r); err == nil && a.PersonalFolder(m.FolderID) {
		writeJSON(w, map[string]any{"personal": true, "comments": []any{}, "replying": []any{}, "threadComments": []any{}})
		return
	}
	st, err := s.teamState(r, m)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, st)
}

func (s *Server) handleAddComment(w http.ResponseWriter, r *http.Request) {
	m, ok := s.teamMessage(w, r)
	if !ok {
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	if err := readJSON(w, r, &in, 32<<10); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" || utf8.RuneCountInString(in.Body) > 5000 {
		httpError(w, http.StatusBadRequest, "Nachricht leer oder zu lang (max. 5000 Zeichen)")
		return
	}
	if _, err := s.st.AddComment(r.Context(), m.Key(), userFrom(r), in.Body); err != nil {
		s.internalError(w, r, err)
		return
	}
	st, err := s.teamState(r, m)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, st)
}

func (s *Server) handleDeleteComment(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	if err := s.st.DeleteComment(r.Context(), id, userFrom(r)); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpError(w, http.StatusForbidden, "nur eigene Nachrichten können gelöscht werden")
			return
		}
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAssign(w http.ResponseWriter, r *http.Request) {
	m, ok := s.teamMessage(w, r)
	if !ok {
		return
	}
	var in struct {
		UserID int64  `json:"userId"`
		Status string `json:"status"`
	}
	if err := readJSON(w, r, &in, 1024); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if in.Status == "" {
		in.Status = "offen"
	}
	if in.UserID != 0 {
		if target, err := s.st.UserByID(r.Context(), in.UserID); err != nil || target.Disabled {
			httpError(w, http.StatusBadRequest, "unbekannter Mitarbeiter")
			return
		}
	}
	u := userFrom(r)
	if err := s.st.Assign(r.Context(), m.Key(), in.UserID, in.Status, u); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.st.Audit(r.Context(), u.ID, "assign", m.Subject, s.clientIP(r))
	st, err := s.teamState(r, m)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, st)
}

func (s *Server) handlePresence(w http.ResponseWriter, r *http.Request) {
	m, ok := s.teamMessage(w, r)
	if !ok {
		return
	}
	var in struct {
		Replying bool `json:"replying"`
	}
	if err := readJSON(w, r, &in, 256); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	s.presence.set(m.Key(), userFrom(r), in.Replying)
	writeJSON(w, map[string]any{"replying": s.presence.others(m.Key(), userFrom(r).ID)})
}

func (s *Server) handleForMe(w http.ResponseWriter, r *http.Request) {
	a, err := s.access(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	msgs, notes, err := s.st.ForMe(r.Context(), userFrom(r).ID, teamFolders(a))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	msgs = visible(a, msgs)
	byID := map[int64]*store.Notification{}
	for _, m := range msgs {
		byID[m.ID] = notes[m.Key()]
	}
	writeJSON(w, map[string]any{"messages": msgs, "notes": byID, "more": false})
}

func (s *Server) handleCounts(w http.ResponseWriter, r *http.Request) {
	unread, open, err := s.st.MyCounts(r.Context(), userFrom(r).ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	important := 0
	if a, err := s.access(r); err == nil {
		if msgs, err := s.st.Important(r.Context(), 0, teamFolders(a)); err == nil {
			important = len(msgs)
		}
	}
	writeJSON(w, map[string]any{"unread": unread, "open": open, "important": important})
}

// --- Vorlagen ----------------------------------------------------------------------------

func (s *Server) handleTemplates(w http.ResponseWriter, r *http.Request) {
	ts, err := s.st.Templates(r.Context(), userFrom(r).ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, ts)
}

func (s *Server) handleSaveTemplate(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var req struct {
		store.Template
		Shared *bool `json:"shared"` // fehlt = für alle (wie bisher)
	}
	if err := readJSON(w, r, &req, 8<<20); err != nil { // Platz für Bilder (Logo, Fotos)
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	in := req.Template
	in.Shared = req.Shared == nil || *req.Shared
	in.Name, in.Category = strings.TrimSpace(in.Name), strings.TrimSpace(in.Category)
	if len(in.BodyHTML) > 6<<20 {
		httpError(w, http.StatusBadRequest, "Vorlage zu groß (Bilder zusammen höchstens etwa 4 MB)")
		return
	}
	if strings.TrimSpace(in.BodyHTML) != "" {
		in.BodyHTML = mailparse.SanitizeEditable(in.BodyHTML)
		in.Body = mailparse.ComposeText(in.BodyHTML)
		if strings.TrimSpace(in.Body) == "" && strings.Contains(in.BodyHTML, "<img") {
			in.Body = "[Bild]"
		}
	} else {
		in.BodyHTML = ""
	}
	if in.Name == "" || strings.TrimSpace(in.Body) == "" {
		httpError(w, http.StatusBadRequest, "Name und Text sind erforderlich")
		return
	}
	if len(in.Name) > 120 || len(in.Category) > 60 || len(in.Subject) > 300 || len(in.Body) > 50000 {
		httpError(w, http.StatusBadRequest, "Angaben zu lang")
		return
	}
	if in.ID != 0 {
		old, err := s.st.Template(r.Context(), in.ID)
		if err != nil {
			httpError(w, http.StatusNotFound, "Vorlage nicht gefunden")
			return
		}
		if !old.Visible(u.ID) { // persönliche Vorlagen anderer – auch für Admins nicht sichtbar
			httpError(w, http.StatusNotFound, "Vorlage nicht gefunden")
			return
		}
		if old.CreatedBy != u.ID && old.CreatedBy != 0 && !u.IsAdmin() {
			httpError(w, http.StatusForbidden, "nur eigene Vorlagen können geändert werden")
			return
		}
		in.CreatedBy = old.CreatedBy
	} else {
		in.CreatedBy = u.ID
	}
	if err := s.st.SaveTemplate(r.Context(), &in); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), u.ID, "template.save", in.Name, s.clientIP(r))
	writeJSON(w, in)
}

func (s *Server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	id, _ := pathID(r, "id")
	t, err := s.st.Template(r.Context(), id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Vorlage nicht gefunden")
		return
	}
	if !t.Visible(u.ID) {
		httpError(w, http.StatusNotFound, "Vorlage nicht gefunden")
		return
	}
	if t.CreatedBy != u.ID && t.CreatedBy != 0 && !u.IsAdmin() {
		httpError(w, http.StatusForbidden, "nur eigene Vorlagen können gelöscht werden")
		return
	}
	if err := s.st.DeleteTemplate(r.Context(), id); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), u.ID, "template.delete", t.Name, s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleTemplateUsed(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	if t, err := s.st.Template(r.Context(), id); err == nil && t.Visible(userFrom(r).ID) {
		s.st.TemplateUsed(r.Context(), id)
	}
	writeJSON(w, map[string]any{"ok": true})
}

// --- Sichere Absender ---------------------------------------------------------------------

func (s *Server) handleSafeSenders(w http.ResponseWriter, r *http.Request) {
	l, err := s.st.SafeSenders(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, l)
}

func (s *Server) handleAddSafeSender(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Pattern string `json:"pattern"`
	}
	if err := readJSON(w, r, &in, 1024); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	p := strings.ToLower(strings.TrimSpace(in.Pattern))
	valid := false
	if strings.HasPrefix(p, "@") {
		valid = len(p) > 3 && strings.Contains(p[1:], ".") && !strings.ContainsAny(p[1:], "@ <>")
	} else if a, err := mail.ParseAddress(p); err == nil && a.Address == p {
		valid = true
	}
	if !valid {
		httpError(w, http.StatusBadRequest, "Bitte eine Adresse (max@firma.de) oder Domain (@firma.de) angeben")
		return
	}
	if strings.HasPrefix(p, "@") && risk.Freemail(p[1:]) {
		httpError(w, http.StatusBadRequest, "Bei "+p+" hat jeder eine Adresse – bitte nur die einzelne Adresse als sicher eintragen")
		return
	}
	if err := s.st.AddSafeSender(r.Context(), p, userFrom(r).ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	// Vorhandene Mails dieses Absenders sofort nicht mehr als Spam zeigen
	if _, err := s.st.ClearSpam(r.Context(), p, risk.Suspicious); err != nil {
		s.log.Warn("Spam-Einschätzung nicht zurückgesetzt", "err", err)
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "safesender.add", p, s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleDeleteSafeSender(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	if err := s.st.DeleteSafeSender(r.Context(), id); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "safesender.delete", "", s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}

// trustRisk: Bei sicheren Absendern gibt es keine Spam-Einschätzung mehr. Die
// Phishing-Prüfung bleibt – ein Absendername lässt sich fälschen, und eine
// gefälschte Mail soll nicht durch die Liste „sicher“ werden.
func trustRisk(rk *risk.Result, trusted bool) {
	if trusted && rk.Phish < risk.Suspicious {
		rk.Spam = 0
	}
}
