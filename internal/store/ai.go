package store

// Daten des KI-Assistenten: Hotel-Infos (vom Haus gepflegte Fakten),
// Antwortvorschläge und die eingelesene Webseite.
//
// Antwortvorschläge und die Einordnung enthalten Inhalte aus Gästemails und
// werden deshalb wie Notizen verschlüsselt gespeichert. Hotel-Infos und
// Webseite sind ohnehin öffentlich bzw. für alle Mitarbeiter bestimmt.

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
)

// --- Hotel-Infos ---------------------------------------------------------------

type Fact struct {
	ID        int64  `json:"id"`
	Category  string `json:"category"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	UpdatedAt int64  `json:"updatedAt"`
	UpdatedBy string `json:"updatedBy"`
}

func (s *Store) Facts(ctx context.Context) ([]Fact, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT f.id,f.category,f.title,f.content,f.updated_at,COALESCE(u.display_name,'')
		FROM hotel_facts f LEFT JOIN users u ON u.id=f.updated_by ORDER BY f.category COLLATE NOCASE, f.title COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Fact{}
	for rows.Next() {
		var f Fact
		if err := rows.Scan(&f.ID, &f.Category, &f.Title, &f.Content, &f.UpdatedAt, &f.UpdatedBy); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SaveFact legt eine Hotel-Info an (ID 0) oder ändert sie.
func (s *Store) SaveFact(ctx context.Context, f *Fact, userID int64) (int64, error) {
	if f.ID == 0 {
		res, err := s.DB.ExecContext(ctx, `INSERT INTO hotel_facts(category,title,content,updated_at,updated_by) VALUES(?,?,?,?,?)`,
			f.Category, f.Title, f.Content, now(), nullID(userID))
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE hotel_facts SET category=?,title=?,content=?,updated_at=?,updated_by=? WHERE id=?`,
		f.Category, f.Title, f.Content, now(), nullID(userID), f.ID)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	return f.ID, nil
}

func (s *Store) DeleteFact(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM hotel_facts WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Antwortvorschläge ----------------------------------------------------------

const (
	AIWaiting = "wartet"
	AIWorking = "arbeitet"
	AIDone    = "fertig"
	AISkipped = "uebersprungen"
	AIFailed  = "fehler"
)

type AIDraft struct {
	AccountID  int64  `json:"-"`
	Key        string `json:"-"`
	MessageRef int64  `json:"-"`
	Status     string `json:"status"`
	Manual     bool   `json:"manual"`
	Category   string `json:"category"`
	Info       string `json:"-"` // JSON der Einordnung
	Draft      string `json:"draft"`
	Note       string `json:"note"`
	Model      string `json:"model"`
	Seconds    int    `json:"seconds"`
	CreatedAt  int64  `json:"createdAt"`
	UpdatedAt  int64  `json:"updatedAt"`
}

const aiCols = `account_id,message_key,message_ref,status,manual,category,COALESCE(info,''),COALESCE(draft,''),note,model,seconds,created_at,updated_at`

func (s *Store) scanAI(row interface{ Scan(...any) error }) (*AIDraft, error) {
	d := &AIDraft{}
	err := row.Scan(&d.AccountID, &d.Key, &d.MessageRef, &d.Status, &d.Manual, &d.Category, &d.Info, &d.Draft, &d.Note,
		&d.Model, &d.Seconds, &d.CreatedAt, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.Info, d.Draft = s.open(d.Info), s.open(d.Draft)
	return d, nil
}

func (s *Store) AIDraft(ctx context.Context, accountID int64, key string) (*AIDraft, error) {
	return s.scanAI(s.DB.QueryRowContext(ctx, `SELECT `+aiCols+` FROM ai_drafts WHERE account_id=? AND message_key=?`, accountID, key))
}

// SaveAIDraft speichert den Stand eines Vorschlags (legt ihn bei Bedarf an).
func (s *Store) SaveAIDraft(ctx context.Context, d *AIDraft) error {
	t := now()
	if d.CreatedAt == 0 {
		d.CreatedAt = t
	}
	d.UpdatedAt = t
	_, err := s.DB.ExecContext(ctx, `INSERT INTO ai_drafts(account_id,message_key,message_ref,status,manual,category,info,draft,note,model,seconds,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(account_id,message_key) DO UPDATE SET message_ref=excluded.message_ref, status=excluded.status, manual=excluded.manual,
		category=excluded.category, info=excluded.info, draft=excluded.draft, note=excluded.note, model=excluded.model,
		seconds=excluded.seconds, updated_at=excluded.updated_at`,
		d.AccountID, d.Key, d.MessageRef, d.Status, d.Manual, d.Category, s.seal(d.Info), s.seal(d.Draft), d.Note, d.Model,
		d.Seconds, d.CreatedAt, d.UpdatedAt)
	return err
}

// RequestAIDraft stellt eine Mail (von Hand) in die Warteschlange – auch, wenn
// es schon einen Vorschlag gibt („neu erstellen“). Läuft gerade einer, bleibt es dabei.
func (s *Store) RequestAIDraft(ctx context.Context, accountID int64, key string, ref int64) error {
	t := now()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO ai_drafts(account_id,message_key,message_ref,status,manual,created_at,updated_at)
		VALUES(?,?,?,'wartet',1,?,?)
		ON CONFLICT(account_id,message_key) DO UPDATE SET message_ref=excluded.message_ref, status='wartet', manual=1,
		note='', created_at=excluded.created_at, updated_at=excluded.updated_at WHERE ai_drafts.status<>'arbeitet'`,
		accountID, key, ref, t, t)
	return err
}

// AIQueuePosition: Platz in der Warteschlange (1 = als Nächstes), 0 = nicht wartend.
func (s *Store) AIQueuePosition(ctx context.Context, accountID int64, key string) int {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM ai_drafts q, ai_drafts d
		WHERE d.account_id=? AND d.message_key=? AND d.status='wartet' AND q.status IN ('wartet','arbeitet')
		AND (q.status='arbeitet' OR q.manual>d.manual OR (q.manual=d.manual AND q.created_at<=d.created_at))`,
		accountID, key).Scan(&n)
	if err != nil {
		return 0
	}
	return n
}

// AIJob ist die nächste Mail, für die ein Vorschlag erstellt werden soll.
type AIJob struct {
	AccountID int64
	Key       string
	MessageID int64 // messages.id
	Manual    bool
}

// NextAIJob: zuerst von Hand angeforderte, dann neue Mails im Posteingang der
// Firmenpostfächer (nicht älter als since, bereits im Archiv, unverdächtig).
// Mit auto=false nur die von Hand angeforderten.
func (s *Store) NextAIJob(ctx context.Context, auto bool, since int64, maxRisk int) (*AIJob, error) {
	j := &AIJob{Manual: true}
	err := s.DB.QueryRowContext(ctx, `SELECT account_id,message_key,message_ref FROM ai_drafts WHERE status='wartet'
		ORDER BY manual DESC, created_at LIMIT 1`).Scan(&j.AccountID, &j.Key, &j.MessageID)
	if err == nil {
		return j, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if !auto {
		return nil, ErrNotFound
	}
	j = &AIJob{}
	err = s.DB.QueryRowContext(ctx, `SELECT f.account_id, m.message_id, m.id FROM messages m
		JOIN folders f ON f.id=m.folder_id JOIN accounts a ON a.id=f.account_id
		WHERE a.owner_id IS NULL AND upper(f.name)='INBOX' AND m.received>=? AND m.archive_id<>0 AND m.message_id<>''
		AND m.phish<? AND m.spam<? AND lower(m.from_addr)<>lower(a.email)
		AND NOT EXISTS (SELECT 1 FROM ai_drafts d WHERE d.account_id=f.account_id AND d.message_key=m.message_id)
		ORDER BY m.received DESC LIMIT 1`, since, maxRisk, maxRisk).Scan(&j.AccountID, &j.Key, &j.MessageID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

// ResetAIWorking: nach einem Neustart unterbrochene Aufträge erneut einreihen
// bzw. (automatische) wieder freigeben.
func (s *Store) ResetAIWorking(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, `UPDATE ai_drafts SET status='wartet' WHERE status='arbeitet' AND manual=1`); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM ai_drafts WHERE status='arbeitet' AND manual=0`)
	return err
}

// DeleteAIDraft entfernt einen Eintrag (z. B. automatische Aufträge, wenn
// Ollama nicht erreichbar war – sie kommen später wieder dran).
func (s *Store) DeleteAIDraft(ctx context.Context, accountID int64, key string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM ai_drafts WHERE account_id=? AND message_key=?`, accountID, key)
	return err
}

// AIStats: Anzahl der Vorschläge nach Status (für die Einstellungen).
func (s *Store) AIStats(ctx context.Context) (map[string]int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT status, count(*) FROM ai_drafts GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, err
		}
		out[st] = n
	}
	return out, rows.Err()
}

