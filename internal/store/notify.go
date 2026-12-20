package store

import (
	"context"
	"strings"
)

// NewMail ist eine neue, ungelesene Mail im Posteingang – für Browser-Benachrichtigungen.
type NewMail struct {
	ID        int64  `json:"id"`
	AccountID int64  `json:"accountId"`
	FolderID  int64  `json:"folderId"`
	FromName  string `json:"fromName"`
	FromAddr  string `json:"fromAddr"`
	Subject   string `json:"subject"`
	Received  int64  `json:"received"`
}

// LastMessageID ist der Startpunkt für Benachrichtigungen (alles davor gilt als bekannt).
func (s *Store) LastMessageID(ctx context.Context) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM messages`).Scan(&id)
	return id, err
}

// NewInboxMail liefert ungelesene Mails im Posteingang der angegebenen Postfächer, die
// nach afterID (bis einschließlich upToID) abgelegt wurden und frühestens zum Zeitpunkt since eingegangen sind –
// ohne Mails mit Spam-/Phishing-Verdacht ab maxRisk und ohne eigene Mails.
func (s *Store) NewInboxMail(ctx context.Context, accounts []int64, afterID, upToID, since int64, maxRisk, limit int) ([]*NewMail, error) {
	out := []*NewMail{}
	if len(accounts) == 0 {
		return out, nil
	}
	args := []any{afterID, upToID, since, maxRisk, maxRisk}
	ph := make([]string, len(accounts))
	for i, id := range accounts {
		ph[i] = "?"
		args = append(args, id)
	}
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, `SELECT m.id, f.account_id, m.folder_id, m.from_name, m.from_addr, m.subject, m.received
		FROM messages m JOIN folders f ON f.id=m.folder_id JOIN accounts a ON a.id=f.account_id
		WHERE m.id>? AND m.id<=? AND m.received>=? AND m.seen=0 AND upper(f.name)='INBOX' AND m.phish<? AND m.spam<?
		AND lower(m.from_addr)<>lower(a.email) AND f.account_id IN (`+strings.Join(ph, ",")+`)
		ORDER BY m.id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		n := &NewMail{}
		if err := rows.Scan(&n.ID, &n.AccountID, &n.FolderID, &n.FromName, &n.FromAddr, &n.Subject, &n.Received); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
