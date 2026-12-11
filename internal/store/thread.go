package store

import (
	"context"
	"database/sql"
	"sort"
	"strings"
)

// threadRoot bestimmt die Gesprächs-ID einer Mail: die erste Message-ID aus
// References (Beginn des Gesprächs). Fehlt References (manche Programme
// schicken nur In-Reply-To), wird das Gespräch der beantworteten Mail
// übernommen – egal, in welchem Ordner sie liegt.
func threadRoot(ctx context.Context, tx *sql.Tx, m *Message) string {
	if f := strings.Fields(m.References); len(f) > 0 {
		if id := strings.Trim(f[0], "<>"); id != "" {
			return id
		}
	}
	if m.InReplyTo != "" {
		var t string
		if err := tx.QueryRowContext(ctx, `SELECT thread_id FROM messages WHERE message_id=? AND thread_id<>'' LIMIT 1`, m.InReplyTo).Scan(&t); err == nil {
			return t
		}
		return m.InReplyTo
	}
	return m.MessageID
}

// Thread liefert alle Mails desselben Gesprächs aus allen Ordnern aller
// Postfächer, älteste zuerst. Liegt dieselbe Mail mehrfach vor (z. B. im
// Posteingang und im Archiv), erscheint sie nur einmal.
func (s *Store) Thread(ctx context.Context, m *Message) ([]*Message, error) {
	ids := map[string]bool{}
	add := func(v string) {
		if v = strings.Trim(v, "<> "); v != "" {
			ids[v] = true
		}
	}
	add(m.ThreadID)
	add(m.MessageID)
	add(m.InReplyTo)
	for _, r := range strings.Fields(m.References) {
		add(r)
	}
	found := map[int64]*Message{}
	// zwei Runden: so werden auch Gespräche verbunden, deren Gesprächs-ID
	// durch unvollständige References auseinanderläuft
	for round := 0; round < 2 && len(ids) > 0 && len(ids) <= 200; round++ {
		args := make([]any, 0, len(ids))
		for id := range ids {
			args = append(args, id)
		}
		in := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
		rows, err := s.DB.QueryContext(ctx, `SELECT `+msgCols+` FROM messages m
			WHERE m.thread_id IN (`+in+`) OR m.message_id IN (`+in+`) ORDER BY m.date LIMIT 300`, append(args, args...)...)
		if err != nil {
			return nil, err
		}
		next := map[string]bool{}
		for rows.Next() {
			x, err := s.scanMessage(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			if _, ok := found[x.ID]; ok {
				continue
			}
			found[x.ID] = x
			for _, v := range []string{x.ThreadID, x.MessageID} {
				if v != "" && !ids[v] {
					next[v] = true
				}
			}
		}
		rows.Close()
		if len(next) == 0 {
			break
		}
		for v := range next {
			ids[v] = true
		}
	}
	// doppelte Kopien derselben Mail zusammenfassen (die aktuelle bevorzugen)
	byKey := map[string]*Message{}
	for _, x := range found {
		k := x.Key()
		if old, ok := byKey[k]; !ok || x.ID == m.ID || (old.ID != m.ID && x.ID > old.ID) {
			byKey[k] = x
		}
	}
	out := make([]*Message, 0, len(byKey))
	for _, x := range byKey {
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date < out[j].Date
		}
		return out[i].ID < out[j].ID
	})
	return out, s.enrich(ctx, out)
}

// ThreadComment ist eine interne Notiz zu einer anderen Mail desselben Gesprächs.
type ThreadComment struct {
	Comment
	MessageID int64  `json:"messageId"` // die Mail, zu der die Notiz gehört
	Subject   string `json:"subject"`
	MailDate  int64  `json:"mailDate"`
}

// ThreadComments sammelt die Notizen aller übrigen Mails eines Gesprächs.
func (s *Store) ThreadComments(ctx context.Context, thread []*Message, self *Message) ([]*ThreadComment, error) {
	out := []*ThreadComment{}
	for _, x := range thread {
		if x.Key() == self.Key() || x.Comments == 0 {
			continue
		}
		cs, err := s.Comments(ctx, x.Key())
		if err != nil {
			return nil, err
		}
		for _, c := range cs {
			out = append(out, &ThreadComment{Comment: *c, MessageID: x.ID, Subject: x.Subject, MailDate: x.Date})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out, nil
}

// --- Priorität --------------------------------------------------------------------

const (
	PrioUrgent = 1
	PrioHigh   = 2
	PrioLow    = 4
)

// SetPriority setzt die Team-Priorität (0 = normal, entfernt den Eintrag).
func (s *Store) SetPriority(ctx context.Context, key string, level int, by int64) error {
	if level == 0 || level == 3 {
		_, err := s.DB.ExecContext(ctx, `DELETE FROM priorities WHERE message_key=?`, key)
		return err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO priorities(message_key,level,set_by,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(message_key) DO UPDATE SET level=excluded.level, set_by=excluded.set_by, updated_at=excluded.updated_at`,
		key, level, nullID(by), now())
	return err
}

func (s *Store) Priority(ctx context.Context, key string) int {
	var l int
	_ = s.DB.QueryRowContext(ctx, `SELECT level FROM priorities WHERE message_key=?`, key).Scan(&l)
	return l
}

// Important liefert alle Mails mit Priorität dringend/hoch, die noch nicht
// erledigt sind – dringendste zuerst, dann neueste.
// allow begrenzt auf Ordner, die der Benutzer sehen darf (nil = alle).
func (s *Store) Important(ctx context.Context, accountID int64, allow func(folderID int64) bool) ([]*Message, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT p.message_key FROM priorities p
		LEFT JOIN assignments a ON a.message_key=p.message_key
		WHERE p.level <= 2 AND COALESCE(a.status,'offen') <> 'erledigt'
		ORDER BY p.level, p.updated_at DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return nil, err
		}
		keys = append(keys, k)
	}
	rows.Close()
	out := []*Message{}
	for _, k := range keys {
		m, err := s.MessageByKeyIn(ctx, k, allow)
		if err != nil {
			continue // Mail inzwischen gelöscht oder nicht sichtbar
		}
		if accountID > 0 && !s.inAccount(ctx, m.FolderID, accountID) {
			continue
		}
		out = append(out, m)
	}
	if err := s.enrich(ctx, out); err != nil {
		return nil, err
	}
	// enrich liefert die Priorität; Reihenfolge nach Priorität, dann Datum
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].Date > out[j].Date
	})
	return out, nil
}

func (s *Store) inAccount(ctx context.Context, folderID, accountID int64) bool {
	var a int64
	_ = s.DB.QueryRowContext(ctx, `SELECT account_id FROM folders WHERE id=?`, folderID).Scan(&a)
	return a == accountID
}

func (s *Store) CountImportant(ctx context.Context) int {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM priorities p LEFT JOIN assignments a ON a.message_key=p.message_key
		WHERE p.level <= 2 AND COALESCE(a.status,'offen') <> 'erledigt'`).Scan(&n)
	return n
}
