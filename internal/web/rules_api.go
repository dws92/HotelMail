package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"hotelmail/internal/store"
)

// Regeln (Auto-Sortierer). Sie gelten für das ganze Postfach – jeder
// Mitarbeiter darf sie pflegen, jede Änderung steht im Protokoll.

const maxRunNow = 5000

func (s *Server) handleRules(w http.ResponseWriter, r *http.Request) {
	acc, _ := strconv.ParseInt(r.URL.Query().Get("account"), 10, 64)
	if !s.accountAllowed(r, acc) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	rules, err := s.st.Rules(r.Context(), acc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"rules": rules})
}

func (s *Server) handleSaveRule(w http.ResponseWriter, r *http.Request) {
	var in struct {
		store.Rule
		ApplyNow bool `json:"applyNow"`
	}
	if err := readJSON(w, r, &in, 8192); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	ctx := r.Context()
	if in.ID != 0 {
		old, err := s.st.Rule(ctx, in.ID)
		if err != nil || !s.accountAllowed(r, old.AccountID) {
			httpError(w, http.StatusNotFound, "Regel nicht gefunden")
			return
		}
		in.AccountID = old.AccountID // Postfach einer Regel bleibt fest
	}
	if !s.accountAllowed(r, in.AccountID) {
		httpError(w, http.StatusBadRequest, "unbekanntes Postfach")
		return
	}
	u := userFrom(r)
	id, err := s.st.SaveRule(ctx, &in.Rule, u.ID)
	if errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusNotFound, "Regel nicht gefunden")
		return
	} else if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.st.Audit(ctx, u.ID, "rule.save", fmt.Sprintf("#%d %s", id, ruleSummary(&in.Rule)), s.clientIP(r))
	res := map[string]any{"id": id, "moved": 0}
	if in.ApplyNow {
		rule, err := s.st.Rule(ctx, id)
		if err == nil {
			res["moved"], res["more"], err = s.runRuleNow(r, rule)
		}
		if err != nil {
			res["error"] = "Die Regel ist gespeichert, konnte aber nicht auf vorhandene Mails angewendet werden."
			s.log.Warn("Regel anwenden", "fehler", err)
		}
	}
	writeJSON(w, res)
}

func ruleSummary(r *store.Rule) string {
	var parts []string
	for _, c := range r.Conds {
		parts = append(parts, c.Field+"~"+c.Value)
	}
	return r.Name + " [" + strings.Join(parts, ", ") + "] -> Ordner " + strconv.FormatInt(r.FolderID, 10)
}

// handleRulePreview zeigt, welche Mails im Posteingang eine Regel träfe.
func (s *Server) handleRulePreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		store.Rule
		ApplyNow bool `json:"applyNow"` // vom Formular mitgeschickt, hier ohne Bedeutung
	}
	if err := readJSON(w, r, &req, 8192); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	in := req.Rule
	in.Enabled = true
	if in.FolderID == 0 {
		in.FolderID = -1 // für die Vorschau egal
	}
	if err := in.Validate(); err != nil {
		writeJSON(w, map[string]any{"count": 0, "examples": []string{}})
		return
	}
	inbox, err := s.st.FolderByName(r.Context(), in.AccountID, "INBOX")
	if err != nil || !s.accountAllowed(r, in.AccountID) {
		writeJSON(w, map[string]any{"count": 0, "examples": []string{}})
		return
	}
	msgs, err := s.st.FolderMessages(r.Context(), inbox.ID, maxRunNow)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	n, ex := 0, []string{}
	for _, m := range msgs {
		if in.Matches(m) {
			n++
			if len(ex) < 5 {
				ex = append(ex, m.Subject)
			}
		}
	}
	writeJSON(w, map[string]any{"count": n, "examples": ex})
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	rule, err := s.st.Rule(r.Context(), id)
	if err == nil && !s.accountAllowed(r, rule.AccountID) {
		err = store.ErrNotFound
	}
	if err != nil {
		httpError(w, http.StatusNotFound, "Regel nicht gefunden")
		return
	}
	if err := s.st.DeleteRule(r.Context(), id); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "rule.delete", ruleSummary(rule), s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleMoveRule(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	var in struct {
		Dir int `json:"dir"`
	}
	if err := readJSON(w, r, &in, 256); err != nil || (in.Dir != -1 && in.Dir != 1) {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if err := s.st.MoveRule(r.Context(), id, in.Dir); errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusNotFound, "Regel nicht gefunden")
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleRunRule(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	rule, err := s.st.Rule(r.Context(), id)
	if err == nil && !s.accountAllowed(r, rule.AccountID) {
		err = store.ErrNotFound
	}
	if err != nil {
		httpError(w, http.StatusNotFound, "Regel nicht gefunden")
		return
	}
	moved, more, err := s.runRuleNow(r, rule)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"moved": moved, "more": more})
}

// runRuleNow wendet eine Regel auf die Mails an, die schon im Posteingang liegen.
func (s *Server) runRuleNow(r *http.Request, rule *store.Rule) (int, bool, error) {
	ctx := r.Context()
	inbox, err := s.st.FolderByName(ctx, rule.AccountID, "INBOX")
	if err != nil {
		return 0, false, err
	}
	dst, err := s.st.Folder(ctx, rule.FolderID)
	if err != nil || dst.ID == inbox.ID {
		return 0, false, err
	}
	msgs, err := s.st.FolderMessages(ctx, inbox.ID, maxRunNow+1)
	if err != nil {
		return 0, false, err
	}
	more := len(msgs) > maxRunNow
	if more {
		msgs = msgs[:maxRunNow]
	}
	r1 := *rule
	r1.Enabled = true // "Jetzt anwenden" auch bei pausierter Regel
	var uids []uint32
	var ids []int64
	for _, m := range msgs {
		if r1.Matches(m) {
			uids = append(uids, m.UID)
			ids = append(ids, m.ID)
		}
	}
	if len(uids) == 0 {
		return 0, more, nil
	}
	if err := s.pool.MoveMany(ctx, rule.AccountID, inbox.Name, uids, dst.Name, rule.MarkRead); err != nil {
		return 0, more, err
	}
	_ = s.st.DeleteMessages(ctx, ids)
	_ = s.st.RecountFolder(ctx, inbox.ID)
	for _, id := range ids {
		s.cache.drop(id)
	}
	s.syncer.MarkChanged(rule.AccountID)
	s.st.RuleHit(ctx, rule.ID, len(ids))
	s.st.Audit(ctx, userFrom(r).ID, "rule.run", fmt.Sprintf("#%d: %d Mails -> %s", rule.ID, len(ids), dst.Name), s.clientIP(r))
	s.syncer.Trigger()
	return len(ids), more, nil
}
