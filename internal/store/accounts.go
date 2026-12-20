package store

import (
	"context"
	"database/sql"
	"errors"
)

type Account struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Email        string `json:"email"`
	IMAPHost     string `json:"-"`
	IMAPPort     int    `json:"-"`
	IMAPSecurity string `json:"-"`
	IMAPUser     string `json:"-"`
	IMAPPass     []byte `json:"-"` // verschlüsselt
	SMTPHost     string `json:"-"`
	SMTPPort     int    `json:"-"`
	SMTPSecurity string `json:"-"`
	SMTPUser     string `json:"-"`
	SMTPPass     []byte `json:"-"` // verschlüsselt
	LastSync     int64  `json:"lastSync"`
	LastError    string `json:"lastError"`
	OwnerID      int64  `json:"-"`        // 0 = Firmenpostfach, sonst eigenes Postfach dieses Mitarbeiters
	Personal     bool   `json:"personal"` // eigenes Postfach (nur der Besitzer sieht es)
}

const accountCols = `id,name,email,imap_host,imap_port,imap_security,imap_user,imap_pass,smtp_host,smtp_port,smtp_security,smtp_user,smtp_pass,last_sync,last_error,COALESCE(owner_id,0)`

func scanAccount(sc interface{ Scan(...any) error }) (*Account, error) {
	a := &Account{}
	err := sc.Scan(&a.ID, &a.Name, &a.Email, &a.IMAPHost, &a.IMAPPort, &a.IMAPSecurity, &a.IMAPUser, &a.IMAPPass,
		&a.SMTPHost, &a.SMTPPort, &a.SMTPSecurity, &a.SMTPUser, &a.SMTPPass, &a.LastSync, &a.LastError, &a.OwnerID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if a != nil {
		a.Personal = a.OwnerID != 0
	}
	return a, err
}

func (s *Store) CreateAccount(ctx context.Context, a *Account) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO accounts(name,email,imap_host,imap_port,imap_security,imap_user,imap_pass,smtp_host,smtp_port,smtp_security,smtp_user,smtp_pass,owner_id)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, a.Name, a.Email, a.IMAPHost, a.IMAPPort, a.IMAPSecurity, a.IMAPUser, a.IMAPPass,
		a.SMTPHost, a.SMTPPort, a.SMTPSecurity, a.SMTPUser, a.SMTPPass, nullID(a.OwnerID))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) Account(ctx context.Context, id int64) (*Account, error) {
	return scanAccount(s.DB.QueryRowContext(ctx, `SELECT `+accountCols+` FROM accounts WHERE id=?`, id))
}

