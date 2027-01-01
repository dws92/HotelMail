// Package store kapselt die SQLite-Datenbank. Für Ordner und Flags ist der
// IMAP-Server die Quelle der Wahrheit; vollständige Kopien aller Mails liegen
// zusätzlich unveränderbar im Archiv (siehe archive.go und Paket archive).
// Zusätzlich liegen hier Daten, die es nur in dieser Anwendung gibt
// (Benutzer, Sitzungen, Identitäten/Signaturen, später Kommentare).
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite" // reines Go, kein CGO
)

type Store struct {
	DB     *sql.DB
	cipher Cipher // Feldverschlüsselung, siehe crypt.go
}

func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_pragma=secure_delete(FAST)&_txlock=immediate", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite erlaubt nur einen Schreiber; mehrere Leser laufen dank WAL parallel.
	db.SetMaxOpenConns(8)
	s := &Store{DB: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

var migrations = []string{
	// 1: Grundschema
	`
CREATE TABLE users (
  id           INTEGER PRIMARY KEY,
  username     TEXT NOT NULL UNIQUE COLLATE NOCASE,
  display_name TEXT NOT NULL,
  pw_hash      TEXT NOT NULL,
  role         TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('admin','user')),
  disabled     INTEGER NOT NULL DEFAULT 0,
  created_at   INTEGER NOT NULL
);
CREATE TABLE sessions (
  token_hash BLOB PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  last_seen  INTEGER NOT NULL,
  ip         TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user ON sessions(user_id);
CREATE TABLE accounts (
  id            INTEGER PRIMARY KEY,
  name          TEXT NOT NULL,
  email         TEXT NOT NULL DEFAULT '',
  imap_host     TEXT NOT NULL,
  imap_port     INTEGER NOT NULL DEFAULT 993,
  imap_security TEXT NOT NULL DEFAULT 'tls' CHECK (imap_security IN ('tls','starttls','none')),
  imap_user     TEXT NOT NULL,
  imap_pass     BLOB NOT NULL,
  smtp_host     TEXT NOT NULL DEFAULT '',
  smtp_port     INTEGER NOT NULL DEFAULT 465,
  smtp_security TEXT NOT NULL DEFAULT 'tls' CHECK (smtp_security IN ('tls','starttls','none')),
  smtp_user     TEXT NOT NULL DEFAULT '',
  smtp_pass     BLOB,
  last_sync     INTEGER NOT NULL DEFAULT 0,
  last_error    TEXT NOT NULL DEFAULT ''
);
CREATE TABLE folders (
  id             INTEGER PRIMARY KEY,
  account_id     INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name           TEXT NOT NULL,
  delim          TEXT NOT NULL DEFAULT '/',
  special_use    TEXT NOT NULL DEFAULT '',
  noselect       INTEGER NOT NULL DEFAULT 0,
  uidvalidity    INTEGER NOT NULL DEFAULT 0,
  uidnext        INTEGER NOT NULL DEFAULT 0,
  highest_modseq INTEGER NOT NULL DEFAULT 0,
  total          INTEGER NOT NULL DEFAULT 0,
  unread         INTEGER NOT NULL DEFAULT 0,
  UNIQUE (account_id, name)
);
CREATE TABLE messages (
  id           INTEGER PRIMARY KEY,
  folder_id    INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
  uid          INTEGER NOT NULL,
  message_id   TEXT NOT NULL DEFAULT '',
  in_reply_to  TEXT NOT NULL DEFAULT '',
  refs         TEXT NOT NULL DEFAULT '',
  subject      TEXT NOT NULL DEFAULT '',
  from_name    TEXT NOT NULL DEFAULT '',
  from_addr    TEXT NOT NULL DEFAULT '',
  to_list      TEXT NOT NULL DEFAULT '',
  cc_list      TEXT NOT NULL DEFAULT '',
  date         INTEGER NOT NULL DEFAULT 0,
  size         INTEGER NOT NULL DEFAULT 0,
  seen         INTEGER NOT NULL DEFAULT 0,
  flagged      INTEGER NOT NULL DEFAULT 0,
  answered     INTEGER NOT NULL DEFAULT 0,
  has_attach   INTEGER NOT NULL DEFAULT 0,
  attach_names TEXT NOT NULL DEFAULT '',
  snippet      TEXT NOT NULL DEFAULT '',
  UNIQUE (folder_id, uid)
);
CREATE INDEX messages_folder_date ON messages(folder_id, date DESC);
CREATE INDEX messages_date ON messages(date DESC);
CREATE INDEX messages_msgid ON messages(message_id);
CREATE INDEX messages_from ON messages(from_addr);

-- Volltextindex. "contentless": der Text wird nur indexiert, nicht doppelt
-- gespeichert -> spart Platz. remove_diacritics: "Muller" findet "Müller".
CREATE VIRTUAL TABLE messages_fts USING fts5(
  subject, sender, recipients, body, attachments,
  content='', contentless_delete=1,
  tokenize='unicode61 remove_diacritics 2',
  prefix='2 3 4'
);

CREATE TABLE identities (
  id             INTEGER PRIMARY KEY,
  account_id     INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  user_id        INTEGER REFERENCES users(id) ON DELETE CASCADE, -- NULL = für alle
  name           TEXT NOT NULL,
  email          TEXT NOT NULL,
  reply_to       TEXT NOT NULL DEFAULT '',
  signature_html TEXT NOT NULL DEFAULT '',
  is_default     INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE audit_log (
  id      INTEGER PRIMARY KEY,
  ts      INTEGER NOT NULL,
  user_id INTEGER,
  action  TEXT NOT NULL,
  detail  TEXT NOT NULL DEFAULT '',
  ip      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX audit_ts ON audit_log(ts);
`,
	// 2: Vorlagen und interne Team-Kommunikation
	`
CREATE TABLE templates (
  id         INTEGER PRIMARY KEY,
  name       TEXT NOT NULL,
  category   TEXT NOT NULL DEFAULT '',
  subject    TEXT NOT NULL DEFAULT '',
  body       TEXT NOT NULL,
  created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  updated_at INTEGER NOT NULL,
  use_count  INTEGER NOT NULL DEFAULT 0
);

-- Interne Kommentare hängen an der Message-ID der Mail (nicht an Ordner/UID),
-- damit sie beim Verschieben der Mail erhalten bleiben.
CREATE TABLE comments (
  id          INTEGER PRIMARY KEY,
  message_key TEXT NOT NULL,
  user_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
  body        TEXT NOT NULL,
  created_at  INTEGER NOT NULL
);
CREATE INDEX comments_key ON comments(message_key, created_at);

-- Benachrichtigungen: @Erwähnung oder Zuweisung
CREATE TABLE notifications (
  id          INTEGER PRIMARY KEY,
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  message_key TEXT NOT NULL,
  kind        TEXT NOT NULL,
  from_user   INTEGER REFERENCES users(id) ON DELETE SET NULL,
  text        TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL,
  read        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX notifications_user ON notifications(user_id, read, created_at);

-- Zuständigkeit + Status einer Mail
CREATE TABLE assignments (
  message_key TEXT PRIMARY KEY,
  user_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
  status      TEXT NOT NULL DEFAULT 'offen' CHECK (status IN ('offen','erledigt')),
  assigned_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  updated_at  INTEGER NOT NULL
);
CREATE INDEX assignments_user ON assignments(user_id, status);
`,
	// 3: Sichere Absender (externe Bilder automatisch laden) + Mitarbeiterprofil für Signaturen
	`
CREATE TABLE safe_senders (
  id         INTEGER PRIMARY KEY,
  pattern    TEXT NOT NULL UNIQUE COLLATE NOCASE, -- "max@firma.de" oder "@firma.de"
  added_by   INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at INTEGER NOT NULL
);
ALTER TABLE users ADD COLUMN position TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN phone TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN email TEXT NOT NULL DEFAULT '';
`,
	// 4: Einstellungen aus der Oberfläche (Port, Abgleich-Intervall …)
	`
CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
`,
	// 5: persönliche Darstellung (Farben, Schriftgröße) als JSON
	`ALTER TABLE users ADD COLUMN theme TEXT NOT NULL DEFAULT '';`,
	// 6: Gesprächsverlauf über Ordner hinweg + Priorität
	`
ALTER TABLE messages ADD COLUMN thread_id TEXT NOT NULL DEFAULT '';
ALTER TABLE messages ADD COLUMN importance INTEGER NOT NULL DEFAULT 0; -- vom Absender: 1 hoch, -1 niedrig
-- Gesprächs-ID = erste Message-ID aus References (Beginn des Gesprächs)
UPDATE messages SET thread_id = CASE
  WHEN refs <> '' THEN trim(substr(refs, 1, instr(refs || ' ', ' ') - 1), '<>')
  WHEN in_reply_to <> '' THEN in_reply_to
  ELSE message_id END;
CREATE INDEX messages_thread ON messages(thread_id) WHERE thread_id <> '';

-- Priorität aus dem Team (hängt wie Notizen an der Message-ID)
CREATE TABLE priorities (
  message_key TEXT PRIMARY KEY,
  level       INTEGER NOT NULL CHECK (level IN (1,2,4)), -- 1 dringend, 2 hoch, 4 niedrig (normal = kein Eintrag)
  set_by      INTEGER REFERENCES users(id) ON DELETE SET NULL,
  updated_at  INTEGER NOT NULL
);
CREATE INDEX priorities_level ON priorities(level, updated_at);
`,
	// 7: Sortierung nach Eingangsdatum, Absender, Empfänger
	`
ALTER TABLE messages ADD COLUMN received INTEGER NOT NULL DEFAULT 0; -- Eingang beim Mailserver (INTERNALDATE)
ALTER TABLE messages ADD COLUMN sort_from TEXT NOT NULL DEFAULT '';
ALTER TABLE messages ADD COLUMN sort_to TEXT NOT NULL DEFAULT '';
-- vorläufig: Eingang = Datum der Mail; der nächste Abruf holt das echte Eingangsdatum
UPDATE messages SET received = date,
  sort_from = hm_sortkey(CASE WHEN trim(from_name) <> '' THEN from_name ELSE from_addr END),
  sort_to = hm_sortkey(to_list);
CREATE INDEX messages_folder_received ON messages(folder_id, received DESC, id DESC);
CREATE INDEX messages_folder_from ON messages(folder_id, sort_from, received DESC, id DESC);
CREATE INDEX messages_folder_to ON messages(folder_id, sort_to, received DESC, id DESC);
ALTER TABLE folders ADD COLUMN need_received INTEGER NOT NULL DEFAULT 0;
UPDATE folders SET need_received = 1 WHERE EXISTS (SELECT 1 FROM messages WHERE folder_id = folders.id);
`,
	// 8: Spam-/Phishing-Einschätzung und Regeln (Auto-Sortierer)
	`
ALTER TABLE messages ADD COLUMN phish INTEGER NOT NULL DEFAULT 0;
ALTER TABLE messages ADD COLUMN spam INTEGER NOT NULL DEFAULT 0;

CREATE TABLE rules (
  id         INTEGER PRIMARY KEY,
  account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name       TEXT NOT NULL DEFAULT '',
  conds      TEXT NOT NULL,              -- JSON: [{"field":"from","value":"booking.com"}]
  folder_id  INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
  mark_read  INTEGER NOT NULL DEFAULT 0,
  enabled    INTEGER NOT NULL DEFAULT 1,
  position   INTEGER NOT NULL DEFAULT 0,
  hits       INTEGER NOT NULL DEFAULT 0,
  last_hit   INTEGER NOT NULL DEFAULT 0,
  created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX rules_account ON rules(account_id, position, id);
`,
	// 9: Anmeldung über OpenID Connect (Authelia): feste Zuordnung zum Konto beim Anbieter
	`
ALTER TABLE users ADD COLUMN oidc_sub TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX users_oidc_sub ON users(oidc_sub) WHERE oidc_sub <> '';
`,
	// 10: Zugriff auf Postfächer, eigene Postfächer der Mitarbeiter, automatische Abmeldung
	`
ALTER TABLE accounts ADD COLUMN owner_id INTEGER REFERENCES users(id) ON DELETE CASCADE; -- NULL = Firmenpostfach
CREATE TABLE account_users (
  account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  PRIMARY KEY (account_id, user_id)
) WITHOUT ROWID;
CREATE INDEX account_users_user ON account_users(user_id);
-- bisher sahen alle Mitarbeiter alle Postfächer: so bleibt es für bestehende Benutzer
INSERT INTO account_users(account_id, user_id) SELECT a.id, u.id FROM accounts a, users u;
ALTER TABLE users ADD COLUMN idle_minutes INTEGER NOT NULL DEFAULT 0; -- 0 = Vorgabe der Firma
`,
	`ALTER TABLE templates ADD COLUMN body_html TEXT NOT NULL DEFAULT ''; -- formatiert (leer = nur Text)`,
	// 12: Mail-Archiv – vollständige Mails bleiben dauerhaft erhalten (siehe archive.go)
	`
CREATE TABLE archive (
  id           INTEGER PRIMARY KEY,
  account_id   INTEGER NOT NULL,      -- bewusst ohne Fremdschlüssel: bleibt beim Löschen des Postfachs
  account_name TEXT NOT NULL,
  owner_id     INTEGER NOT NULL DEFAULT 0, -- 0 = Firmenpostfach, sonst eigenes Postfach dieses Mitarbeiters
  sha256       TEXT NOT NULL,         -- Prüfsumme der Originalmail (hex)
  size         INTEGER NOT NULL,
  message_id   TEXT NOT NULL DEFAULT '',
  subject      TEXT NOT NULL DEFAULT '',
  from_name    TEXT NOT NULL DEFAULT '',
  from_addr    TEXT NOT NULL DEFAULT '',
  to_list      TEXT NOT NULL DEFAULT '',
  cc_list      TEXT NOT NULL DEFAULT '',
  date         INTEGER NOT NULL DEFAULT 0,
  received     INTEGER NOT NULL DEFAULT 0,
  folder       TEXT NOT NULL DEFAULT '', -- Ordner beim Archivieren
  has_attach   INTEGER NOT NULL DEFAULT 0,
  attach_names TEXT NOT NULL DEFAULT '',
  source       TEXT NOT NULL,          -- abgleich | versand | geoeffnet | loeschen
  archived_at  INTEGER NOT NULL,
  prev_hash    TEXT NOT NULL,          -- Hash-Kette: jeder Eintrag sichert den vorherigen
  entry_hash   TEXT NOT NULL,
  UNIQUE (account_id, sha256)
);
CREATE INDEX archive_account ON archive(account_id, received DESC, id DESC);
CREATE INDEX archive_match ON archive(account_id, message_id, size);
CREATE VIRTUAL TABLE archive_fts USING fts5(
  subject, sender, recipients, body, attachments,
  content='', tokenize='unicode61 remove_diacritics 2', prefix='2 3 4'
);
-- Archiveinträge sind unveränderbar: weder ändern noch löschen
CREATE TRIGGER archive_no_update BEFORE UPDATE ON archive
  BEGIN SELECT RAISE(ABORT, 'Archiv ist unveränderbar'); END;
CREATE TRIGGER archive_no_delete BEFORE DELETE ON archive
  BEGIN SELECT RAISE(ABORT, 'Archiv ist unveränderbar'); END;
ALTER TABLE messages ADD COLUMN archive_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX messages_unarchived ON messages(folder_id, received DESC) WHERE archive_id = 0;
CREATE INDEX messages_archive ON messages(archive_id) WHERE archive_id <> 0;
`,
	// 13: Anmeldung mit PIN im Hotelnetz (siehe web/pin.go)
	`
ALTER TABLE users ADD COLUMN pin_hash TEXT NOT NULL DEFAULT '';      -- Argon2id, '' = keine PIN
ALTER TABLE sessions ADD COLUMN local INTEGER NOT NULL DEFAULT 0;    -- 1 = mit PIN im Hotelnetz angemeldet
`,
	// 14: KI-Assistent – Hotel-Infos, Antwortvorschläge, eingelesene Webseite (siehe ai.go)
	`
CREATE TABLE hotel_facts (
  id         INTEGER PRIMARY KEY,
  category   TEXT NOT NULL DEFAULT '',
  title      TEXT NOT NULL,
  content    TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  updated_by INTEGER REFERENCES users(id) ON DELETE SET NULL
);
CREATE TABLE ai_drafts (
  account_id  INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  message_key TEXT NOT NULL,              -- Message-ID der Mail
  message_ref INTEGER NOT NULL DEFAULT 0, -- messages.id beim Anfordern
  status      TEXT NOT NULL,              -- wartet | arbeitet | fertig | uebersprungen | fehler
  manual      INTEGER NOT NULL DEFAULT 0, -- von Hand angefordert (geht vor)
  category    TEXT NOT NULL DEFAULT '',
  info        BLOB,                       -- Einordnung (JSON), verschlüsselt
  draft       BLOB,                       -- Antwortvorschlag, verschlüsselt
  note        TEXT NOT NULL DEFAULT '',
  model       TEXT NOT NULL DEFAULT '',
  seconds     INTEGER NOT NULL DEFAULT 0,
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL,
  PRIMARY KEY (account_id, message_key)
) WITHOUT ROWID;
CREATE INDEX ai_drafts_queue ON ai_drafts(status, manual DESC, created_at);
CREATE TABLE site_pages (
  id         INTEGER PRIMARY KEY,
  url        TEXT NOT NULL UNIQUE,
  title      TEXT NOT NULL DEFAULT '',
  fetched_at INTEGER NOT NULL
);
CREATE VIRTUAL TABLE site_chunks USING fts5(
  page_id UNINDEXED, title, body,
  tokenize='unicode61 remove_diacritics 2', prefix='3 4 5'
);
`,
	// 15: Entwürfe beim Verfassen (siehe web/drafts.go). Die Mail liegt als Kopie im
	// Ordner „Entwürfe“ des Postfachs, der vollständige Stand verschlüsselt hier.
	`
CREATE TABLE compose_drafts (
  id          INTEGER PRIMARY KEY,
  account_id  INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  user_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
  message_key TEXT NOT NULL DEFAULT '', -- Message-ID der Kopie in „Entwürfe“
  data        BLOB NOT NULL,            -- Inhalt (JSON), verschlüsselt
  updated_at  INTEGER NOT NULL
);
CREATE INDEX compose_drafts_key ON compose_drafts(account_id, message_key);
`,
	// 16: Profilbilder (JPEG 256×256, von HotelMail neu kodiert – ohne Metadaten)
	`
ALTER TABLE users ADD COLUMN avatar BLOB;
ALTER TABLE users ADD COLUMN avatar_ver INTEGER NOT NULL DEFAULT 0; -- 0 = kein Bild, sonst Zeitpunkt (für den Browser-Cache)
`,
	// 17: Vorlagen: persönlich oder für alle. Bisherige Vorlagen waren für alle sichtbar und bleiben es.
	`ALTER TABLE templates ADD COLUMN shared INTEGER NOT NULL DEFAULT 1;`,
	// 18: Automatische Antworten (Urlaub, Feierabend) je Postfach
	`
CREATE TABLE autoreplies (
  id          INTEGER PRIMARY KEY,
  account_id  INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name        TEXT NOT NULL,
  enabled     INTEGER NOT NULL DEFAULT 1,
  start_at    TEXT NOT NULL DEFAULT '',  -- "2027-07-01T00:00" in tz, '' = ab sofort
  end_at      TEXT NOT NULL DEFAULT '',  -- '' = ohne Ende
  weekdays    INTEGER NOT NULL DEFAULT 0, -- Bit 0 = Sonntag … Bit 6 = Samstag; 0 = jeden Tag
  time_from   TEXT NOT NULL DEFAULT '',  -- "18:00", '' = ganzer Tag
  time_to     TEXT NOT NULL DEFAULT '',  -- "08:00" (kleiner als time_from = über Mitternacht)
  tz          TEXT NOT NULL DEFAULT '',
  subject     TEXT NOT NULL DEFAULT '',
  body        TEXT NOT NULL DEFAULT '',
  interval_days INTEGER NOT NULL DEFAULT 4,
  updated_by  INTEGER,
  updated_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX autoreplies_account ON autoreplies(account_id);
CREATE TABLE autoreply_log (
  reply_id INTEGER NOT NULL REFERENCES autoreplies(id) ON DELETE CASCADE,
  addr     TEXT NOT NULL,
  sent_at  INTEGER NOT NULL,
  PRIMARY KEY (reply_id, addr)
);
`,
	// 19: automatische Antworten mit formatiertem Text (Editor)
	`ALTER TABLE autoreplies ADD COLUMN body_html TEXT NOT NULL DEFAULT '';`,
}

func (s *Store) migrate() error {
	var v int
	if err := s.DB.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.DB.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("Migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func now() int64 { return time.Now().Unix() }

// Audit schreibt einen Eintrag ins Protokoll (wer hat was getan).
func (s *Store) Audit(ctx context.Context, userID int64, action, detail, ip string) {
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO audit_log(ts,user_id,action,detail,ip) VALUES(?,?,?,?,?)`,
		now(), nullID(userID), action, detail, ip)
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}
