package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

type Message struct {
	ID          int64  `json:"id"`
	FolderID    int64  `json:"folderId"`
	UID         uint32 `json:"-"`
	MessageID   string `json:"messageId"`
	InReplyTo   string `json:"-"`
	References  string `json:"-"`
	Subject     string `json:"subject"`
	FromName    string `json:"fromName"`
	FromAddr    string `json:"fromAddr"`
	To          string `json:"to"`
	Cc          string `json:"cc"`
	Date        int64  `json:"date"`     // Datum laut Mail (Absender)
	Received    int64  `json:"received"` // Eingang beim Mailserver
	Size        int64  `json:"size"`
	Seen        bool   `json:"seen"`
	Flagged     bool   `json:"flagged"`
	Answered    bool   `json:"answered"`
	HasAttach   bool   `json:"hasAttach"`
	AttachNames string `json:"attachNames"`
	Snippet     string `json:"snippet"`
	ThreadID    string `json:"-"`
	Importance  int    `json:"importance"` // vom Absender: 1 hoch, -1 niedrig
	Phish       int    `json:"phish"`      // Phishing-Risiko 0–100
	Spam        int    `json:"spam"`       // Spam-Risiko 0–100
	ArchiveID   int64  `json:"archiveId"`  // 0 = noch nicht heruntergeladen
	NoAutoReply bool   `json:"-"`          // nur beim Abruf: Newsletter, automatische Mail o. Ä. – nie automatisch beantworten

	// aus der Team-Funktion (nicht im IMAP)
	Comments   int    `json:"comments"`
	AssigneeID int64  `json:"assigneeId"`
	Assignee   string `json:"assignee"`
	Status     string `json:"status"`
	Priority   int    `json:"priority"`   // 0 normal, 1 dringend, 2 hoch, 4 niedrig
	ThreadSize int    `json:"threadSize"` // Mails im Gespräch (alle Ordner)
}

// IndexDoc ist der zu indexierende Text einer Nachricht.
type IndexDoc struct {
	Body string
}

const msgCols = `m.id,m.folder_id,m.uid,m.message_id,m.in_reply_to,m.refs,m.subject,m.from_name,m.from_addr,m.to_list,m.cc_list,m.date,m.size,m.seen,m.flagged,m.answered,m.has_attach,m.attach_names,m.snippet,m.thread_id,m.importance,m.received,m.phish,m.spam,m.archive_id`

func (s *Store) scanMessage(sc interface{ Scan(...any) error }) (*Message, error) {
	m := &Message{}
	err := sc.Scan(&m.ID, &m.FolderID, &m.UID, &m.MessageID, &m.InReplyTo, &m.References, &m.Subject, &m.FromName, &m.FromAddr,
		&m.To, &m.Cc, &m.Date, &m.Size, &m.Seen, &m.Flagged, &m.Answered, &m.HasAttach, &m.AttachNames, &m.Snippet, &m.ThreadID, &m.Importance, &m.Received, &m.Phish, &m.Spam, &m.ArchiveID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	m.Snippet = s.open(m.Snippet)
	return m, err
}

func (s *Store) Message(ctx context.Context, id int64) (*Message, error) {
	return s.scanMessage(s.DB.QueryRowContext(ctx, `SELECT `+msgCols+` FROM messages m WHERE m.id=?`, id))
}

// InsertMessages speichert neue Nachrichten samt Volltextindex in einer Transaktion.
func (s *Store) InsertMessages(ctx context.Context, msgs []*Message, docs []IndexDoc) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ins, err := tx.PrepareContext(ctx, `INSERT INTO messages(folder_id,uid,message_id,in_reply_to,refs,subject,from_name,from_addr,to_list,cc_list,date,size,seen,flagged,answered,has_attach,attach_names,snippet,thread_id,importance,received,sort_from,sort_to,phish,spam)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(folder_id,uid) DO NOTHING`)
	if err != nil {
		return err
	}
	defer ins.Close()
	fts, err := tx.PrepareContext(ctx, `INSERT INTO messages_fts(rowid,subject,sender,recipients,body,attachments) VALUES(?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer fts.Close()
	for i, m := range msgs {
		m.ThreadID = threadRoot(ctx, tx, m)
		if m.Received == 0 {
			m.Received = m.Date
		}
		res, err := ins.ExecContext(ctx, m.FolderID, m.UID, m.MessageID, m.InReplyTo, m.References, m.Subject, m.FromName, m.FromAddr,
			m.To, m.Cc, m.Date, m.Size, m.Seen, m.Flagged, m.Answered, m.HasAttach, m.AttachNames, s.seal(m.Snippet), m.ThreadID, m.Importance,
			m.Received, senderKey(m.FromName, m.FromAddr), SortKey(m.To), m.Phish, m.Spam)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue // schon vorhanden
		}
		id, _ := res.LastInsertId()
		m.ID = id
		if _, err := fts.ExecContext(ctx, id, m.Subject, m.FromName+" "+m.FromAddr, m.To+" "+m.Cc, docs[i].Body, m.AttachNames); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FolderUIDs liefert alle bekannten UIDs eines Ordners (für den Abgleich gelöschter Mails).
func (s *Store) FolderUIDs(ctx context.Context, folderID int64) (map[uint32]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT uid,id FROM messages WHERE folder_id=?`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32]int64{}
	for rows.Next() {
		var uid uint32
		var id int64
		if err := rows.Scan(&uid, &id); err != nil {
			return nil, err
		}
		out[uid] = id
	}
	return out, rows.Err()
}

