package store

import (
	"context"
	"strings"
	"time"
	"unicode"
)

// Query ist eine zerlegte Suchanfrage.
//
// Unterstützte Syntax (deutsch und englisch):
//
//	rechnung booking            alle Wörter (Wortanfang genügt: "rech" findet "Rechnung")
//	"genau dieser satz"         Phrase
//	-newsletter                 Wort ausschließen
//	von:booking.com  from:      Absender
//	an:max@...       to:        Empfänger (An/CC)
//	betreff:angebot  subject:   nur im Betreff
//	anhang:pdf       attachment: Dateiname eines Anhangs
//	hat:anhang       has:attachment
//	ist:ungelesen    is:unread  / ist:markiert is:flagged
//	nach:2024-01-31  after:     Datum ab (einschließlich)
//	vor:2024-12-31   before:    Datum bis (ausschließlich)
//	prio:dringend    prio:hoch (= hoch oder dringend), prio:niedrig
type Query struct {
	FTS        string // fertiger FTS5-MATCH-Ausdruck ("" = kein Volltext)
	After      int64
	Before     int64
	HasAttach  bool
	Unread     bool
	Flagged    bool
	PrioMax    int // 1 = nur dringend, 2 = hoch oder dringend
	PrioLow    bool
	FolderID   int64 // 0 = alle Ordner
	AccountIDs []int64
}

var fieldAliases = map[string]string{
	"von": "sender", "from": "sender",
	"an": "recipients", "to": "recipients", "cc": "recipients",
	"betreff": "subject", "subject": "subject",
	"anhang": "attachments", "attachment": "attachments", "datei": "attachments",
	"text": "body", "body": "body",
}

// tokenize zerlegt die Eingabe in Wörter; Anführungszeichen bilden Phrasen.
func tokenize(in string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range in {
		switch {
		case r == '"':
			cur.WriteRune(r)
			inQuote = !inQuote
		case unicode.IsSpace(r) && !inQuote:
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// ftsString macht einen Benutzertext sicher für FTS5: Er wird immer als
// String in Anführungszeichen übergeben, so dass Operatoren/Syntax des
// Benutzers nie als FTS-Befehl interpretiert werden.
func ftsString(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// hasSearchable prüft, ob ein Term überhaupt Buchstaben/Ziffern enthält
// (sonst ergibt er für FTS5 einen leeren und damit ungültigen Ausdruck).
func hasSearchable(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func parseDate(s string) (int64, bool) {
	for _, layout := range []string{"2006-01-02", "02.01.2006", "2.1.2006", "2006"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.Unix(), true
		}
	}
	return 0, false
}

func ParseQuery(in string) Query {
	var q Query
	var pos, neg []string
	for _, tok := range tokenize(in) {
		negate := false
		if strings.HasPrefix(tok, "-") && len(tok) > 1 {
			negate = true
			tok = tok[1:]
		}
		field := ""
		if i := strings.IndexByte(tok, ':'); i > 0 && !strings.HasPrefix(tok, `"`) {
			key := strings.ToLower(tok[:i])
			val := tok[i+1:]
			switch key {
			case "hat", "has":
				if v := strings.ToLower(val); v == "anhang" || v == "attachment" {
					q.HasAttach = true
					continue
				}
			case "ist", "is":
				switch strings.ToLower(val) {
				case "ungelesen", "unread":
					q.Unread = true
					continue
				case "markiert", "flagged", "wichtig":
					q.Flagged = true
					continue
				}
			case "prio", "priorität", "priority":
				switch strings.ToLower(val) {
				case "dringend", "urgent", "1":
					q.PrioMax = 1
					continue
				case "hoch", "high", "2":
					q.PrioMax = 2
					continue
				case "niedrig", "low", "4":
					q.PrioLow = true
					continue
				}
			case "nach", "after", "ab", "seit":
				if t, ok := parseDate(val); ok {
					q.After = t
					continue
				}
			case "vor", "before", "bis":
				if t, ok := parseDate(val); ok {
					q.Before = t
					continue
				}
			}
			if f, ok := fieldAliases[key]; ok {
				field = f
				tok = val
			}
		}
		phrase := false
		if strings.HasPrefix(tok, `"`) {
			phrase = true
			tok = strings.Trim(tok, `"`)
		}
		if !hasSearchable(tok) {
			continue
		}
		expr := ftsString(tok)
		if !phrase {
			expr += "*" // Präfixsuche: "rechn" findet "Rechnungen"
		}
		if field != "" {
			expr = field + ":" + expr
		}
		if negate {
			neg = append(neg, expr)
		} else {
			pos = append(pos, expr)
		}
	}
	if len(pos) > 0 {
		q.FTS = strings.Join(pos, " AND ")
		for _, n := range neg {
			q.FTS += " NOT " + n
		}
	}
	return q
}

// Search führt die Suche aus. Sortiert nach Datum (neueste zuerst).
func (s *Store) Search(ctx context.Context, q Query, beforeDate, beforeID int64, limit int) ([]*Message, error) {
	var sb strings.Builder
	var args []any
	sb.WriteString(`SELECT ` + msgCols + ` FROM messages m JOIN folders f ON f.id=m.folder_id`)
	if q.FTS != "" {
		sb.WriteString(` JOIN messages_fts ON messages_fts.rowid=m.id WHERE messages_fts MATCH ?`)
		args = append(args, q.FTS)
	} else {
		sb.WriteString(` WHERE 1=1`)
	}
	if q.FolderID > 0 {
		sb.WriteString(` AND m.folder_id=?`)
		args = append(args, q.FolderID)
	}
	if len(q.AccountIDs) > 0 {
		sb.WriteString(` AND f.account_id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(q.AccountIDs)), ",") + `)`)
		for _, id := range q.AccountIDs {
			args = append(args, id)
		}
	}
	if q.After > 0 {
		sb.WriteString(` AND m.date >= ?`)
		args = append(args, q.After)
	}
	if q.Before > 0 {
		sb.WriteString(` AND m.date < ?`)
		args = append(args, q.Before)
	}
	if q.HasAttach {
		sb.WriteString(` AND m.has_attach=1`)
	}
	if q.Unread {
		sb.WriteString(` AND m.seen=0`)
	}
	if q.Flagged {
		sb.WriteString(` AND m.flagged=1`)
	}
	if q.PrioMax > 0 {
		sb.WriteString(` AND m.message_id IN (SELECT message_key FROM priorities WHERE level <= ?)`)
		args = append(args, q.PrioMax)
	}
	if q.PrioLow {
		sb.WriteString(` AND m.message_id IN (SELECT message_key FROM priorities WHERE level = 4)`)
	}
	if beforeID > 0 {
		sb.WriteString(` AND (m.date < ? OR (m.date = ? AND m.id < ?))`)
		args = append(args, beforeDate, beforeDate, beforeID)
	}
	sb.WriteString(` ORDER BY m.date DESC, m.id DESC LIMIT ?`)
	args = append(args, limit)
	return s.queryMessages(ctx, sb.String(), args...)
}

// IsEmpty: Anfrage ohne jeden Filter.
func (q Query) IsEmpty() bool {
	return q.FTS == "" && q.After == 0 && q.Before == 0 && !q.HasAttach && !q.Unread && !q.Flagged && q.PrioMax == 0 && !q.PrioLow
}
