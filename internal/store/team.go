package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Key ist der stabile Schlüssel einer Mail für Kommentare und Zuweisungen.
// Normalerweise die Message-ID (bleibt beim Verschieben gleich); fehlt sie,
// wird Ordner+UID verwendet.
func (m *Message) Key() string {
	if m.MessageID != "" {
		return m.MessageID
	}
	return fmt.Sprintf("uid:%d:%d", m.FolderID, m.UID)
}

// enrich ergänzt eine Nachrichtenliste um Kommentaranzahl und Zuständigkeit.
// Bewusst als zweite, kleine Abfrage (nur für die angezeigte Seite), damit
// die Suche über große Datenmengen nicht langsamer wird.
func (s *Store) enrich(ctx context.Context, msgs []*Message) error {
	if len(msgs) == 0 {
		return nil
	}
	byKey := map[string][]*Message{}
	args := make([]any, 0, len(msgs))
	for _, m := range msgs {
		k := m.Key()
		if _, ok := byKey[k]; !ok {
			args = append(args, k)
		}
		byKey[k] = append(byKey[k], m)
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	rows, err := s.DB.QueryContext(ctx, `SELECT message_key, count(*) FROM comments WHERE message_key IN (`+in+`) GROUP BY message_key`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			rows.Close()
			return err
		}
		for _, m := range byKey[k] {
			m.Comments = n
		}
	}
	rows.Close()
	rows, err = s.DB.QueryContext(ctx, `SELECT a.message_key, COALESCE(a.user_id,0), COALESCE(u.display_name,''), a.status
		FROM assignments a LEFT JOIN users u ON u.id=a.user_id WHERE a.message_key IN (`+in+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k, name, status string
		var uid int64
		if err := rows.Scan(&k, &uid, &name, &status); err != nil {
			return err
		}
		for _, m := range byKey[k] {
			m.AssigneeID, m.Assignee, m.Status = uid, name, status
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	rows, err = s.DB.QueryContext(ctx, `SELECT message_key, level FROM priorities WHERE message_key IN (`+in+`)`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k string
		var l int
		if err := rows.Scan(&k, &l); err != nil {
			rows.Close()
			return err
		}
		for _, m := range byKey[k] {
			m.Priority = l
		}
	}
	rows.Close()
	// Größe des Gesprächs (verschiedene Mails, über alle Ordner)
	threads := map[string][]*Message{}
	targs := []any{}
	for _, m := range msgs {
		if m.ThreadID == "" {
			continue
		}
		if _, ok := threads[m.ThreadID]; !ok {
			targs = append(targs, m.ThreadID)
		}
		threads[m.ThreadID] = append(threads[m.ThreadID], m)
	}
	if len(targs) == 0 {
		return nil
	}
	tin := strings.TrimSuffix(strings.Repeat("?,", len(targs)), ",")
	rows, err = s.DB.QueryContext(ctx, `SELECT thread_id, count(DISTINCT CASE WHEN message_id<>'' THEN message_id ELSE id END)
		FROM messages WHERE thread_id IN (`+tin+`) GROUP BY thread_id`, targs...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		var n int
		if err := rows.Scan(&t, &n); err != nil {
			return err
		}
		for _, m := range threads[t] {
			m.ThreadSize = n
		}
	}
	return rows.Err()
}

// --- Vorlagen --------------------------------------------------------------------

type Template struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Category  string `json:"category"`
	Subject   string `json:"subject"`
	Body      string `json:"body"`     // Textfassung (auch für Platzhalter-Erkennung)
	BodyHTML  string `json:"bodyHtml"` // formatiert, bereinigt; leer = nur Text
	CreatedBy int64  `json:"createdBy"`
	Author    string `json:"author"`
	UpdatedAt int64  `json:"updatedAt"`
	UseCount  int    `json:"useCount"`
	Shared    bool   `json:"shared"` // für alle Mitarbeiter; sonst nur für den Ersteller
}

// Visible sagt, ob der Benutzer die Vorlage sehen und verwenden darf.
func (t *Template) Visible(uid int64) bool { return t.Shared || t.CreatedBy == uid }

// Templates liefert die Vorlagen für alle und die persönlichen Vorlagen des Benutzers.
func (s *Store) Templates(ctx context.Context, uid int64) ([]*Template, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT t.id,t.name,t.category,t.subject,t.body,t.body_html,COALESCE(t.created_by,0),COALESCE(u.display_name,''),t.updated_at,t.use_count,t.shared
		FROM templates t LEFT JOIN users u ON u.id=t.created_by WHERE t.shared=1 OR t.created_by=?
		ORDER BY t.category COLLATE NOCASE, t.name COLLATE NOCASE`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Template{}
	for rows.Next() {
		t := &Template{}
		if err := rows.Scan(&t.ID, &t.Name, &t.Category, &t.Subject, &t.Body, &t.BodyHTML, &t.CreatedBy, &t.Author, &t.UpdatedAt, &t.UseCount, &t.Shared); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) Template(ctx context.Context, id int64) (*Template, error) {
	t := &Template{}
	err := s.DB.QueryRowContext(ctx, `SELECT id,name,category,subject,body,body_html,COALESCE(created_by,0),updated_at,use_count,shared FROM templates WHERE id=?`, id).
		Scan(&t.ID, &t.Name, &t.Category, &t.Subject, &t.Body, &t.BodyHTML, &t.CreatedBy, &t.UpdatedAt, &t.UseCount, &t.Shared)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

func (s *Store) SaveTemplate(ctx context.Context, t *Template) error {
	if t.ID == 0 {
		res, err := s.DB.ExecContext(ctx, `INSERT INTO templates(name,category,subject,body,body_html,created_by,updated_at,shared) VALUES(?,?,?,?,?,?,?,?)`,
			t.Name, t.Category, t.Subject, t.Body, t.BodyHTML, nullID(t.CreatedBy), now(), t.Shared)
		if err != nil {
			return err
		}
		t.ID, _ = res.LastInsertId()
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE templates SET name=?,category=?,subject=?,body=?,body_html=?,updated_at=?,shared=? WHERE id=?`,
		t.Name, t.Category, t.Subject, t.Body, t.BodyHTML, now(), t.Shared, t.ID)
	return err
}

