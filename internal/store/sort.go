package store

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"strings"
	"unicode"

	"modernc.org/sqlite"
)

// Sortierung der Nachrichtenliste.
//
// Geblättert wird mit einem "Cursor" (die Sortierwerte der letzten Zeile)
// statt mit OFFSET: Seite 50 ist damit so schnell wie Seite 1. Spalten und
// Richtungen entsprechen genau den Indizes aus Migration 7, damit SQLite
// nicht sortieren muss.

type Sort struct {
	Key string // eingang | prio | absender | empfaenger; leer = eingang
	Asc bool   // false = absteigend; Sort{} heißt "neueste zuerst"
}

type sortCol struct {
	expr string
	rev  bool // läuft entgegen der Hauptrichtung (z. B. Name A–Z, darin neueste zuerst)
}

type sortSpec struct {
	cols []sortCol
	asc  bool // Standardrichtung
}

// prioExpr: 1 dringend, 2 hoch, 3 normal (keine Zeile), 4 niedrig.
const prioExpr = `COALESCE((SELECT p.level FROM priorities p WHERE p.message_key=m.message_id AND m.message_id<>''),3)`

var sortSpecs = map[string]sortSpec{
	"eingang":    {[]sortCol{{"m.received", false}, {"m.id", false}}, false},
	"prio":       {[]sortCol{{prioExpr, false}, {"m.received", true}, {"m.id", true}}, true},
	"absender":   {[]sortCol{{"m.sort_from", false}, {"m.received", true}, {"m.id", true}}, true},
	"empfaenger": {[]sortCol{{"m.sort_to", false}, {"m.received", true}, {"m.id", true}}, true},
}

// ParseSort liest Sortierschlüssel und Richtung ("auf"/"ab"); Unbekanntes
// fällt auf "Eingang, neueste zuerst" zurück.
func ParseSort(key, dir string) Sort {
	spec, ok := sortSpecs[key]
	if !ok {
		key, spec = "eingang", sortSpecs["eingang"]
	}
	so := Sort{Key: key, Asc: spec.asc}
	switch dir {
	case "auf":
		so.Asc = true
	case "ab":
		so.Asc = false
	}
	return so
}

func (so Sort) spec() sortSpec {
	if sp, ok := sortSpecs[so.Key]; ok {
		return sp
	}
	return sortSpecs["eingang"]
}

// selectCols: Sortierwerte als Zusatzspalten, damit der Cursor exakt das
// enthält, was SQLite vergleicht.
func (so Sort) selectCols() string {
	var b strings.Builder
	for _, c := range so.spec().cols {
		b.WriteString(", " + c.expr)
	}
	return b.String()
}

// after liefert die WHERE-Bedingung "nach dem Cursor" samt Parametern:
// (a > ?) OR (a = ? AND b < ?) OR (a = ? AND b = ? AND c < ?) …
func (so Sort) after(cursor string) (string, []any) {
	cols := so.spec().cols
	vals := decodeCursor(cursor, len(cols))
	if vals == nil {
		return "", nil
	}
	var ors []string
	var args []any
	for i, c := range cols {
		var ands []string
		for j := 0; j < i; j++ {
			ands = append(ands, cols[j].expr+" = ?")
			args = append(args, vals[j])
		}
		op := "<"
		if so.Asc != c.rev {
			op = ">"
		}
		ands = append(ands, c.expr+" "+op+" ?")
		args = append(args, vals[i])
		ors = append(ors, "("+strings.Join(ands, " AND ")+")")
	}
	return " AND (" + strings.Join(ors, " OR ") + ")", args
}

func (so Sort) orderBy() string {
	cols := so.spec().cols
	parts := make([]string, len(cols))
	for i, c := range cols {
		dir := " DESC"
		if so.Asc != c.rev {
			dir = " ASC"
		}
		parts[i] = c.expr + dir
	}
	return " ORDER BY " + strings.Join(parts, ", ")
}

func encodeCursor(vals []any) string {
	b, err := json.Marshal(vals)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeCursor nimmt nur Zahlen und Texte an; alles andere ergibt "von vorn".
// Die Werte landen ausschließlich als SQL-Parameter in der Abfrage.
func decodeCursor(c string, n int) []any {
	if c == "" || len(c) > 2048 {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var raw []any
	if dec.Decode(&raw) != nil || len(raw) != n {
		return nil
	}
	out := make([]any, n)
	for i, v := range raw {
		switch x := v.(type) {
		case json.Number:
			iv, err := x.Int64()
			if err != nil {
				return nil
			}
			out[i] = iv
		case string:
			out[i] = x
		default:
			return nil
		}
	}
	return out
}

// queryPage führt eine sortierte Abfrage aus und liefert den Cursor für die
// nächste Seite (leer, wenn es keine weitere gibt).
func (s *Store) queryPage(ctx context.Context, so Sort, q string, limit int, args ...any) ([]*Message, string, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	n := len(so.spec().cols)
	out := []*Message{}
	var last []any
	for rows.Next() {
		ext := make([]any, n)
		ptr := make([]any, n)
		for i := range ext {
			ptr[i] = &ext[i]
		}
		m, err := s.scanMessage(extraScanner{rows, ptr})
		if err != nil {
			return nil, "", err
		}
		out = append(out, m)
		last = ext
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	rows.Close()
	next := ""
	if len(out) == limit && last != nil {
		for i, v := range last {
			if b, ok := v.([]byte); ok {
				last[i] = string(b)
			}
		}
		next = encodeCursor(last)
	}
	return out, next, s.enrich(ctx, out)
}

type extraScanner struct {
	sc    interface{ Scan(...any) error }
	extra []any
}

func (e extraScanner) Scan(dest ...any) error {
	return e.sc.Scan(append(dest, e.extra...)...)
}

// --- Sortierschlüssel für Namen ---------------------------------------------

var foldRepl = strings.NewReplacer(
	"ä", "a", "ö", "o", "ü", "u", "ß", "ss",
	"á", "a", "à", "a", "â", "a", "å", "a", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ó", "o", "ò", "o", "ô", "o", "ø", "o",
	"ú", "u", "ù", "u", "û", "u", "ç", "c", "ñ", "n", "\"", "",
)

// SortKey macht aus einem Namen einen Sortierschlüssel: klein, ohne Umlaute
// und Akzente, ohne führende Anführungszeichen. "Ärger" steht damit bei A,
// nicht hinter Z. Leere Werte kommen ans Ende.
func SortKey(s string) string {
	s = strings.TrimLeftFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || r == '"' || r == '\'' || r == '<' || r == '('
	})
	if s == "" {
		return "~"
	}
	return foldRepl.Replace(strings.ToLower(s))
}

func senderKey(name, addr string) string {
	if strings.TrimSpace(name) != "" {
		return SortKey(name)
	}
	return SortKey(addr)
}

func init() {
	// Für die Migration bestehender Mails.
	sqlite.MustRegisterDeterministicScalarFunction("hm_sortkey", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		switch v := args[0].(type) {
		case string:
			return SortKey(v), nil
		case []byte:
			return SortKey(string(v)), nil
		}
		return SortKey(""), nil
	})
}
