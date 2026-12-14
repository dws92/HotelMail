// Package archive legt vollständige Mails (Originalnachricht mit allen
// Anhängen) dauerhaft und unveränderbar auf dem HotelMail-Server ab.
//
// Ablage: <Datenordner>/archive/ab/cd/<sha256>. Jede Datei enthält die
// komprimierte und mit AES-256-GCM verschlüsselte Originalmail. Der Schlüssel
// wird aus master.key abgeleitet; die Prüfsumme ist als zusätzliche Angabe in
// die Verschlüsselung eingebunden – eine vertauschte oder veränderte Datei
// lässt sich nicht entschlüsseln. Dateien werden nie überschrieben oder
// gelöscht (Rechte: nur lesbar).
//
// Gleiche Mails (gleiche Prüfsumme) werden nur einmal gespeichert.
package archive

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hotelmail/internal/mailparse"
	"hotelmail/internal/secret"
	"hotelmail/internal/store"
)

var magic = []byte("HMA1")

// MaxIndexText: so viel Text je Mail kommt in den Suchindex des Archivs.
const MaxIndexText = 256 * 1024

type Archive struct {
	dir string
	box *secret.Box
	st  *store.Store
}

// Open öffnet (bzw. legt an) das Archiv im Datenordner.
func Open(dataDir string, master *secret.Box, st *store.Store) (*Archive, error) {
	dir := filepath.Join(dataDir, "archive")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	box, err := master.Derive("archiv v1")
	if err != nil {
		return nil, err
	}
	return &Archive{dir: dir, box: box, st: st}, nil
}

// Dir ist der Ordner mit den Archivdateien.
func (a *Archive) Dir() string { return a.dir }

// Meta beschreibt, woher eine Mail kommt. Fehlende Angaben (Betreff,
// Absender …) werden aus der Mail selbst gelesen.
type Meta struct {
	AccountID   int64
	AccountName string
	OwnerID     int64 // eigenes Postfach eines Mitarbeiters
	Folder      string
	Source      string // abgleich | versand | geoeffnet | loeschen
	Received    int64
	Msg         *store.Message // Kopfdaten aus dem Index (optional)
}

func (a *Archive) path(sum string) string {
	return filepath.Join(a.dir, sum[:2], sum[2:4], sum)
}

// Put archiviert eine Mail und liefert die ID des Archiveintrags.
func (a *Archive) Put(ctx context.Context, raw []byte, m Meta) (int64, error) {
	if len(raw) == 0 {
		return 0, errors.New("leere Nachricht")
	}
	h := sha256.Sum256(raw)
	sum := hex.EncodeToString(h[:])
	if err := a.writeBlob(sum, raw); err != nil {
		return 0, err
	}
	e := &store.ArchiveEntry{AccountID: m.AccountID, AccountName: m.AccountName, OwnerID: m.OwnerID, SHA256: sum, Size: int64(len(raw)),
		Folder: m.Folder, Source: m.Source, Received: m.Received}
	body := ""
	if p, err := mailparse.Parse(raw); err == nil {
		body = p.Text
		if body == "" && p.HTML != "" {
			body = mailparse.HTMLToText(p.HTML)
		}
		if len(body) > MaxIndexText {
			body = body[:MaxIndexText]
		}
		var names []string
		for _, att := range p.Attachments {
			if !att.Inline {
				names = append(names, att.Filename)
			}
		}
		e.HasAttach = len(names) > 0
		e.AttachNames = strings.Join(names, ", ")
	}
	if x := m.Msg; x != nil {
		e.MessageID, e.Subject, e.FromName, e.FromAddr, e.To, e.Cc, e.Date = x.MessageID, x.Subject, x.FromName, x.FromAddr, x.To, x.Cc, x.Date
		if e.Received == 0 {
			e.Received = x.Received
		}
		if x.AttachNames != "" && e.AttachNames == "" {
			e.AttachNames, e.HasAttach = x.AttachNames, true
		}
	} else {
		headerMeta(raw, e)
	}
	if e.Received == 0 {
		e.Received = e.Date
	}
	if e.Received == 0 {
		e.Received = time.Now().Unix()
	}
	id, _, err := a.st.InsertArchive(ctx, e, body)
	return id, err
}