func (s *Store) DeleteTemplate(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM templates WHERE id=?`, id)
	return err
}

func (s *Store) TemplateUsed(ctx context.Context, id int64) {
	_, _ = s.DB.ExecContext(ctx, `UPDATE templates SET use_count=use_count+1 WHERE id=?`, id)
}

// --- Interne Kommentare ---------------------------------------------------------------

type Comment struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"userId"`
	Author    string `json:"author"`
	Body      string `json:"body"`
	CreatedAt int64  `json:"createdAt"`
}

func (s *Store) Comments(ctx context.Context, key string) ([]*Comment, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT c.id, COALESCE(c.user_id,0), COALESCE(u.display_name,'(gelöschter Benutzer)'), c.body, c.created_at
		FROM comments c LEFT JOIN users u ON u.id=c.user_id WHERE c.message_key=? ORDER BY c.created_at, c.id`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Comment{}
	for rows.Next() {
		c := &Comment{}
		if err := rows.Scan(&c.ID, &c.UserID, &c.Author, &c.Body, &c.CreatedAt); err != nil {
			return nil, err
		}
		c.Body = s.open(c.Body)
		out = append(out, c)
	}
	return out, rows.Err()
}

var mentionRe = regexp.MustCompile(`@([\p{L}0-9._-]+)`)

// AddComment speichert einen Kommentar und benachrichtigt erwähnte Kollegen
// (@benutzername) sowie den Zuständigen der Mail.
func (s *Store) AddComment(ctx context.Context, key string, author *User, body string) (*Comment, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t := now()
	res, err := tx.ExecContext(ctx, `INSERT INTO comments(message_key,user_id,body,created_at) VALUES(?,?,?,?)`, key, author.ID, s.seal(body), t)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	notified := map[int64]bool{author.ID: true}
	excerpt := body
	if r := []rune(excerpt); len(r) > 140 {
		excerpt = string(r[:140]) + "…"
	}
	notify := func(uid int64, kind string) error {
		if notified[uid] {
			return nil
		}
		notified[uid] = true
		_, err := tx.ExecContext(ctx, `INSERT INTO notifications(user_id,message_key,kind,from_user,text,created_at) VALUES(?,?,?,?,?,?)`,
			uid, key, kind, author.ID, s.seal(excerpt), t)
		return err
	}
	for _, m := range mentionRe.FindAllStringSubmatch(body, 20) {
		var uid int64
		name := strings.TrimRight(m[1], ".-_")
		if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE username=? AND disabled=0`, name).Scan(&uid); err == nil {
			if err := notify(uid, "mention"); err != nil {
				return nil, err
			}
		}
	}
	var assignee sql.NullInt64
	_ = tx.QueryRowContext(ctx, `SELECT user_id FROM assignments WHERE message_key=? AND status='offen'`, key).Scan(&assignee)
	if assignee.Valid {
		if err := notify(assignee.Int64, "comment"); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Comment{ID: id, UserID: author.ID, Author: author.DisplayName, Body: body, CreatedAt: t}, nil
}

