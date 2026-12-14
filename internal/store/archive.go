package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Mail-Archiv: von jeder Mail wird die vollständige Originalnachricht (mit
// Anhängen) verschlüsselt in eigenen Dateien abgelegt (Paket archive). Hier
// stehen die Verzeichnisdaten und der Volltextindex dazu.
//
// Unveränderbarkeit:
//   - Trigger verhindern UPDATE und DELETE auf der Tabelle archive.
//   - Jeder Eintrag enthält den Hash des vorherigen (Hash-Kette). Wird ein
//     Eintrag nachträglich geändert oder entfernt, fällt das bei der Prüfung auf.
//   - Die Prüfsumme der Originalmail (sha256) steht im Eintrag; die Datei wird
//     beim Lesen und bei der Prüfung damit verglichen.
//   - Postfächer haben keinen Fremdschlüssel: wird ein Postfach in HotelMail
//     gelöscht, bleibt sein Archiv erhalten.

// ArchiveEntry ist ein Eintrag im Archiv.
type ArchiveEntry struct {
	ID          int64  `json:"id"`
	AccountID   int64  `json:"accountId"`
	AccountName string `json:"accountName"`
	OwnerID     int64  `json:"-"` // eigenes Postfach eines Mitarbeiters: nur er sieht das Archiv
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	MessageID   string `json:"messageId"`
	Subject     string `json:"subject"`
	FromName    string `json:"fromName"`
	FromAddr    string `json:"fromAddr"`
	To          string `json:"to"`
	Cc          string `json:"cc"`
	Date        int64  `json:"date"`
	Received    int64  `json:"received"`
	Folder      string `json:"folder"`
	HasAttach   bool   `json:"hasAttach"`
	AttachNames string `json:"attachNames"`
	Source      string `json:"source"`
	ArchivedAt  int64  `json:"archivedAt"`
	PrevHash    string `json:"-"`
	EntryHash   string `json:"entryHash"`

	// nicht gespeichert: Wo liegt die Mail gerade im Postfach? (0 = nicht mehr auf dem Server)
	MessageRef int64  `json:"messageRef"`
	InFolder   string `json:"inFolder"`
}

const archCols = `a.id,a.account_id,a.account_name,a.owner_id,a.sha256,a.size,a.message_id,a.subject,a.from_name,a.from_addr,a.to_list,a.cc_list,
	a.date,a.received,a.folder,a.has_attach,a.attach_names,a.source,a.archived_at,a.prev_hash,a.entry_hash`

func scanArchive(sc interface{ Scan(...any) error }) (*ArchiveEntry, error) {
	e := &ArchiveEntry{}
	err := sc.Scan(&e.ID, &e.AccountID, &e.AccountName, &e.OwnerID, &e.SHA256, &e.Size, &e.MessageID, &e.Subject, &e.FromName, &e.FromAddr,
		&e.To, &e.Cc, &e.Date, &e.Received, &e.Folder, &e.HasAttach, &e.AttachNames, &e.Source, &e.ArchivedAt, &e.PrevHash, &e.EntryHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

// chainHash bildet den Hash eines Eintrags aus allen gespeicherten Feldern
// und dem Hash des Vorgängers.
func chainHash(e *ArchiveEntry) string {
	h := sha256.New()
	fmt.Fprintf(h, "hm-archiv-1\n%s\n%d\n%d\n%q\n%d\n%s\n%d\n%q\n%q\n%q\n%q\n%q\n%q\n%d\n%d\n%q\n%t\n%q\n%s\n%d\n",
		e.PrevHash, e.ID, e.AccountID, e.AccountName, e.OwnerID, e.SHA256, e.Size, e.MessageID, e.Subject, e.FromName, e.FromAddr,
		e.To, e.Cc, e.Date, e.Received, e.Folder, e.HasAttach, e.AttachNames, e.Source, e.ArchivedAt)
	return hex.EncodeToString(h.Sum(nil))
}

// genesisHash ist der „Vorgänger“ des ersten Eintrags.
const genesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

// InsertArchive legt einen Eintrag an. Gibt es die gleiche Mail (gleiche
// Prüfsumme) im Postfach schon, wird der bestehende Eintrag geliefert.
func (s *Store) InsertArchive(ctx context.Context, e *ArchiveEntry, body string) (id int64, created bool, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT id FROM archive WHERE account_id=? AND sha256=?`, e.AccountID, e.SHA256).Scan(&id)
	if err == nil {
		return id, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	var lastID int64
	prev := genesisHash
	err = tx.QueryRowContext(ctx, `SELECT id, entry_hash FROM archive ORDER BY id DESC LIMIT 1`).Scan(&lastID, &prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	e.ID = lastID + 1
	e.PrevHash = prev
	if e.ArchivedAt == 0 {
		e.ArchivedAt = now()
	}
	e.EntryHash = chainHash(e)
	_, err = tx.ExecContext(ctx, `INSERT INTO archive(id,account_id,account_name,owner_id,sha256,size,message_id,subject,from_name,from_addr,to_list,cc_list,
		date,received,folder,has_attach,attach_names,source,archived_at,prev_hash,entry_hash) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, e.AccountID, e.AccountName, e.OwnerID, e.SHA256, e.Size, e.MessageID, e.Subject, e.FromName, e.FromAddr, e.To, e.Cc,
		e.Date, e.Received, e.Folder, e.HasAttach, e.AttachNames, e.Source, e.ArchivedAt, e.PrevHash, e.EntryHash)
	if err != nil {
		return 0, false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO archive_fts(rowid,subject,sender,recipients,body,attachments) VALUES(?,?,?,?,?,?)`,
		e.ID, e.Subject, e.FromName+" "+e.FromAddr, e.To+" "+e.Cc, body, e.AttachNames); err != nil {
		return 0, false, err
	}
	return e.ID, true, tx.Commit()
}

func (s *Store) ArchiveEntry(ctx context.Context, id int64) (*ArchiveEntry, error) {
	e, err := scanArchive(s.DB.QueryRowContext(ctx, `SELECT `+archCols+` FROM archive a WHERE a.id=?`, id))
	if err != nil {
		return nil, err
	}
	s.locate(ctx, []*ArchiveEntry{e})
	return e, nil
}

// ArchiveMatch findet eine bereits archivierte Mail anhand von Message-ID und
// Größe (z. B. nach dem Verschieben in einen anderen Ordner) – dann muss sie
// nicht erneut heruntergeladen werden.
func (s *Store) ArchiveMatch(ctx context.Context, accountID int64, messageID string, size int64) int64 {
	if messageID == "" || size <= 0 {
		return 0
	}
	var id int64
	_ = s.DB.QueryRowContext(ctx, `SELECT id FROM archive WHERE account_id=? AND message_id=? AND size=? ORDER BY id LIMIT 1`,
		accountID, messageID, size).Scan(&id)
	return id
}

// LinkArchive vermerkt an der Mail im Index, wo ihre Archivkopie liegt.
func (s *Store) LinkArchive(ctx context.Context, messageID, archiveID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE messages SET archive_id=? WHERE id=?`, archiveID, messageID)
	return err
}

// Pending ist eine Mail, die noch heruntergeladen werden muss.
type Pending struct {
	ID        int64
	UID       uint32
	MessageID string
	Size      int64
}

// Unarchived liefert noch nicht archivierte Mails eines Ordners, neueste zuerst.
func (s *Store) Unarchived(ctx context.Context, folderID int64, limit int) ([]Pending, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,uid,message_id,size FROM messages WHERE folder_id=? AND archive_id=0
		ORDER BY received DESC LIMIT ?`, folderID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Pending
	for rows.Next() {
		var p Pending
		if err := rows.Scan(&p.ID, &p.UID, &p.MessageID, &p.Size); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// HasUnarchived: liegen in dem Ordner noch Mails, die nicht heruntergeladen sind?
func (s *Store) HasUnarchived(ctx context.Context, folderID int64) bool {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM messages WHERE folder_id=? AND archive_id=0)`, folderID).Scan(&n)
	return n == 1
}

// locate trägt ein, ob und wo die Mail noch im Postfach liegt.
func (s *Store) locate(ctx context.Context, es []*ArchiveEntry) {
	for _, e := range es {
		_ = s.DB.QueryRowContext(ctx, `SELECT m.id, f.name FROM messages m JOIN folders f ON f.id=m.folder_id
			WHERE m.archive_id=? AND f.account_id=? ORDER BY m.id DESC LIMIT 1`, e.ID, e.AccountID).Scan(&e.MessageRef, &e.InFolder)
	}
}

// ListArchive: Seite der archivierten Mails eines Postfachs (neueste zuerst),
// optional mit Suchanfrage (gleiche Syntax wie die normale Suche).
func (s *Store) ListArchive(ctx context.Context, accountID int64, q Query, cursor string, limit int) ([]*ArchiveEntry, string, error) {
	var sb strings.Builder
	args := []any{}
	sb.WriteString(`SELECT ` + archCols + ` FROM archive a`)
	if q.FTS != "" {
		sb.WriteString(` JOIN archive_fts ON archive_fts.rowid=a.id WHERE archive_fts MATCH ? AND a.account_id=?`)
		args = append(args, q.FTS, accountID)
	} else {
		sb.WriteString(` WHERE a.account_id=?`)
		args = append(args, accountID)
	}
	if q.After > 0 {
		sb.WriteString(` AND a.date >= ?`)
		args = append(args, q.After)
	}
	if q.Before > 0 {
		sb.WriteString(` AND a.date < ?`)
		args = append(args, q.Before)
	}
	if q.HasAttach {
		sb.WriteString(` AND a.has_attach=1`)
	}
	if cursor != "" {
		var rec, id int64
		if _, err := fmt.Sscanf(cursor, "%d.%d", &rec, &id); err == nil {
			sb.WriteString(` AND (a.received < ? OR (a.received = ? AND a.id < ?))`)
			args = append(args, rec, rec, id)
		}
	}
	sb.WriteString(` ORDER BY a.received DESC, a.id DESC LIMIT ?`)
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []*ArchiveEntry{}
	for rows.Next() {
		e, err := scanArchive(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	rows.Close()
	s.locate(ctx, out)
	next := ""
	if len(out) == limit {
		l := out[len(out)-1]
		next = fmt.Sprintf("%d.%d", l.Received, l.ID)
	}
	return out, next, nil
}

// ArchiveRange liefert alle Einträge eines Postfachs in einem Zeitraum (Export),
// nach ID sortiert; fn wird für jeden Eintrag aufgerufen.
func (s *Store) ArchiveRange(ctx context.Context, accountID, from, to int64, fn func(*ArchiveEntry) error) error {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+archCols+` FROM archive a WHERE a.account_id=? AND a.received >= ? AND a.received < ? ORDER BY a.id`,
		accountID, from, to)
	if err != nil {
		return err
	}
	var list []*ArchiveEntry
	for rows.Next() {
		e, err := scanArchive(rows)
		if err != nil {
			rows.Close()
			return err
		}
		list = append(list, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, e := range list {
		if err := fn(e); err != nil {
			return err
		}
	}
	return nil
}

// ArchiveChain geht alle Einträge in Reihenfolge durch (für die Prüfung).
func (s *Store) ArchiveChain(ctx context.Context, fn func(*ArchiveEntry) error) error {
	var last int64
	for {
		rows, err := s.DB.QueryContext(ctx, `SELECT `+archCols+` FROM archive a WHERE a.id > ? ORDER BY a.id LIMIT 500`, last)
		if err != nil {
			return err
		}
		var page []*ArchiveEntry
		for rows.Next() {
			e, err := scanArchive(rows)
			if err != nil {
				rows.Close()
				return err
			}
			page = append(page, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(page) == 0 {
			return nil
		}
		for _, e := range page {
			if err := fn(e); err != nil {
				return err
			}
		}
		last = page[len(page)-1].ID
	}
}

// VerifyEntry prüft den Hash eines Eintrags gegen seinen Inhalt und den Vorgänger.
func VerifyEntry(e *ArchiveEntry, prevHash string) error {
	if e.PrevHash != prevHash {
		return fmt.Errorf("Eintrag %d: Kette unterbrochen (Vorgänger fehlt oder wurde verändert)", e.ID)
	}
	if chainHash(e) != e.EntryHash {
		return fmt.Errorf("Eintrag %d: Daten wurden verändert", e.ID)
	}
	return nil
}

// GenesisHash ist der Vorgänger-Hash des ersten Eintrags.
func GenesisHash() string { return genesisHash }

// ArchiveAccount fasst das Archiv eines Postfachs zusammen.
type ArchiveAccount struct {
	AccountID int64  `json:"accountId"`
	Name      string `json:"name"`
	Count     int64  `json:"count"`
	Bytes     int64  `json:"bytes"`
	First     int64  `json:"first"`
	Last      int64  `json:"last"`
	Exists    bool   `json:"exists"` // Postfach ist noch in HotelMail eingerichtet
}

// ArchiveAccounts listet die Firmenpostfächer im Archiv – auch gelöschte.
// Eigene Postfächer der Mitarbeiter erscheinen hier nicht.
func (s *Store) ArchiveAccounts(ctx context.Context) ([]*ArchiveAccount, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT a.account_id,
		(SELECT account_name FROM archive x WHERE x.account_id=a.account_id ORDER BY x.id DESC LIMIT 1),
		count(*), sum(a.size), min(a.received), max(a.received),
		EXISTS(SELECT 1 FROM accounts c WHERE c.id=a.account_id)
		FROM archive a WHERE a.owner_id=0 GROUP BY a.account_id ORDER BY 2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*ArchiveAccount{}
	for rows.Next() {
		a := &ArchiveAccount{}
		if err := rows.Scan(&a.AccountID, &a.Name, &a.Count, &a.Bytes, &a.First, &a.Last, &a.Exists); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ArchiveProgress: wie viele Mails eines Postfachs sind schon heruntergeladen?
func (s *Store) ArchiveProgress(ctx context.Context, accountID int64) (done, total int64, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(m.archive_id<>0),0) FROM messages m JOIN folders f ON f.id=m.folder_id
		WHERE f.account_id=? AND f.special_use<>'\Drafts'`, accountID).Scan(&total, &done)
	return
}
