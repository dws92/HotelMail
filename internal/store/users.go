package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"
)

var ErrNotFound = errors.New("nicht gefunden")

type User struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
	Disabled    bool   `json:"disabled"`
	Position    string `json:"position"`
	Phone       string `json:"phone"`
	Email       string `json:"email"`
	Theme       string `json:"theme"`       // JSON, von der Oberfläche geprüft (siehe web.Theme)
	OIDCSub     string `json:"-"`           // Konto-ID beim Anmeldedienst (Authelia), "" = nicht verknüpft
	IdleMinutes int    `json:"idleMinutes"` // eigene Zeit bis zur Abmeldung, 0 = Vorgabe der Firma
	HasPIN      bool   `json:"hasPin"`      // PIN für die Anmeldung im Hotelnetz gesetzt
	LocalOnly   bool   `json:"localOnly"`   // kein Passwort: Anmeldung nur mit PIN im Hotelnetz
	Avatar      int64  `json:"avatar"`      // Profilbild: 0 = keins, sonst Stand (für den Browser-Cache)
	// SessionLocal: die aktuelle Sitzung wurde mit PIN im Hotelnetz begonnen
	// (nur bei Benutzern aus SessionUser gesetzt).
	SessionLocal bool `json:"-"`
	pwHash       string
	pinHash      string
}

func (u *User) IsAdmin() bool        { return u.Role == "admin" }
func (u *User) PasswordHash() string { return u.pwHash }
func (u *User) PINHash() string      { return u.pinHash }

func (s *Store) CreateUser(ctx context.Context, username, display, pwHash, role string) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO users(username,display_name,pw_hash,role,created_at) VALUES(?,?,?,?,?)`,
		username, display, pwHash, role, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) SetPassword(ctx context.Context, userID int64, pwHash string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET pw_hash=? WHERE id=?`, pwHash, userID)
	if err == nil {
		// alle Sitzungen beenden, wenn das Passwort geändert wird
		_, err = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=?`, userID)
	}
	return err
}

func (s *Store) UserByName(ctx context.Context, username string) (*User, error) {
	return s.scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username=?`, username))
}

func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	return s.scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id=?`, id))
}

func (s *Store) scanUser(row *sql.Row) (*User, error) {
	u := &User{}
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.Disabled, &u.Position, &u.Phone, &u.Email, &u.Theme, &u.OIDCSub, &u.IdleMinutes, &u.pwHash, &u.pinHash, &u.Avatar)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	u.HasPIN = u.pinHash != ""
	u.LocalOnly = u.pwHash == ""
	return u, err
}

const userCols = `id,username,display_name,role,disabled,position,phone,email,theme,oidc_sub,idle_minutes,pw_hash,pin_hash,avatar_ver`

// SetPIN speichert den Hash der PIN ("" = PIN entfernen). Alle mit PIN
// begonnenen Sitzungen des Benutzers enden damit.
func (s *Store) SetPIN(ctx context.Context, userID int64, pinHash string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE users SET pin_hash=? WHERE id=?`, pinHash, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=? AND local=1`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// PINUser: Eintrag in der Auswahlliste der Anmeldeseite im Hotelnetz.
type PINUser struct {
	ID          int64  `json:"id"`
	DisplayName string `json:"name"`
	Position    string `json:"position"`
	admin       bool
}

// PINUsers: aktive Benutzer mit PIN; Administratoren nur mit admins=true.
func (s *Store) PINUsers(ctx context.Context, admins bool) ([]PINUser, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,display_name,position,role='admin' FROM users
		WHERE disabled=0 AND pin_hash<>'' ORDER BY display_name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PINUser{}
	for rows.Next() {
		var u PINUser
		if err := rows.Scan(&u.ID, &u.DisplayName, &u.Position, &u.admin); err != nil {
			return nil, err
		}
		if admins || !u.admin {
			out = append(out, u)
		}
	}
	return out, rows.Err()
}

// UserByOIDC sucht den Benutzer, der mit diesem Konto beim Anmeldedienst verknüpft ist.
func (s *Store) UserByOIDC(ctx context.Context, sub string) (*User, error) {
	if sub == "" {
		return nil, ErrNotFound
	}
	return s.scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE oidc_sub=?`, sub))
}

// LinkOIDC verknüpft einen Benutzer fest mit seinem Konto beim Anmeldedienst.
// Ein bereits verknüpfter Benutzer wird nicht umgehängt.
func (s *Store) LinkOIDC(ctx context.Context, userID int64, sub string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET oidc_sub=? WHERE id=? AND (oidc_sub='' OR oidc_sub=?)`, sub, userID, sub)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("Benutzer ist bereits mit einem anderen Konto verknüpft")
	}
	return nil
}

// UnlinkOIDC hebt die Verknüpfung auf (z. B. wenn das Authelia-Konto neu angelegt wurde).
func (s *Store) UnlinkOIDC(ctx context.Context, userID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET oidc_sub='' WHERE id=?`, userID)
	return err
}