// DeleteComment löscht einen eigenen Kommentar (Admins: jeden).
func (s *Store) DeleteComment(ctx context.Context, id int64, u *User) error {
	q := `DELETE FROM comments WHERE id=? AND user_id=?`
	args := []any{id, u.ID}
	if u.IsAdmin() {
		q, args = `DELETE FROM comments WHERE id=?`, []any{id}
	}
	res, err := s.DB.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Zuweisung ----------------------------------------------------------------------

type Assignment struct {
	UserID     int64  `json:"userId"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	AssignedBy string `json:"assignedBy"`
	UpdatedAt  int64  `json:"updatedAt"`
}

func (s *Store) Assignment(ctx context.Context, key string) (*Assignment, error) {
	a := &Assignment{}
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(a.user_id,0), COALESCE(u.display_name,''), a.status, COALESCE(b.display_name,''), a.updated_at
		FROM assignments a LEFT JOIN users u ON u.id=a.user_id LEFT JOIN users b ON b.id=a.assigned_by WHERE a.message_key=?`, key).
		Scan(&a.UserID, &a.Name, &a.Status, &a.AssignedBy, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

// Assign setzt Zuständigen (0 = niemand) und Status. Der neue Zuständige
// wird benachrichtigt.
func (s *Store) Assign(ctx context.Context, key string, userID int64, status string, by *User) error {
	if status != "offen" && status != "erledigt" {
		return errors.New("ungültiger Status")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var prev sql.NullInt64
	_ = tx.QueryRowContext(ctx, `SELECT user_id FROM assignments WHERE message_key=?`, key).Scan(&prev)
	if userID == 0 && status == "offen" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM assignments WHERE message_key=?`, key); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `INSERT INTO assignments(message_key,user_id,status,assigned_by,updated_at) VALUES(?,?,?,?,?)
			ON CONFLICT(message_key) DO UPDATE SET user_id=excluded.user_id, status=excluded.status, assigned_by=excluded.assigned_by, updated_at=excluded.updated_at`,
			key, nullID(userID), status, by.ID, now()); err != nil {
			return err
		}
	}
	if userID != 0 && userID != by.ID && (!prev.Valid || prev.Int64 != userID) && status == "offen" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO notifications(user_id,message_key,kind,from_user,text,created_at) VALUES(?,?,'assign',?,?,?)`,
			userID, key, by.ID, s.seal(by.DisplayName+" hat dir diese Mail zugewiesen"), now()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- Benachrichtigungen & „Für mich“ ----------------------------------------------------

type Notification struct {
	ID        int64  `json:"id"`
	Key       string `json:"-"`
	Kind      string `json:"kind"`
	From      string `json:"from"`
	Text      string `json:"text"`
	CreatedAt int64  `json:"createdAt"`
	Read      bool   `json:"read"`
}

// UnreadCount: ungelesene Benachrichtigungen + offene Zuweisungen.
func (s *Store) MyCounts(ctx context.Context, userID int64) (unread, open int, err error) {
	if err = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM notifications WHERE user_id=? AND read=0`, userID).Scan(&unread); err != nil {
		return
	}
	err = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM assignments WHERE user_id=? AND status='offen'`, userID).Scan(&open)
	return
}

func (s *Store) MarkNotificationsRead(ctx context.Context, userID int64, key string) {
	_, _ = s.DB.ExecContext(ctx, `UPDATE notifications SET read=1 WHERE user_id=? AND message_key=? AND read=0`, userID, key)
}

// ForMe liefert die Mails, die den Benutzer betreffen: offene Zuweisungen und
// Mails mit ungelesenen Erwähnungen/Kommentaren – neueste Aktivität zuerst.
// ForMe: Mails mit Nachrichten und Zuständigkeiten für den Benutzer. allow
// begrenzt auf Ordner, die er sehen darf (nil = alle).
func (s *Store) ForMe(ctx context.Context, userID int64, allow func(folderID int64) bool) ([]*Message, map[string]*Notification, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT n.message_key, n.kind, COALESCE(u.display_name,''), n.text, n.created_at, n.read FROM notifications n
		LEFT JOIN users u ON u.id=n.from_user
		WHERE n.user_id=? AND (n.read=0 OR n.created_at > strftime('%s','now') - 14*86400)
		ORDER BY n.created_at DESC LIMIT 300`, userID)
	if err != nil {
		return nil, nil, err
	}
	latest := map[string]*Notification{}
	var order []string
	for rows.Next() {
		n := &Notification{}
		if err := rows.Scan(&n.Key, &n.Kind, &n.From, &n.Text, &n.CreatedAt, &n.Read); err != nil {
			rows.Close()
			return nil, nil, err
		}
		n.Text = s.open(n.Text)
		if _, ok := latest[n.Key]; !ok {
			latest[n.Key] = n
			order = append(order, n.Key)
		} else if !n.Read {
			latest[n.Key].Read = false
		}
	}
	rows.Close()
	rows, err = s.DB.QueryContext(ctx, `SELECT message_key FROM assignments WHERE user_id=? AND status='offen' ORDER BY updated_at DESC`, userID)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return nil, nil, err
		}
		if _, ok := latest[k]; !ok {
			latest[k] = &Notification{Kind: "assign", Read: true}
			order = append(order, k)
		}
	}
	rows.Close()

	out := []*Message{}
	for _, k := range order {
		m, err := s.MessageByKeyIn(ctx, k, allow)
		if err == nil {
			out = append(out, m)
		}
	}
	if err := s.enrich(ctx, out); err != nil {
		return nil, nil, err
	}
	return out, latest, nil
}

// MessageByKey findet die Mail zu einem Schlüssel. Liegt dieselbe Mail in
// mehreren Ordnern (z. B. Posteingang und Gesendet), wird die neueste genommen.
// MessageByKeyIn: neueste Kopie der Mail in einem erlaubten Ordner (allow nil = alle).
func (s *Store) MessageByKeyIn(ctx context.Context, key string, allow func(folderID int64) bool) (*Message, error) {
	if allow == nil || strings.HasPrefix(key, "uid:") {
		m, err := s.MessageByKey(ctx, key)
		if err == nil && allow != nil && !allow(m.FolderID) {
			return nil, ErrNotFound
		}
		return m, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+msgCols+` FROM messages m WHERE m.message_id=? ORDER BY m.id DESC LIMIT 50`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := s.scanMessage(rows)
		if err != nil {
			return nil, err
		}
		if allow(m.FolderID) {
			return m, nil
		}
	}
	return nil, ErrNotFound
}

func (s *Store) MessageByKey(ctx context.Context, key string) (*Message, error) {
	if rest, ok := strings.CutPrefix(key, "uid:"); ok {
		f, u, _ := strings.Cut(rest, ":")
		fid, _ := strconv.ParseInt(f, 10, 64)
		uid, _ := strconv.ParseInt(u, 10, 64)
		return s.scanMessage(s.DB.QueryRowContext(ctx, `SELECT `+msgCols+` FROM messages m WHERE m.folder_id=? AND m.uid=?`, fid, uid))
	}
	return s.scanMessage(s.DB.QueryRowContext(ctx, `SELECT `+msgCols+` FROM messages m WHERE m.message_id=? ORDER BY m.id DESC LIMIT 1`, key))
}

// --- Sichere Absender -----------------------------------------------------------------

type SafeSender struct {
	ID        int64  `json:"id"`
	Pattern   string `json:"pattern"`
	AddedBy   string `json:"addedBy"`
	CreatedAt int64  `json:"createdAt"`
}

func (s *Store) SafeSenders(ctx context.Context) ([]*SafeSender, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT s.id, s.pattern, COALESCE(u.display_name,''), s.created_at FROM safe_senders s
		LEFT JOIN users u ON u.id=s.added_by ORDER BY s.pattern`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SafeSender{}
	for rows.Next() {
		x := &SafeSender{}
		if err := rows.Scan(&x.ID, &x.Pattern, &x.AddedBy, &x.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) AddSafeSender(ctx context.Context, pattern string, by int64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO safe_senders(pattern,added_by,created_at) VALUES(?,?,?) ON CONFLICT(pattern) DO NOTHING`,
		strings.ToLower(pattern), nullID(by), now())
	return err
}

func (s *Store) DeleteSafeSender(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM safe_senders WHERE id=?`, id)
	return err
}

// SafeSenderSet: alle Einträge der Liste (für viele Prüfungen am Stück, z. B. beim Abruf).
func (s *Store) SafeSenderSet(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	rows, err := s.DB.QueryContext(ctx, `SELECT pattern FROM safe_senders`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if rows.Scan(&p) == nil {
			out[p] = true
		}
	}
	return out
}

// SafeIn prüft eine Adresse gegen eine mit SafeSenderSet geladene Liste.
func SafeIn(set map[string]bool, addr string) bool {
	addr = strings.ToLower(strings.TrimSpace(addr))
	at := strings.LastIndexByte(addr, '@')
	return at >= 0 && (set[addr] || set[addr[at:]])
}

// ClearSpam setzt die Spam-Einschätzung aller Mails eines sicheren Absenders
// (Adresse oder @domain) zurück – nicht bei Phishing-Verdacht (phish >= maxPhish).
func (s *Store) ClearSpam(ctx context.Context, pattern string, maxPhish int) (int64, error) {
	pattern = strings.ToLower(pattern)
	match := `lower(from_addr) = ?2`
	if strings.HasPrefix(pattern, "@") {
		match = `substr(lower(from_addr), -length(?2)) = ?2` // endet auf @domain (ohne LIKE-Platzhalter)
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE messages SET spam=0 WHERE spam>0 AND phish<?1 AND `+match, maxPhish, pattern)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// IsSafeSender prüft Adresse und Domain gegen die Liste.
func (s *Store) IsSafeSender(ctx context.Context, addr string) bool {
	addr = strings.ToLower(strings.TrimSpace(addr))
	at := strings.LastIndexByte(addr, '@')
	if at < 0 {
		return false
	}
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM safe_senders WHERE pattern=? OR pattern=?`, addr, addr[at:]).Scan(&n)
	return n > 0
}
