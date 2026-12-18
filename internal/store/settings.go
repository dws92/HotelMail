package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// Setting liefert einen Wert aus der Einstellungstabelle ("" wenn nicht gesetzt).
func (s *Store) Setting(ctx context.Context, key string) string {
	var v string
	_ = s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	return v
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// --- Benutzerverwaltung --------------------------------------------------------

var ErrLastAdmin = errors.New("der letzte aktive Administrator kann nicht entfernt oder gesperrt werden")

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

// AdminUser ist die ausführliche Sicht für die Verwaltung.
type AdminUser struct {
	User
	CreatedAt  int64 `json:"createdAt"`
	LastSeen   int64 `json:"lastSeen"`
	OIDCLinked bool  `json:"oidcLinked"` // mit Authelia-Konto verknüpft
	PIN        bool  `json:"pin"`        // PIN für das Hotelnetz gesetzt
	Password   bool  `json:"password"`   // Passwort gesetzt (ohne: nur PIN im Hotelnetz)
	Accounts   int   `json:"accounts"`   // freigeschaltete Firmenpostfächer
}

func (s *Store) ListUsersAdmin(ctx context.Context) ([]AdminUser, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT u.id,u.username,u.display_name,u.role,u.disabled,u.position,u.phone,u.email,u.created_at,
		COALESCE((SELECT max(last_seen) FROM sessions WHERE user_id=u.id),0), u.oidc_sub<>'', u.pin_hash<>'', u.pw_hash<>'',
		(SELECT count(*) FROM account_users au JOIN accounts a ON a.id=au.account_id WHERE au.user_id=u.id AND a.owner_id IS NULL)
		FROM users u ORDER BY u.disabled, u.display_name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AdminUser
	for rows.Next() {
		var u AdminUser
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.Disabled, &u.Position, &u.Phone, &u.Email, &u.CreatedAt, &u.LastSeen, &u.OIDCLinked, &u.PIN, &u.Password, &u.Accounts); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UpdateUser ändert Name, Rolle und Sperre. Es bleibt immer mindestens ein
// aktiver Administrator übrig; gesperrte Benutzer werden sofort abgemeldet.
func (s *Store) UpdateUser(ctx context.Context, id int64, display, role string, disabled bool, position, phone, email string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var oldRole string
	var oldDisabled bool
	if err := tx.QueryRowContext(ctx, `SELECT role,disabled FROM users WHERE id=?`, id).Scan(&oldRole, &oldDisabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if oldRole == "admin" && !oldDisabled && (role != "admin" || disabled) {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE role='admin' AND disabled=0 AND id<>?`, id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrLastAdmin
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET display_name=?, role=?, disabled=?, position=?, phone=?, email=? WHERE id=?`,
		display, role, disabled, position, phone, email, id); err != nil {
		if strings.Contains(err.Error(), "CHECK") {
			return errors.New("ungültige Rolle")
		}
		return err
	}
	if disabled {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- Postfächer -----------------------------------------------------------------

// UpdateAccount speichert geänderte Zugangsdaten. Leere Passwörter (nil) bleiben unverändert.
func (s *Store) UpdateAccount(ctx context.Context, a *Account) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE accounts SET name=?, email=?, imap_host=?, imap_port=?, imap_security=?, imap_user=?,
		imap_pass=COALESCE(?,imap_pass), smtp_host=?, smtp_port=?, smtp_security=?, smtp_user=?, smtp_pass=COALESCE(?,smtp_pass) WHERE id=?`,
		a.Name, a.Email, a.IMAPHost, a.IMAPPort, a.IMAPSecurity, a.IMAPUser, nilIfEmpty(a.IMAPPass),
		a.SMTPHost, a.SMTPPort, a.SMTPSecurity, a.SMTPUser, nilIfEmpty(a.SMTPPass), a.ID)
	return err
}

// DeleteAccount entfernt das Postfach samt Index (die Mails auf dem Server bleiben unberührt).
func (s *Store) DeleteAccount(ctx context.Context, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Volltextindex zuerst leeren (contentless-Tabelle kennt keine Fremdschlüssel)
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages_fts WHERE rowid IN (SELECT m.id FROM messages m JOIN folders f ON f.id=m.folder_id WHERE f.account_id=?)`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM accounts WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func nilIfEmpty(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}
