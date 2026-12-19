package store

// Entwürfe beim Verfassen. Der Inhalt (Text, Empfänger, Anhänge) stammt aus
// Gästemails und eigenen Antworten und wird deshalb verschlüsselt gespeichert.

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type ComposeDraft struct {
	ID         int64
	AccountID  int64
	UserID     int64
	MessageKey string // Message-ID der Kopie im Ordner „Entwürfe“
	Data       string // JSON
	UpdatedAt  int64
}

// SaveComposeDraft legt einen Entwurf an (ID 0) oder ersetzt ihn.
func (s *Store) SaveComposeDraft(ctx context.Context, d *ComposeDraft) error {
	d.UpdatedAt = now()
	if d.ID == 0 {
		res, err := s.DB.ExecContext(ctx, `INSERT INTO compose_drafts(account_id,user_id,message_key,data,updated_at) VALUES(?,?,?,?,?)`,
			d.AccountID, nullID(d.UserID), d.MessageKey, s.seal(d.Data), d.UpdatedAt)
		if err != nil {
			return err
		}
		d.ID, err = res.LastInsertId()
		return err
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE compose_drafts SET account_id=?,user_id=?,message_key=?,data=?,updated_at=? WHERE id=?`,
		d.AccountID, nullID(d.UserID), d.MessageKey, s.seal(d.Data), d.UpdatedAt, d.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const draftCols = `id,account_id,COALESCE(user_id,0),message_key,data,updated_at`

func (s *Store) scanDraft(row *sql.Row) (*ComposeDraft, error) {
	var d ComposeDraft
	var data string
	err := row.Scan(&d.ID, &d.AccountID, &d.UserID, &d.MessageKey, &data, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.Data = s.open(data)
	return &d, nil
}

func (s *Store) ComposeDraft(ctx context.Context, id int64) (*ComposeDraft, error) {
	return s.scanDraft(s.DB.QueryRowContext(ctx, `SELECT `+draftCols+` FROM compose_drafts WHERE id=?`, id))
}

// ComposeDraftByKey findet den Entwurf zu einer Mail im Ordner „Entwürfe“.
func (s *Store) ComposeDraftByKey(ctx context.Context, accountID int64, key string) (*ComposeDraft, error) {
	if key == "" {
		return nil, ErrNotFound
	}
	return s.scanDraft(s.DB.QueryRowContext(ctx, `SELECT `+draftCols+` FROM compose_drafts
		WHERE account_id=? AND message_key=? ORDER BY updated_at DESC LIMIT 1`, accountID, key))
}

func (s *Store) DeleteComposeDraft(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM compose_drafts WHERE id=?`, id)
	return err
}

// PurgeComposeDrafts entfernt Entwürfe, deren Kopie im Postfach nicht mehr
// existiert (z. B. in Outlook gelöscht), sobald sie älter als minAge sind.
func (s *Store) PurgeComposeDrafts(ctx context.Context, minAge time.Duration) {
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM compose_drafts WHERE updated_at < ? AND NOT EXISTS (
		SELECT 1 FROM messages m JOIN folders f ON f.id=m.folder_id
		WHERE f.account_id=compose_drafts.account_id AND m.message_id=compose_drafts.message_key)`,
		now()-int64(minAge.Seconds()))
}