// --- Webseite ---------------------------------------------------------------------

type SitePage struct {
	URL    string
	Title  string
	Chunks []string
}

type SiteSnippet struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

// ReplaceSite ersetzt die eingelesene Webseite vollständig.
func (s *Store) ReplaceSite(ctx context.Context, pages []SitePage) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`DELETE FROM site_chunks`, `DELETE FROM site_pages`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	t := now()
	for _, p := range pages {
		res, err := tx.ExecContext(ctx, `INSERT INTO site_pages(url,title,fetched_at) VALUES(?,?,?) ON CONFLICT(url) DO NOTHING`, p.URL, p.Title, t)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		for _, c := range p.Chunks {
			if _, err := tx.ExecContext(ctx, `INSERT INTO site_chunks(page_id,title,body) VALUES(?,?,?)`, id, p.Title, c); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// SiteStats: Seiten, Abschnitte und Zeitpunkt des letzten Einlesens.
func (s *Store) SiteStats(ctx context.Context) (pages, chunks int, fetched int64) {
	_ = s.DB.QueryRowContext(ctx, `SELECT count(*), COALESCE(max(fetched_at),0) FROM site_pages`).Scan(&pages, &fetched)
	_ = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM site_chunks`).Scan(&chunks)
	return
}

// SitePages: eingelesene Adressen (für die Einstellungen).
func (s *Store) SitePages(ctx context.Context, limit int) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT url FROM site_pages ORDER BY url LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SearchSite sucht die passendsten Abschnitte zu den Suchbegriffen.
func (s *Store) SearchSite(ctx context.Context, terms []string, limit int) ([]SiteSnippet, error) {
	var parts []string
	for _, t := range terms {
		t = strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, t)
		if len([]rune(t)) >= 3 {
			parts = append(parts, `"`+t+`"*`)
		}
		if len(parts) >= 30 {
			break
		}
	}
	if len(parts) == 0 {
		return nil, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT p.url, c.title, c.body FROM site_chunks c JOIN site_pages p ON p.id=c.page_id
		WHERE site_chunks MATCH ? ORDER BY bm25(site_chunks, 0.0, 2.0, 1.0) LIMIT ?`, strings.Join(parts, " OR "), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SiteSnippet
	for rows.Next() {
		var sn SiteSnippet
		if err := rows.Scan(&sn.URL, &sn.Title, &sn.Text); err != nil {
			return nil, err
		}
		out = append(out, sn)
	}
	return out, rows.Err()
}
