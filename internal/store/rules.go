package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// Regeln ("Auto-Sortierer"): Wenn eine neue Mail im Posteingang alle
// Bedingungen erfüllt, wird sie in den Zielordner verschoben. Die erste
// passende Regel gewinnt (Reihenfolge = Position, dann Anlage).

type RuleCond struct {
	Field string `json:"field"` // from | subject | to
	Value string `json:"value"` // "enthält", ohne Groß-/Kleinschreibung
}

type Rule struct {
	ID        int64      `json:"id"`
	AccountID int64      `json:"accountId"`
	Name      string     `json:"name"`
	Conds     []RuleCond `json:"conds"`
	FolderID  int64      `json:"folderId"`
	MarkRead  bool       `json:"markRead"`
	Enabled   bool       `json:"enabled"`
	Position  int        `json:"position"`
	Hits      int        `json:"hits"`
	LastHit   int64      `json:"lastHit"`
	CreatedBy string     `json:"createdBy"`
}

const maxConds = 5

var ruleFields = map[string]bool{"from": true, "subject": true, "to": true}

// Validate prüft und bereinigt die Regel.
func (r *Rule) Validate() error {
	r.Name = strings.TrimSpace(r.Name)
	if utf8.RuneCountInString(r.Name) > 80 {
		return errors.New("Der Name ist zu lang.")
	}
	var conds []RuleCond
	for _, c := range r.Conds {
		c.Value = strings.TrimSpace(c.Value)
		if c.Value == "" {
			continue
		}
		if !ruleFields[c.Field] {
			return errors.New("unbekannte Bedingung")
		}
		if utf8.RuneCountInString(c.Value) > 200 {
			return errors.New("Ein Suchbegriff ist zu lang.")
		}
		conds = append(conds, c)
	}
	if len(conds) == 0 {
		return errors.New("Bitte mindestens eine Bedingung angeben.")
	}
	if len(conds) > maxConds {
		return errors.New("Höchstens 5 Bedingungen pro Regel.")
	}
	r.Conds = conds
	if r.FolderID == 0 {
		return errors.New("Bitte einen Zielordner wählen.")
	}
	return nil
}

// Matches: alle Bedingungen müssen zutreffen.
func (r *Rule) Matches(m *Message) bool {
	if !r.Enabled || len(r.Conds) == 0 {
		return false
	}
	for _, c := range r.Conds {
		var hay string
		switch c.Field {
		case "from":
			hay = m.FromName + " <" + m.FromAddr + ">"
		case "subject":
			hay = m.Subject
		case "to":
			hay = m.To + ", " + m.Cc
		}
		if !strings.Contains(strings.ToLower(hay), strings.ToLower(c.Value)) {
			return false
		}
	}
	return true
}

// FirstMatch liefert die erste passende Regel (oder nil).
func FirstMatch(rules []*Rule, m *Message) *Rule {
	for _, r := range rules {
		if r.Matches(m) {
			return r
		}
	}
	return nil
}

func (s *Store) Rules(ctx context.Context, accountID int64) ([]*Rule, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id, r.account_id, r.name, r.conds, r.folder_id, r.mark_read, r.enabled, r.position,
		r.hits, r.last_hit, COALESCE(u.display_name,'') FROM rules r LEFT JOIN users u ON u.id=r.created_by
		WHERE r.account_id=? ORDER BY r.position, r.id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Rule{}
	for rows.Next() {
		r := &Rule{}
		var conds string
		if err := rows.Scan(&r.ID, &r.AccountID, &r.Name, &conds, &r.FolderID, &r.MarkRead, &r.Enabled, &r.Position,
			&r.Hits, &r.LastHit, &r.CreatedBy); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(conds), &r.Conds)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) Rule(ctx context.Context, id int64) (*Rule, error) {
	var acc int64
	if err := s.DB.QueryRowContext(ctx, `SELECT account_id FROM rules WHERE id=?`, id).Scan(&acc); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	rules, err := s.Rules(ctx, acc)
	if err != nil {
		return nil, err
	}
	for _, r := range rules {
		if r.ID == id {
			return r, nil
		}
	}
	return nil, ErrNotFound
}

// SaveRule legt an (ID 0) oder ändert. Zielordner muss zum Postfach gehören.
func (s *Store) SaveRule(ctx context.Context, r *Rule, userID int64) (int64, error) {
	if err := r.Validate(); err != nil {
		return 0, err
	}
	var folderAcc int64
	var noSelect bool
	if err := s.DB.QueryRowContext(ctx, `SELECT account_id, noselect FROM folders WHERE id=?`, r.FolderID).Scan(&folderAcc, &noSelect); err != nil || folderAcc != r.AccountID || noSelect {
		return 0, errors.New("Der Zielordner gehört nicht zu diesem Postfach.")
	}
	conds, _ := json.Marshal(r.Conds)
	if r.ID == 0 {
		res, err := s.DB.ExecContext(ctx, `INSERT INTO rules(account_id,name,conds,folder_id,mark_read,enabled,position,created_by,created_at)
			VALUES(?,?,?,?,?,?,(SELECT COALESCE(MAX(position),0)+1 FROM rules WHERE account_id=?),?,?)`,
			r.AccountID, r.Name, string(conds), r.FolderID, r.MarkRead, r.Enabled, r.AccountID, nullID(userID), now())
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE rules SET name=?, conds=?, folder_id=?, mark_read=?, enabled=? WHERE id=? AND account_id=?`,
		r.Name, string(conds), r.FolderID, r.MarkRead, r.Enabled, r.ID, r.AccountID)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	return r.ID, nil
}

func (s *Store) DeleteRule(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM rules WHERE id=?`, id)
	return err
}

// MoveRule verschiebt eine Regel in der Reihenfolge nach oben (-1) oder unten (+1).
func (s *Store) MoveRule(ctx context.Context, id int64, dir int) error {
	r, err := s.Rule(ctx, id)
	if err != nil {
		return err
	}
	rules, err := s.Rules(ctx, r.AccountID)
	if err != nil {
		return err
	}
	idx := -1
	for i, x := range rules {
		if x.ID == id {
			idx = i
		}
	}
	j := idx + dir
	if idx < 0 || j < 0 || j >= len(rules) {
		return nil
	}
	rules[idx], rules[j] = rules[j], rules[idx]
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, x := range rules {
		if _, err := tx.ExecContext(ctx, `UPDATE rules SET position=? WHERE id=?`, i+1, x.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RuleHit zählt, wie oft eine Regel gegriffen hat.
func (s *Store) RuleHit(ctx context.Context, id int64, n int) {
	_, _ = s.DB.ExecContext(ctx, `UPDATE rules SET hits=hits+?, last_hit=? WHERE id=?`, n, now(), id)
}

// FolderMessages: alle Mails eines Ordners (für "Regel jetzt anwenden").
func (s *Store) FolderMessages(ctx context.Context, folderID int64, limit int) ([]*Message, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+msgCols+` FROM messages m WHERE m.folder_id=? ORDER BY m.received DESC LIMIT ?`, folderID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Message
	for rows.Next() {
		m, err := s.scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
