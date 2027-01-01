package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// AutoReply ist eine automatische Antwort eines Postfachs (z. B. Urlaub, Feierabend).
type AutoReply struct {
	ID           int64  `json:"id"`
	AccountID    int64  `json:"accountId"`
	Name         string `json:"name"`
	Enabled      bool   `json:"enabled"`
	Start        string `json:"start"`    // "2027-07-01T00:00" (Ortszeit tz), "" = ab sofort
	End          string `json:"end"`      // "" = ohne Ende
	Weekdays     int    `json:"weekdays"` // Bit 0 = Sonntag … Bit 6 = Samstag; 0 = jeden Tag
	TimeFrom     string `json:"timeFrom"` // "18:00", "" = ganzer Tag
	TimeTo       string `json:"timeTo"`
	TZ           string `json:"tz"`
	Subject      string `json:"subject"`
	Body         string `json:"body"`         // Klartext (aus bodyHtml abgeleitet)
	BodyHTML     string `json:"bodyHtml"`     // formatierter Text aus dem Editor ("" = nur Klartext)
	IntervalDays int    `json:"intervalDays"` // je Absender höchstens einmal in so vielen Tagen
	UpdatedBy    string `json:"updatedBy"`
	UpdatedAt    int64  `json:"updatedAt"`
	Sent         int    `json:"sent"` // bisher beantwortete Absender
}

const autoReplyCols = `a.id,a.account_id,a.name,a.enabled,a.start_at,a.end_at,a.weekdays,a.time_from,a.time_to,a.tz,a.subject,a.body,a.body_html,a.interval_days,
	COALESCE(u.display_name,''),a.updated_at,(SELECT count(*) FROM autoreply_log l WHERE l.reply_id=a.id)`

func scanAutoReply(sc interface{ Scan(...any) error }) (*AutoReply, error) {
	a := &AutoReply{}
	err := sc.Scan(&a.ID, &a.AccountID, &a.Name, &a.Enabled, &a.Start, &a.End, &a.Weekdays, &a.TimeFrom, &a.TimeTo, &a.TZ,
		&a.Subject, &a.Body, &a.BodyHTML, &a.IntervalDays, &a.UpdatedBy, &a.UpdatedAt, &a.Sent)
	return a, err
}

// AutoReplies liefert die automatischen Antworten eines Postfachs (0 = alle).
func (s *Store) AutoReplies(ctx context.Context, accountID int64) ([]*AutoReply, error) {
	q := `SELECT ` + autoReplyCols + ` FROM autoreplies a LEFT JOIN users u ON u.id=a.updated_by`
	var args []any
	if accountID != 0 {
		q += ` WHERE a.account_id=?`
		args = append(args, accountID)
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY a.account_id, a.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AutoReply{}
	for rows.Next() {
		a, err := scanAutoReply(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) AutoReply(ctx context.Context, id int64) (*AutoReply, error) {
	a, err := scanAutoReply(s.DB.QueryRowContext(ctx, `SELECT `+autoReplyCols+` FROM autoreplies a LEFT JOIN users u ON u.id=a.updated_by WHERE a.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

// SaveAutoReply legt an (ID 0) oder ändert. Bei geändertem Zeitraum oder Text
// beginnt die Zählung „einmal je Absender“ von vorn.
func (s *Store) SaveAutoReply(ctx context.Context, a *AutoReply, by int64) error {
	now := time.Now().Unix()
	if a.ID == 0 {
		res, err := s.DB.ExecContext(ctx, `INSERT INTO autoreplies(account_id,name,enabled,start_at,end_at,weekdays,time_from,time_to,tz,subject,body,body_html,interval_days,updated_by,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, a.AccountID, a.Name, a.Enabled, a.Start, a.End, a.Weekdays, a.TimeFrom, a.TimeTo, a.TZ,
			a.Subject, a.Body, a.BodyHTML, a.IntervalDays, by, now)
		if err != nil {
			return err
		}
		a.ID, _ = res.LastInsertId()
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var oldStart, oldEnd, oldBody, oldHTML string
	var oldEnabled bool
	if err := tx.QueryRowContext(ctx, `SELECT start_at,end_at,body,body_html,enabled FROM autoreplies WHERE id=? AND account_id=?`, a.ID, a.AccountID).
		Scan(&oldStart, &oldEnd, &oldBody, &oldHTML, &oldEnabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE autoreplies SET name=?,enabled=?,start_at=?,end_at=?,weekdays=?,time_from=?,time_to=?,tz=?,subject=?,body=?,body_html=?,interval_days=?,updated_by=?,updated_at=?
		WHERE id=?`, a.Name, a.Enabled, a.Start, a.End, a.Weekdays, a.TimeFrom, a.TimeTo, a.TZ, a.Subject, a.Body, a.BodyHTML, a.IntervalDays, by, now, a.ID); err != nil {
		return err
	}
	if oldStart != a.Start || oldEnd != a.End || oldBody != a.Body || oldHTML != a.BodyHTML || (!oldEnabled && a.Enabled) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM autoreply_log WHERE reply_id=?`, a.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteAutoReply(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM autoreplies WHERE id=?`, id)
	return err
}

// AutoReplySentSince: wurde dieser Absender seit t schon automatisch beantwortet?
func (s *Store) AutoReplySentSince(ctx context.Context, replyID int64, addr string, t int64) bool {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM autoreply_log WHERE reply_id=? AND addr=? AND sent_at>=?`, replyID, addr, t).Scan(&n)
	return n > 0
}

// AutoRepliesSentSince zählt die automatischen Antworten eines Postfachs seit t (Obergrenze je Stunde).
func (s *Store) AutoRepliesSentSince(ctx context.Context, accountID, t int64) int {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM autoreply_log l JOIN autoreplies a ON a.id=l.reply_id WHERE a.account_id=? AND l.sent_at>=?`, accountID, t).Scan(&n)
	return n
}

func (s *Store) LogAutoReply(ctx context.Context, replyID int64, addr string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO autoreply_log(reply_id,addr,sent_at) VALUES(?,?,?)
		ON CONFLICT(reply_id,addr) DO UPDATE SET sent_at=excluded.sent_at`, replyID, addr, time.Now().Unix())
	return err
}