func (s *Store) CountFolder(ctx context.Context, folderID int64) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM messages WHERE folder_id=?`, folderID).Scan(&n)
	return n, err
}

func (s *Store) DeleteMessages(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM messages_fts WHERE rowid=?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE id=?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ClearFolderMessages(ctx context.Context, folderID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages_fts WHERE rowid IN (SELECT id FROM messages WHERE folder_id=?)`, folderID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE folder_id=?`, folderID); err != nil {
		return err
	}
	return tx.Commit()
}

type FlagUpdate struct {
	UID                     uint32
	Seen, Flagged, Answered bool
}

// UpdateFlags übernimmt Flags vom Server und meldet, bei wie vielen Mails sich etwas geändert hat.
func (s *Store) UpdateFlags(ctx context.Context, folderID int64, ups []FlagUpdate) (int, error) {
	if len(ups) == 0 {
		return 0, nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	st, err := tx.PrepareContext(ctx, `UPDATE messages SET seen=?, flagged=?, answered=? WHERE folder_id=? AND uid=?
		AND (seen IS NOT ? OR flagged IS NOT ? OR answered IS NOT ?)`)
	if err != nil {
		return 0, err
	}
	defer st.Close()
	changed := 0
	for _, u := range ups {
		res, err := st.ExecContext(ctx, u.Seen, u.Flagged, u.Answered, folderID, u.UID, u.Seen, u.Flagged, u.Answered)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			changed++
		}
	}
	return changed, tx.Commit()
}

func (s *Store) SetMessageFlag(ctx context.Context, id int64, flag string, value bool) error {
	col := map[string]string{"seen": "seen", "flagged": "flagged", "answered": "answered"}[flag]
	if col == "" {
		return errors.New("unbekanntes Flag")
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE messages SET `+col+`=? WHERE id=?`, value, id)
	return err
}

// ListFolder liefert eine Seite der Nachrichtenliste in der gewünschten
// Sortierung und den Cursor für die nächste Seite.
func (s *Store) ListFolder(ctx context.Context, folderID int64, so Sort, cursor string, limit int) ([]*Message, string, error) {
	q := `SELECT ` + msgCols + so.selectCols() + ` FROM messages m WHERE m.folder_id=?`
	args := []any{folderID}
	cond, cargs := so.after(cursor)
	q += cond + so.orderBy() + ` LIMIT ?`
	args = append(append(args, cargs...), limit)
	return s.queryPage(ctx, so, q, limit, args...)
}