// SetRole ändert die Rolle ("admin" oder "user"). Der letzte aktive
// Administrator behält seine Rechte (ErrLastAdmin).
func (s *Store) SetRole(ctx context.Context, userID int64, role string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET role=? WHERE id=? AND (?='admin' OR role<>'admin' OR disabled=1
		OR EXISTS (SELECT 1 FROM users WHERE role='admin' AND disabled=0 AND id<>?))`, role, userID, role, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLastAdmin
	}
	return nil
}

// SetTheme speichert die persönliche Darstellung ("" = Standard).
func (s *Store) SetTheme(ctx context.Context, id int64, theme string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET theme=? WHERE id=?`, theme, id)
	return err
}

// UpdateProfile ändert die Angaben, die in Signaturen eingesetzt werden.
func (s *Store) UpdateProfile(ctx context.Context, id int64, display, position, phone, email string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET display_name=?, position=?, phone=?, email=? WHERE id=?`, display, position, phone, email, id)
	return err
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,username,display_name,role,disabled,position,avatar_ver FROM users ORDER BY display_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.Disabled, &u.Position, &u.Avatar); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// --- Sitzungen -------------------------------------------------------------
// Im Cookie steht ein zufälliges Token; in der DB nur dessen SHA-256-Hash.
// Wer die Datenbank liest, kann damit keine Sitzung übernehmen.

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// CreateSession legt eine Sitzung an. local=true: mit PIN im Hotelnetz
// angemeldet – solche Sitzungen gelten nur, solange die Anfragen aus dem
// Hotelnetz kommen (prüft der Webserver bei jeder Anfrage).
func (s *Store) CreateSession(ctx context.Context, userID int64, ip, ua string, local bool) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	if len(ua) > 300 {
		ua = ua[:300]
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO sessions(token_hash,user_id,created_at,last_seen,ip,user_agent,local) VALUES(?,?,?,?,?,?,?)`,
		hashToken(token), userID, now(), now(), ip, ua, local)
	return token, err
}

// SessionUser prüft das Token, Leerlauf- und Maximaldauer. idle liefert die
// Leerlaufzeit des Benutzers (Firmenvorgabe bzw. eigene Einstellung). Mit
// touch=false (Abfragen im Hintergrund) zählt die Anfrage nicht als Aktivität –
// sonst würde die regelmäßige Abfrage neuer Mails niemanden abmelden.
func (s *Store) SessionUser(ctx context.Context, token string, idle func(*User) time.Duration, maxAge time.Duration, touch bool) (*User, error) {
	if token == "" || len(token) > 100 {
		return nil, ErrNotFound
	}
	th := hashToken(token)
	var userID, created, lastSeen int64
	var local bool
	err := s.DB.QueryRowContext(ctx, `SELECT user_id,created_at,last_seen,local FROM sessions WHERE token_hash=?`, th).Scan(&userID, &created, &lastSeen, &local)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u, err := s.UserByID(ctx, userID)
	if errors.Is(err, ErrNotFound) {
		_, _ = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=?`, th)
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.SessionLocal = local
	t := now()
	if u.Disabled || t-lastSeen > int64(idle(u).Seconds()) || t-created > int64(maxAge.Seconds()) {
		_, _ = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=?`, th)
		return nil, ErrNotFound
	}
	if touch && t-lastSeen >= 15 { // nicht bei jedem Request schreiben
		_, _ = s.DB.ExecContext(ctx, `UPDATE sessions SET last_seen=? WHERE token_hash=?`, t, th)
	}
	return u, nil
}

// SessionLastSeen: letzte Aktivität der Sitzung (Unix-Sekunden).
func (s *Store) SessionLastSeen(ctx context.Context, token string) int64 {
	var t int64
	_ = s.DB.QueryRowContext(ctx, `SELECT last_seen FROM sessions WHERE token_hash=?`, hashToken(token)).Scan(&t)
	return t
}

func (s *Store) DeleteSession(ctx context.Context, token string) {
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=?`, hashToken(token))
}

func (s *Store) PurgeSessions(ctx context.Context, maxAge time.Duration) {
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE created_at < ?`, now()-int64(maxAge.Seconds()))
}

// --- Profilbilder ------------------------------------------------------------

// SetAvatar speichert das Profilbild (nil = entfernen).
// SetAvatar speichert das Profilbild (nil = entfernen) und liefert den neuen Stand.
func (s *Store) SetAvatar(ctx context.Context, userID int64, jpeg []byte) (int64, error) {
	ver := int64(0)
	if jpeg != nil {
		ver = time.Now().UnixMilli()
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET avatar=?, avatar_ver=? WHERE id=?`, jpeg, ver, userID)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	return ver, nil
}

// Avatar liefert das Profilbild (ErrNotFound, wenn keins gesetzt ist).
func (s *Store) Avatar(ctx context.Context, userID int64) ([]byte, error) {
	var b []byte
	err := s.DB.QueryRowContext(ctx, `SELECT avatar FROM users WHERE id=? AND avatar_ver<>0`, userID).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && len(b) == 0) {
		return nil, ErrNotFound
	}
	return b, err
}