// headerMeta liest Betreff, Absender usw. aus den Kopfzeilen.
func headerMeta(raw []byte, e *store.ArchiveEntry) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return
	}
	hd := msg.Header
	e.Subject = mailparse.DecodeHeader(hd.Get("Subject"))
	e.MessageID = strings.Trim(strings.TrimSpace(hd.Get("Message-Id")), "<>")
	if from, err := hd.AddressList("From"); err == nil && len(from) > 0 {
		e.FromName, e.FromAddr = from[0].Name, strings.ToLower(from[0].Address)
	}
	e.To = addrList(hd, "To")
	e.Cc = addrList(hd, "Cc")
	if d, err := hd.Date(); err == nil {
		e.Date = d.Unix()
	}
}

func addrList(h mail.Header, key string) string {
	list, err := h.AddressList(key)
	if err != nil {
		return ""
	}
	var out []string
	for _, a := range list {
		addr := strings.ToLower(a.Address)
		if a.Name != "" {
			out = append(out, a.Name+" <"+addr+">")
		} else {
			out = append(out, addr)
		}
	}
	return strings.Join(out, ", ")
}

func (a *Archive) writeBlob(sum string, raw []byte) error {
	p := a.path(sum)
	if _, err := os.Stat(p); err == nil {
		return nil // schon vorhanden (gleiche Mail) – nie überschreiben
	}
	var zb bytes.Buffer
	zw, _ := flate.NewWriter(&zb, flate.DefaultCompression)
	if _, err := zw.Write(raw); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	data := append(bytes.Clone(magic), a.box.SealBytes(zb.Bytes(), []byte(sum))...)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".neu-*")
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp.Name(), 0o400)
	if _, err := os.Stat(p); err == nil {
		os.Remove(tmp.Name()) // gleichzeitig von anderer Stelle abgelegt
		ok = true
		return nil
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return err
	}
	ok = true
	return nil
}

// ErrDamaged: Datei fehlt, lässt sich nicht entschlüsseln oder passt nicht zur Prüfsumme.
var ErrDamaged = errors.New("Archivdatei fehlt oder ist beschädigt")

// Raw liefert die Originalmail eines Archiveintrags (geprüft gegen die Prüfsumme).
func (a *Archive) Raw(sum string) ([]byte, error) {
	if len(sum) != 64 {
		return nil, ErrDamaged
	}
	data, err := os.ReadFile(a.path(sum))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	if !bytes.HasPrefix(data, magic) {
		return nil, ErrDamaged
	}
	z, err := a.box.OpenBytes(data[len(magic):], []byte(sum))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	raw, err := io.ReadAll(flate.NewReader(bytes.NewReader(z)))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	h := sha256.Sum256(raw)
	if hex.EncodeToString(h[:]) != sum {
		return nil, fmt.Errorf("%w: Prüfsumme stimmt nicht", ErrDamaged)
	}
	return raw, nil
}

// Entry liefert Eintrag und Originalmail.
func (a *Archive) Entry(ctx context.Context, id int64) (*store.ArchiveEntry, []byte, error) {
	e, err := a.st.ArchiveEntry(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	raw, err := a.Raw(e.SHA256)
	return e, raw, err
}

// Report ist das Ergebnis einer Prüfung.
type Report struct {
	Entries  int64    `json:"entries"`
	Bytes    int64    `json:"bytes"`
	Problems []string `json:"problems"`
	Started  int64    `json:"started"`
	Finished int64    `json:"finished"`
}

// Verify prüft die Hash-Kette und jede Archivdatei (entschlüsseln + Prüfsumme).
// progress wird regelmäßig mit der Zahl der geprüften Einträge aufgerufen.
func (a *Archive) Verify(ctx context.Context, progress func(n int64)) (*Report, error) {
	r := &Report{Started: time.Now().Unix(), Problems: []string{}}
	prev := store.GenesisHash()
	var lastID int64
	err := a.st.ArchiveChain(ctx, func(e *store.ArchiveEntry) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e.ID != lastID+1 {
			r.Problems = append(r.Problems, fmt.Sprintf("Einträge %d bis %d fehlen", lastID+1, e.ID-1))
		}
		lastID = e.ID
		if err := store.VerifyEntry(e, prev); err != nil {
			r.Problems = append(r.Problems, err.Error())
		}
		prev = e.EntryHash
		if _, err := a.Raw(e.SHA256); err != nil {
			r.Problems = append(r.Problems, fmt.Sprintf("Eintrag %d (%s): %v", e.ID, e.Subject, err))
		}
		r.Entries++
		r.Bytes += e.Size
		if progress != nil && r.Entries%50 == 0 {
			progress(r.Entries)
		}
		if len(r.Problems) > 200 {
			return errors.New("zu viele Fehler – Prüfung abgebrochen")
		}
		return nil
	})
	r.Finished = time.Now().Unix()
	if progress != nil {
		progress(r.Entries)
	}
	return r, err
}
