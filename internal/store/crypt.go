package store

import (
	"bytes"
	"context"
	"database/sql"
)

// Feldverschlüsselung für besonders vertrauliche Texte: die Vorschau jeder
// Mail (messages.snippet), interne Notizen (comments.body) und deren Auszug in
// Benachrichtigungen (notifications.text).
//
// Verschlüsselt wird mit AES-256-GCM und dem Hauptschlüssel aus master.key
// (bzw. HM_MASTER_KEY). Gespeichert wird ein BLOB: Kennung + Nonce + Geheimtext
// + Prüfwert. So lassen sich ältere Klartext-Einträge eindeutig erkennen und
// beim Start im Hintergrund nachverschlüsseln.
//
// Kosten: AES-GCM ist in der CPU eingebaut (AES-NI/ARMv8). Ein Vorschautext
// braucht ca. 1 µs zum Ver- oder Entschlüsseln – eine Liste mit 100 Mails also
// etwa 0,1 ms. Gesucht wird nie in diesen Feldern (dafür gibt es den Index),
// deshalb geht durch die Verschlüsselung keine Abfrage verloren.

// Cipher ist die Schnittstelle von secret.Box.
type Cipher interface {
	Seal(plain string) []byte
	Open(sealed []byte) (string, error)
}

// encMagic beginnt mit einem NUL-Byte, das in normalem Text nie vorkommt.
var encMagic = []byte("\x00hm1")

// SetCipher schaltet die Verschlüsselung ein. Ohne Schlüssel (nur in Tests
// und Kommandozeilen-Werkzeugen ohne Zugriff auf Notizen) wird Klartext
// geschrieben und verschlüsselte Felder bleiben leer.
func (s *Store) SetCipher(c Cipher) { s.cipher = c }

// seal liefert den zu speichernden Wert.
func (s *Store) seal(plain string) any {
	if s.cipher == nil || plain == "" {
		return plain
	}
	return append(bytes.Clone(encMagic), s.cipher.Seal(plain)...)
}

// open macht seal rückgängig; Klartext aus älteren Versionen wird unverändert geliefert.
func (s *Store) open(stored string) string {
	if !isSealed(stored) {
		return stored
	}
	if s.cipher == nil {
		return ""
	}
	plain, err := s.cipher.Open([]byte(stored[len(encMagic):]))
	if err != nil {
		return "" // falscher Schlüssel: lieber nichts anzeigen als Datenmüll
	}
	return plain
}

func isSealed(v string) bool { return len(v) > len(encMagic) && v[:len(encMagic)] == string(encMagic) }

// encTargets sind die Spalten, die verschlüsselt gespeichert werden.
var encTargets = []struct{ table, col string }{
	{"messages", "snippet"},
	{"comments", "body"},
	{"notifications", "text"},
}

const settingEncrypted = "fields_encrypted_v1"

// EncryptExisting verschlüsselt Klartext aus älteren Versionen nach – in kleinen
// Portionen, damit der Betrieb (Abgleich, Oberfläche) nie lange warten muss.
// Danach wird die Datenbank einmal neu geschrieben (VACUUM), damit der alte
// Klartext nicht in freien Seiten der Datei liegen bleibt. Läuft nur einmal.
func (s *Store) EncryptExisting(ctx context.Context) (n int, err error) {
	if s.cipher == nil || s.Setting(ctx, settingEncrypted) == "1" {
		return 0, nil
	}
	for _, t := range encTargets {
		var last int64
		for {
			if err := ctx.Err(); err != nil {
				return n, err
			}
			done, next, err := s.encryptBatch(ctx, t.table, t.col, last, 500)
			if err != nil {
				return n, err
			}
			n += done
			if next == 0 {
				break
			}
			last = next
		}
	}
	if n > 0 {
		// Alte Klartext-Seiten überschreiben. Kann bei großen Datenbanken einige
		// Sekunden dauern; läuft nur einmal nach dem Update.
		if _, err := s.DB.ExecContext(ctx, `VACUUM`); err != nil {
			return n, err
		}
	}
	return n, s.SetSetting(ctx, settingEncrypted, "1")
}

// encryptBatch verschlüsselt bis zu limit Zeilen mit rowid > after. Liefert die
// letzte bearbeitete rowid (0 = fertig).
func (s *Store) encryptBatch(ctx context.Context, table, col string, after int64, limit int) (int, int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT rowid, `+col+` FROM `+table+` WHERE rowid > ? ORDER BY rowid LIMIT ?`, after, limit)
	if err != nil {
		return 0, 0, err
	}
	type plain struct {
		id  int64
		val string
	}
	var todo []plain
	var last int64
	seen := 0
	for rows.Next() {
		var id int64
		var raw sql.RawBytes
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return 0, 0, err
		}
		seen++
		last = id
		if v := string(raw); v != "" && !isSealed(v) {
			todo = append(todo, plain{id, v})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	if seen == 0 {
		return 0, 0, nil
	}
	upd, err := tx.PrepareContext(ctx, `UPDATE `+table+` SET `+col+`=? WHERE rowid=?`)
	if err != nil {
		return 0, 0, err
	}
	defer upd.Close()
	for _, r := range todo {
		if _, err := upd.ExecContext(ctx, s.seal(r.val), r.id); err != nil {
			return 0, 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	if seen < limit {
		return len(todo), 0, nil
	}
	return len(todo), last, nil
}
