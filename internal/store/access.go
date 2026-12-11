package store

import (
	"context"
	"strings"
)

// Access beschreibt, welche Postfächer ein Benutzer sehen darf:
//   - Firmenpostfächer, die ihm freigeschaltet wurden (Administratoren: alle),
//   - seine eigenen Postfächer.
//
// Eigene Postfächer anderer Mitarbeiter sieht niemand – auch kein Administrator.
type Access struct {
	Accounts map[int64]bool  // erlaubte Postfächer
	Personal map[int64]bool  // davon eigene Postfächer des Benutzers
	Folders  map[int64]int64 // Ordner → Postfach (nur in erlaubten Postfächern)
}

func (a *Access) Account(id int64) bool { return a.Accounts[id] }

func (a *Access) Folder(id int64) bool {
	_, ok := a.Folders[id]
	return ok
}

// PersonalFolder: Ordner in einem eigenen Postfach (keine Team-Funktionen).
func (a *Access) PersonalFolder(id int64) bool { return a.Personal[a.Folders[id]] }

// AccountIDs in fester Reihenfolge ist nicht nötig – für Filter reicht die Liste.
func (a *Access) AccountIDs() []int64 {
	out := make([]int64, 0, len(a.Accounts))
	for id := range a.Accounts {
		out = append(out, id)
	}
	return out
}

func (s *Store) AccessFor(ctx context.Context, u *User) (*Access, error) {
	a := &Access{Accounts: map[int64]bool{}, Personal: map[int64]bool{}, Folders: map[int64]int64{}}
	admin := 0
	if u.IsAdmin() {
		admin = 1
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, COALESCE(owner_id,0) FROM accounts
		WHERE owner_id=? OR (owner_id IS NULL AND (?=1 OR id IN (SELECT account_id FROM account_users WHERE user_id=?)))`, u.ID, admin, u.ID)
	if err != nil {
		return nil, err
	}
	var ids []any
	for rows.Next() {
		var id, owner int64
		if err := rows.Scan(&id, &owner); err != nil {
			rows.Close()
			return nil, err
		}
		a.Accounts[id] = true
		a.Personal[id] = owner != 0
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) == 0 {
		return a, nil
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT id, account_id FROM folders WHERE account_id IN (`+placeholders(len(ids))+`)`, ids...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, acc int64
		if err := rows.Scan(&id, &acc); err != nil {
			return nil, err
		}
		a.Folders[id] = acc
	}
	return a, rows.Err()
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

// UserAccounts: die einem Mitarbeiter freigeschalteten Firmenpostfächer.
func (s *Store) UserAccounts(ctx context.Context, userID int64) ([]int64, error) {
	return s.ids(ctx, `SELECT au.account_id FROM account_users au JOIN accounts a ON a.id=au.account_id
		WHERE au.user_id=? AND a.owner_id IS NULL ORDER BY au.account_id`, userID)
}

// AccountUsers: Mitarbeiter mit Zugriff auf ein Firmenpostfach.
func (s *Store) AccountUsers(ctx context.Context, accountID int64) ([]int64, error) {
	return s.ids(ctx, `SELECT user_id FROM account_users WHERE account_id=? ORDER BY user_id`, accountID)
}

func (s *Store) ids(ctx context.Context, q string, args ...any) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SetUserAccounts legt fest, welche Firmenpostfächer ein Mitarbeiter sieht.
// Eigene Postfächer (owner_id) werden nie vergeben.
func (s *Store) SetUserAccounts(ctx context.Context, userID int64, accountIDs []int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM account_users WHERE user_id=?`, userID); err != nil {
		return err
	}
	for _, id := range accountIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO account_users(account_id,user_id)
			SELECT id, ? FROM accounts WHERE id=? AND owner_id IS NULL`, userID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetAccountUsers legt fest, welche Mitarbeiter ein Firmenpostfach sehen.
func (s *Store) SetAccountUsers(ctx context.Context, accountID int64, userIDs []int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var owner int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(owner_id,0) FROM accounts WHERE id=?`, accountID).Scan(&owner); err != nil {
		return ErrNotFound
	}
	if owner != 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM account_users WHERE account_id=?`, accountID); err != nil {
		return err
	}
	for _, id := range userIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO account_users(account_id,user_id) SELECT ?, id FROM users WHERE id=?`, accountID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GrantAllAccounts schaltet alle Firmenpostfächer frei (Befehlszeile, Demo).
func (s *Store) GrantAllAccounts(ctx context.Context, userID int64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO account_users(account_id,user_id) SELECT id, ? FROM accounts WHERE owner_id IS NULL`, userID)
	return err
}

// GrantAccountToAll gibt allen Mitarbeitern Zugriff auf ein Firmenpostfach (Befehlszeile, Demo).
func (s *Store) GrantAccountToAll(ctx context.Context, accountID int64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO account_users(account_id,user_id)
		SELECT a.id, u.id FROM accounts a, users u WHERE a.id=? AND a.owner_id IS NULL`, accountID)
	return err
}

// SetIdleMinutes: eigene Zeit bis zur automatischen Abmeldung (0 = Vorgabe der Firma).
func (s *Store) SetIdleMinutes(ctx context.Context, userID int64, minutes int) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET idle_minutes=? WHERE id=?`, minutes, userID)
	return err
}