// SetRisk speichert die (verfeinerte) Spam-/Phishing-Einschätzung.
func (s *Store) SetRisk(ctx context.Context, id int64, phish, spam int) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE messages SET phish=?, spam=? WHERE id=?`, phish, spam, id)
	return err
}

// NeedsReceived: Ordner, deren Eingangsdaten nach dem Update noch vom
// Server geholt werden müssen.
func (s *Store) NeedsReceived(ctx context.Context, folderID int64) bool {
	var n int
	s.DB.QueryRowContext(ctx, `SELECT need_received FROM folders WHERE id=?`, folderID).Scan(&n)
	return n == 1
}

// SetReceived trägt die Eingangsdaten vom Server nach.
func (s *Store) SetReceived(ctx context.Context, folderID int64, dates map[uint32]int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.PrepareContext(ctx, `UPDATE messages SET received=? WHERE folder_id=? AND uid=? AND received<>?`)
	if err != nil {
		return err
	}
	defer st.Close()
	for uid, d := range dates {
		if d <= 0 {
			continue
		}
		if _, err := st.ExecContext(ctx, d, folderID, uid, d); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE folders SET need_received=0 WHERE id=?`, folderID); err != nil {
		return err
	}
	return tx.Commit()
}

// --- Identitäten (Absender + Signatur) --------------------------------------

type Identity struct {
	ID            int64  `json:"id"`
	AccountID     int64  `json:"accountId"`
	UserID        int64  `json:"userId"` // 0 = für alle Benutzer
	Name          string `json:"name"`
	Email         string `json:"email"`
	ReplyTo       string `json:"replyTo"`
	SignatureHTML string `json:"signatureHtml"`
	IsDefault     bool   `json:"isDefault"`
}

// Identities liefert die Identitäten, die ein Benutzer verwenden darf.
func (s *Store) Identities(ctx context.Context, userID int64, all bool) ([]*Identity, error) {
	q := `SELECT id,account_id,COALESCE(user_id,0),name,email,reply_to,signature_html,is_default FROM identities`
	var args []any
	if !all {
		q += ` WHERE user_id IS NULL OR user_id=?`
		args = append(args, userID)
	}
	q += ` ORDER BY is_default DESC, name`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Identity{}
	for rows.Next() {
		i := &Identity{}
		if err := rows.Scan(&i.ID, &i.AccountID, &i.UserID, &i.Name, &i.Email, &i.ReplyTo, &i.SignatureHTML, &i.IsDefault); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Store) Identity(ctx context.Context, id int64) (*Identity, error) {
	i := &Identity{}
	err := s.DB.QueryRowContext(ctx, `SELECT id,account_id,COALESCE(user_id,0),name,email,reply_to,signature_html,is_default FROM identities WHERE id=?`, id).
		Scan(&i.ID, &i.AccountID, &i.UserID, &i.Name, &i.Email, &i.ReplyTo, &i.SignatureHTML, &i.IsDefault)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return i, err
}

func (s *Store) SaveIdentity(ctx context.Context, i *Identity) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if i.IsDefault {
		if _, err := tx.ExecContext(ctx, `UPDATE identities SET is_default=0 WHERE account_id=?`, i.AccountID); err != nil {
			return err
		}
	}
	if i.ID == 0 {
		res, err := tx.ExecContext(ctx, `INSERT INTO identities(account_id,user_id,name,email,reply_to,signature_html,is_default) VALUES(?,?,?,?,?,?,?)`,
			i.AccountID, nullID(i.UserID), i.Name, strings.TrimSpace(i.Email), strings.TrimSpace(i.ReplyTo), i.SignatureHTML, i.IsDefault)
		if err != nil {
			return err
		}
		i.ID, _ = res.LastInsertId()
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE identities SET account_id=?,user_id=?,name=?,email=?,reply_to=?,signature_html=?,is_default=? WHERE id=?`,
			i.AccountID, nullID(i.UserID), i.Name, strings.TrimSpace(i.Email), strings.TrimSpace(i.ReplyTo), i.SignatureHTML, i.IsDefault, i.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteIdentity(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM identities WHERE id=?`, id)
	return err
}
