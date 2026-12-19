package web

// Dateianhänge: beim Senden anhängen und empfangene Anhänge im Browser anzeigen.

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"hotelmail/internal/mailparse"
	"hotelmail/internal/smtpx"
)

const (
	maxAttachTotal = 25 << 20 // 25 MB Anhänge je Mail (übliche Grenze der Mailserver)
	maxAttachFiles = 20
	// JSON mit Base64 (+33 %) für Anhänge und eingefügte Bilder
	maxSendRequest = 48 << 20
)

type uploadFile struct {
	Name string `json:"name"`
	Data string `json:"data"` // Base64
}

// officeTypes ergänzt die Dateitypen, die Go nicht überall kennt (z. B. im Container ohne mime.types).
var officeTypes = map[string]string{
	".pdf": "application/pdf", ".doc": "application/msword", ".xls": "application/vnd.ms-excel",
	".ppt":  "application/vnd.ms-powerpoint",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".odt":  "application/vnd.oasis.opendocument.text", ".ods": "application/vnd.oasis.opendocument.spreadsheet",
	".csv": "text/csv", ".txt": "text/plain", ".ics": "text/calendar", ".vcf": "text/vcard", ".zip": "application/zip",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".eml": "message/rfc822", ".msg": "application/vnd.ms-outlook",
}

// fileType bestimmt den Typ aus der Endung (nie aus Angaben des Browsers).
func fileType(name string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(name))
	if t, ok := officeTypes[ext]; ok {
		return t
	}
	if t := mime.TypeByExtension(ext); t != "" && !strings.Contains(t, "html") && !strings.Contains(t, "javascript") {
		return t
	}
	return "application/octet-stream"
}

// cleanFileName: nur der Dateiname, ohne Pfad und Steuerzeichen, höchstens 150 Zeichen.
func cleanFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '"' {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	if name == "." || name == "/" || name == "" {
		name = "anhang"
	}
	if utf8.RuneCountInString(name) > 150 {
		ext := filepath.Ext(name)
		if utf8.RuneCountInString(ext) > 20 {
			ext = ""
		}
		r := []rune(strings.TrimSuffix(name, ext))
		name = string(r[:150-utf8.RuneCountInString(ext)]) + ext
	}
	return name
}

// sendFiles sammelt die Anhänge einer ausgehenden Mail: hochgeladene Dateien und
// beim Weiterleiten die gewählten Anhänge der Originalmail (mit Zugriffsprüfung).
func (s *Server) sendFiles(r *http.Request, up []uploadFile, fwdID int64, fwdIdx []int) ([]smtpx.File, error) {
	var out []smtpx.File
	total := 0
	add := func(name string, data []byte) error {
		if len(out) >= maxAttachFiles {
			return fmt.Errorf("höchstens %d Anhänge je Mail", maxAttachFiles)
		}
		total += len(data)
		if total > maxAttachTotal {
			return fmt.Errorf("Anhänge zusammen höchstens %d MB", maxAttachTotal>>20)
		}
		name = cleanFileName(name)
		out = append(out, smtpx.File{Name: name, ContentType: fileType(name, data), Data: data})
		return nil
	}
	if fwdID > 0 && len(fwdIdx) > 0 {
		_, _, p, err := s.loadMessage(r, fwdID)
		if err != nil {
			return nil, errors.New("die weitergeleitete Mail ist nicht mehr verfügbar")
		}
		seen := map[int]bool{}
		for _, i := range fwdIdx {
			if i < 0 || i >= len(p.Attachments) || seen[i] {
				return nil, errors.New("ungültiger Anhang")
			}
			seen[i] = true
			a := p.Attachments[i]
			if err := add(a.Filename, a.Data()); err != nil {
				return nil, err
			}
		}
	}
	for _, f := range up {
		data, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			return nil, errors.New("Anhang konnte nicht gelesen werden")
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("Die Datei „%s“ ist leer", cleanFileName(f.Name))
		}
		if err := add(f.Name, data); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// viewType: Typ, mit dem der Browser den Anhang gefahrlos selbst anzeigen kann –
// sonst "" (dann Download). Nie HTML, SVG oder Ähnliches (könnte Skripte enthalten).
func viewType(a *mailparse.Attachment) string {
	data := a.Data()
	switch strings.ToLower(filepath.Ext(a.Filename)) {
	case ".pdf":
		if bytes.HasPrefix(data, []byte("%PDF-")) {
			return "application/pdf"
		}
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		switch t := http.DetectContentType(data); t {
		case "image/png", "image/jpeg", "image/gif", "image/webp":
			return t
		}
	case ".txt", ".csv", ".log":
		if utf8.Valid(data) {
			return "text/plain; charset=utf-8"
		}
		return "text/plain; charset=windows-1252"
	}
	return ""
}

// writeAttachment liefert einen Anhang aus: mit view im Browser, wenn das sicher geht,
// sonst immer als Download.
func writeAttachment(w http.ResponseWriter, r *http.Request, a *mailparse.Attachment) {
	name := cleanFileName(a.Filename)
	h := w.Header()
	h.Set("Content-Length", strconv.Itoa(len(a.Data())))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-store")
	if r.URL.Query().Get("view") == "1" {
		if t := viewType(a); t != "" {
			h.Set("Content-Type", t)
			h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
			// PDF: die Anzeige des Browsers läuft getrennt von der Seite und braucht Skripte;
			// alles andere ohne jede Ausführung.
			if t != "application/pdf" {
				h.Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'")
			} else {
				h.Set("Content-Security-Policy", "frame-ancestors 'none'; form-action 'none'")
			}
			_, _ = w.Write(a.Data())
			return
		}
	}
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	_, _ = w.Write(a.Data())
}