func (s *Store) Accounts(ctx context.Context) ([]*Account, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+accountCols+` FROM accounts ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) SetAccountSyncState(ctx context.Context, id int64, errMsg string) {
	if errMsg == "" {
		_, _ = s.DB.ExecContext(ctx, `UPDATE accounts SET last_sync=?, last_error='' WHERE id=?`, now(), id)
	} else {
		_, _ = s.DB.ExecContext(ctx, `UPDATE accounts SET last_error=? WHERE id=?`, errMsg, id)
	}
}

// --- Ordner ----------------------------------------------------------------

type Folder struct {
	ID            int64  `json:"id"`
	AccountID     int64  `json:"accountId"`
	Name          string `json:"name"`
	Delim         string `json:"delim"`
	SpecialUse    string `json:"specialUse"`
	NoSelect      bool   `json:"noSelect"`
	UIDValidity   uint32 `json:"-"`
	UIDNext       uint32 `json:"-"`
	HighestModSeq uint64 `json:"-"`
	Total         int    `json:"total"`
	Unread        int    `json:"unread"`
}

const folderCols = `id,account_id,name,delim,special_use,noselect,uidvalidity,uidnext,highest_modseq,total,unread`

func scanFolder(sc interface{ Scan(...any) error }) (*Folder, error) {
	f := &Folder{}
	err := sc.Scan(&f.ID, &f.AccountID, &f.Name, &f.Delim, &f.SpecialUse, &f.NoSelect, &f.UIDValidity, &f.UIDNext, &f.HighestModSeq, &f.Total, &f.Unread)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return f, err
}

func (s *Store) Folders(ctx context.Context, accountID int64) ([]*Folder, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+folderCols+` FROM folders WHERE account_id=? ORDER BY name COLLATE NOCASE`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Folder
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) Folder(ctx context.Context, id int64) (*Folder, error) {
	return scanFolder(s.DB.QueryRowContext(ctx, `SELECT `+folderCols+` FROM folders WHERE id=?`, id))
}

func (s *Store) FolderByName(ctx context.Context, accountID int64, name string) (*Folder, error) {
	return scanFolder(s.DB.QueryRowContext(ctx, `SELECT `+folderCols+` FROM folders WHERE account_id=? AND name=?`, accountID, name))
}

// FolderBySpecialUse findet z. B. den Gesendet- (\Sent) oder Papierkorb-Ordner (\Trash).
func (s *Store) FolderBySpecialUse(ctx context.Context, accountID int64, use string, fallbacks ...string) (*Folder, error) {
	f, err := scanFolder(s.DB.QueryRowContext(ctx, `SELECT `+folderCols+` FROM folders WHERE account_id=? AND special_use=?`, accountID, use))
	if err == nil {
		return f, nil
	}
	for _, name := range fallbacks {
		f, err = scanFolder(s.DB.QueryRowContext(ctx, `SELECT `+folderCols+` FROM folders WHERE account_id=? AND name=? COLLATE NOCASE`, accountID, name))
		if err == nil {
			return f, nil
		}
	}
	return nil, ErrNotFound
}

func (s *Store) UpsertFolder(ctx context.Context, accountID int64, name, delim, special string, noselect bool) (int64, error) {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO folders(account_id,name,delim,special_use,noselect) VALUES(?,?,?,?,?)
		ON CONFLICT(account_id,name) DO UPDATE SET delim=excluded.delim, special_use=excluded.special_use, noselect=excluded.noselect`,
		accountID, name, delim, special, noselect)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.DB.QueryRowContext(ctx, `SELECT id FROM folders WHERE account_id=? AND name=?`, accountID, name).Scan(&id)
	return id, err
}

// DeleteFolder entfernt einen Ordner samt Index-Einträgen.
func (s *Store) DeleteFolder(ctx context.Context, folderID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages_fts WHERE rowid IN (SELECT id FROM messages WHERE folder_id=?)`, folderID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM folders WHERE id=?`, folderID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetFolderState(ctx context.Context, f *Folder) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE folders SET uidvalidity=?, uidnext=?, highest_modseq=? WHERE id=?`,
		f.UIDValidity, f.UIDNext, f.HighestModSeq, f.ID)
	return err
}

// RecountFolder aktualisiert Gesamt- und Ungelesen-Zähler aus dem Index.
func (s *Store) RecountFolder(ctx context.Context, folderID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE folders SET
		total =(SELECT count(*) FROM messages WHERE folder_id=?),
		unread=(SELECT count(*) FROM messages WHERE folder_id=? AND seen=0) WHERE id=?`, folderID, folderID, folderID)
	return err
}

// MarkFolderRead setzt im Index alle Nachrichten eines Ordners auf gelesen.
func (s *Store) MarkFolderRead(ctx context.Context, folderID int64) error {
	if _, err := s.DB.ExecContext(ctx, `UPDATE messages SET seen=1 WHERE folder_id=? AND seen=0`, folderID); err != nil {
		return err
	}
	return s.RecountFolder(ctx, folderID)
}

// RenameFolderTree benennt einen Ordner samt Unterordnern im Index um. Die
// Nachrichten bleiben erhalten (der Server behält beim Umbenennen die UIDs).
func (s *Store) RenameFolderTree(ctx context.Context, accountID int64, from, to, delim string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE folders SET name=? WHERE account_id=? AND name=?`, to, accountID, from); err != nil {
		return err
	}
	if delim != "" {
		prefix := from + delim
		if _, err := tx.ExecContext(ctx, `UPDATE folders SET name=?||substr(name,?) WHERE account_id=? AND substr(name,1,?)=?`,
			to+delim, len([]rune(prefix))+1, accountID, len([]rune(prefix)), prefix); err != nil {
			return err
		}
	}
	return tx.Commit()
}
