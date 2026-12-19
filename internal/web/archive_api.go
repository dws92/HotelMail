package web

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/emersion/go-imap/v2"

	"hotelmail/internal/archive"
	"hotelmail/internal/mailparse"
	"hotelmail/internal/risk"
	"hotelmail/internal/store"
)

// Mail-Archiv: Jede Mail liegt vollständig und unveränderbar auf diesem
// Server – auch wenn sie im Postfach längst gelöscht ist. Mitarbeiter sehen
// das Archiv der Postfächer, auf die sie Zugriff haben; das Archiv eines
// eigenen Postfachs sieht nur sein Besitzer. Archiveinträge lassen sich
// weder ändern noch löschen.

// archiveAllowed: Darf der Benutzer diesen Archiveintrag sehen?
func (s *Server) archiveAllowed(r *http.Request, e *store.ArchiveEntry) bool {
	u := userFrom(r)
	if e.OwnerID != 0 {
		return e.OwnerID == u.ID
	}
	if a, err := s.access(r); err == nil && a.Account(e.AccountID) {
		return true
	}
	// Firmenpostfach, das in HotelMail gelöscht wurde: nur die Verwaltung
	if u.IsAdmin() {
		if _, err := s.st.Account(r.Context(), e.AccountID); errors.Is(err, store.ErrNotFound) {
			return true
		}
	}
	return false
}

// archivedOr404 lädt Eintrag und Originalmail – nur, wenn der Benutzer sie sehen darf.
func (s *Server) archivedOr404(w http.ResponseWriter, r *http.Request) (*store.ArchiveEntry, []byte, bool) {
	arc := s.archive()
	id, err := pathID(r, "id")
	if arc == nil || err != nil {
		httpError(w, http.StatusNotFound, "nicht gefunden")
		return nil, nil, false
	}
	e, err := s.st.ArchiveEntry(r.Context(), id)
	if err != nil || !s.archiveAllowed(r, e) {
		httpError(w, http.StatusNotFound, "nicht im Archiv")
		return nil, nil, false
	}
	raw, err := arc.Raw(e.SHA256)
	if err != nil {
		s.log.Error("Archivdatei nicht lesbar", "archiv", e.ID, "err", err)
		httpError(w, http.StatusInternalServerError, "Die Archivdatei ist beschädigt oder fehlt. Bitte die Archivprüfung in den Einstellungen starten.")
		return nil, nil, false
	}
	return e, raw, true
}

func (s *Server) parsedArchive(w http.ResponseWriter, r *http.Request) (*store.ArchiveEntry, *mailparse.Parsed, []byte, bool) {
	e, raw, ok := s.archivedOr404(w, r)
	if !ok {
		return nil, nil, nil, false
	}
	p, err := mailparse.Parse(raw)
	if err != nil {
		httpError(w, http.StatusUnprocessableEntity, "Mail lässt sich nicht lesen – als .eml herunterladen")
		return nil, nil, nil, false
	}
	return e, p, raw, true
}

// handleArchiveList: archivierte Mails eines Postfachs (neueste zuerst), mit Suche.
func (s *Server) handleArchiveList(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	if a, err := s.access(r); err != nil || !a.Account(id) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	if s.archive() == nil {
		writeJSON(w, map[string]any{"entries": []any{}, "more": false})
		return
	}
	qs := r.URL.Query()
	raw := qs.Get("q")
	if len(raw) > 500 {
		httpError(w, http.StatusBadRequest, "Suchanfrage zu lang")
		return
	}
	acc, err := s.st.Account(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	list, next, err := s.st.ListArchive(r.Context(), id, store.ParseQuery(raw), qs.Get("after"), pageSize)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// eigenes Postfach eines anderen Mitarbeiters? (kommt durch die Zugriffsprüfung nicht vor)
	out := list[:0]
	for _, e := range list {
		if e.OwnerID == acc.OwnerID {
			out = append(out, e)
		}
	}
	done, total, _ := s.st.ArchiveProgress(r.Context(), id)
	writeJSON(w, map[string]any{"entries": out, "more": next != "", "next": next, "done": done, "total": total})
}

func (s *Server) handleArchiveEntry(w http.ResponseWriter, r *http.Request) {
	e, p, _, ok := s.parsedArchive(w, r)
	if !ok {
		return
	}
	text := p.Text
	if text == "" && p.HTML != "" {
		text = mailparse.HTMLToText(p.HTML)
	}
	atts := []*mailparse.Attachment{}
	for _, a := range p.Attachments {
		if !a.Inline {
			atts = append(atts, a)
		}
	}
	writeJSON(w, map[string]any{"entry": e, "text": text, "hasHtml": p.HTML != "", "attachments": atts, "filename": emlName(e),
		"phish": archivePhish(e, p)})
}

// handleArchiveBody: Inhalt wie in der normalen Anzeige – externe Bilder nur auf Klick.
func (s *Server) handleArchiveBody(w http.ResponseWriter, r *http.Request) {
	e, p, _, ok := s.parsedArchive(w, r)
	if !ok {
		return
	}
	phish := archivePhish(e, p)
	img := "data:"
	if r.URL.Query().Get("images") == "1" && phish < risk.Suspicious {
		img = "data: https: http:"
	}
	// Phishing-Verdacht: wie in der normalen Anzeige nur Text, Links nicht anklickbar
	writeMailDoc(w, p, img, r.URL.Query().Get("mode") == "text" || phish >= risk.Likely, phish)
}

// archivePhish: Phishing-Einschätzung wie beim Öffnen einer Mail im Postfach.
func archivePhish(e *store.ArchiveEntry, p *mailparse.Parsed) int {
	text := p.Text
	if text == "" {
		text = mailparse.HTMLToText(p.HTML)
	}
	names := make([]string, 0, len(p.Attachments))
	for _, a := range p.Attachments {
		names = append(names, a.Filename)
	}
	return risk.Analyze(risk.Input{FromName: e.FromName, FromAddr: e.FromAddr, Subject: e.Subject, Text: text,
		HTML: p.HTML, Attachments: names, H: p.RiskHeaders}).Phish
}

func (s *Server) handleArchiveAttachment(w http.ResponseWriter, r *http.Request) {
	_, p, _, ok := s.parsedArchive(w, r)
	if !ok {
		return
	}
	idx, err := strconv.Atoi(r.PathValue("idx"))
	if err != nil || idx < 0 || idx >= len(p.Attachments) {
		httpError(w, http.StatusNotFound, "Anhang nicht gefunden")
		return
	}
	writeAttachment(w, r, p.Attachments[idx])
}

// handleArchiveEML: Originalmail unverändert herunterladen (z. B. für Steuerberater oder Gericht).
func (s *Server) handleArchiveEML(w http.ResponseWriter, r *http.Request) {
	e, raw, ok := s.archivedOr404(w, r)
	if !ok {
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "archive.download", fmt.Sprintf("Archiv %d: %s", e.ID, e.Subject), s.clientIP(r))
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream") // nicht message/rfc822: Chrome verwirft sonst den Dateinamen
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": emlName(e)}))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Content-Length", strconv.Itoa(len(raw)))
	_, _ = w.Write(raw)
}

// emlName: lesbarer, sicherer Dateiname „2025-03-14 Betreff.eml“ (nur ASCII).
func emlName(e *store.ArchiveEntry) string {
	ts := e.Date
	if ts == 0 {
		ts = e.Received
	}
	// nur ASCII: manche Browser und Programme verwerfen sonst den Dateinamen
	subj := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "Ä", "Ae", "Ö", "Oe", "Ü", "Ue", "ß", "ss").Replace(e.Subject)
	subj = strings.Map(func(r rune) rune {
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '-' || r == '_' || r == '.') {
			return r
		}
		return ' '
	}, subj)
	subj = strings.Join(strings.Fields(subj), " ")
	if len([]rune(subj)) > 60 {
		subj = string([]rune(subj)[:60])
	}
	if subj == "" {
		subj = "Mail"
	}
	return fmt.Sprintf("%s %s.eml", time.Unix(ts, 0).Format("2006-01-02"), strings.Trim(subj, " ."))
}

// handleArchiveRestore legt eine archivierte Mail wieder im Posteingang ab.
func (s *Server) handleArchiveRestore(w http.ResponseWriter, r *http.Request) {
	e, raw, ok := s.archivedOr404(w, r)
	if !ok {
		return
	}
	a, err := s.access(r)
	if err != nil || !a.Account(e.AccountID) {
		httpError(w, http.StatusBadRequest, "Das Postfach dieser Mail ist nicht mehr eingerichtet. Die Mail kann als .eml heruntergeladen werden.")
		return
	}
	inbox, err := s.st.FolderByName(r.Context(), e.AccountID, "INBOX")
	if err != nil {
		httpError(w, http.StatusBadRequest, "Posteingang nicht gefunden")
		return
	}
	if err := s.pool.Append(r.Context(), e.AccountID, inbox.Name, raw, []imap.Flag{imap.FlagSeen}); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "archive.restore", fmt.Sprintf("Archiv %d: %s", e.ID, e.Subject), s.clientIP(r))
	s.syncer.Trigger()
	writeJSON(w, map[string]any{"ok": true})
}

// --- Verwaltung ----------------------------------------------------------------------

type verifyState struct {
	mu      sync.Mutex
	running bool
	checked int64
	last    *archive.Report
	err     string
}

func (s *Server) handleAdminArchive(w http.ResponseWriter, r *http.Request) {
	arc := s.archive()
	if arc == nil {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	accs, err := s.st.ArchiveAccounts(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// Fortschritt des Herunterladens je Firmenpostfach
	type prog struct {
		AccountID int64  `json:"accountId"`
		Name      string `json:"name"`
		Done      int64  `json:"done"`
		Total     int64  `json:"total"`
	}
	progress := []prog{}
	if all, err := s.st.Accounts(r.Context()); err == nil {
		for _, a := range all {
			if a.OwnerID != 0 {
				continue
			}
			d, t, _ := s.st.ArchiveProgress(r.Context(), a.ID)
			progress = append(progress, prog{a.ID, a.Name, d, t})
		}
	}
	v := &s.verify
	v.mu.Lock()
	ver := map[string]any{"running": v.running, "checked": v.checked, "report": v.last, "error": v.err}
	v.mu.Unlock()
	writeJSON(w, map[string]any{"enabled": true, "dir": arc.Dir(), "accounts": accs, "progress": progress, "verify": ver})
}

// handleArchiveVerify startet die Prüfung des ganzen Archivs im Hintergrund.
func (s *Server) handleArchiveVerify(w http.ResponseWriter, r *http.Request) {
	arc := s.archive()
	if arc == nil {
		httpError(w, http.StatusNotFound, "Archiv nicht eingerichtet")
		return
	}
	v := &s.verify
	v.mu.Lock()
	if v.running {
		v.mu.Unlock()
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	v.running, v.checked, v.err = true, 0, ""
	v.mu.Unlock()
	uid, ip := userFrom(r).ID, s.clientIP(r)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
		defer cancel()
		rep, err := arc.Verify(ctx, func(n int64) {
			v.mu.Lock()
			v.checked = n
			v.mu.Unlock()
		})
		v.mu.Lock()
		v.running, v.last = false, rep
		if err != nil {
			v.err = err.Error()
		}
		v.mu.Unlock()
		res := "in Ordnung"
		if err != nil || len(rep.Problems) > 0 {
			res = fmt.Sprintf("%d Probleme", len(rep.Problems))
			s.log.Error("Archivprüfung: Probleme gefunden", "anzahl", len(rep.Problems), "err", err)
		}
		s.st.Audit(context.Background(), uid, "archive.verify", fmt.Sprintf("%d Mails geprüft: %s", rep.Entries, res), ip)
	}()
	s.st.Audit(r.Context(), uid, "archive.verify.start", "", ip)
	writeJSON(w, map[string]any{"ok": true})
}

// handleArchiveExport: alle Mails eines Firmenpostfachs in einem Zeitraum als
// ZIP – Originalmails (.eml), Verzeichnis (CSV) und Prüfsummen. Für die
// Betriebsprüfung oder den Steuerberater.
func (s *Server) handleArchiveExport(w http.ResponseWriter, r *http.Request) {
	arc := s.archive()
	qs := r.URL.Query()
	accID, err := strconv.ParseInt(qs.Get("account"), 10, 64)
	if arc == nil || err != nil {
		httpError(w, http.StatusBadRequest, "Postfach fehlt")
		return
	}
	from, to := int64(0), time.Now().Add(24*time.Hour).Unix()
	if t, err := time.ParseInLocation("2006-01-02", qs.Get("from"), time.Local); err == nil {
		from = t.Unix()
	}
	if t, err := time.ParseInLocation("2006-01-02", qs.Get("to"), time.Local); err == nil {
		to = t.AddDate(0, 0, 1).Unix() // einschließlich
	}
	var name string
	for _, a := range must(s.st.ArchiveAccounts(r.Context())) {
		if a.AccountID == accID {
			name = a.Name
		}
	}
	if name == "" {
		httpError(w, http.StatusNotFound, "Postfach nicht im Archiv")
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "archive.export", fmt.Sprintf("%s, %s bis %s", name, qs.Get("from"), qs.Get("to")), s.clientIP(r))
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{
		"filename": fmt.Sprintf("Mailarchiv %s %s.zip", safeName(name), time.Now().Format("2006-01-02"))}))
	zw := zip.NewWriter(w)
	// Verzeichnis und Prüfsummen erst am Ende schreiben (ZIP: eine Datei nach der anderen)
	var idx bytes.Buffer
	idx.WriteString("\ufeff") // für Excel: UTF-8
	cw := csv.NewWriter(&idx)
	cw.Comma = ';'
	_ = cw.Write([]string{"Nr", "Datei", "Datum", "Eingang", "Archiviert", "Von", "An", "CC", "Betreff", "Ordner", "Herkunft", "Message-ID", "Größe", "SHA-256", "Eintrags-Hash"})
	var sums strings.Builder
	var problems []string
	used := map[string]bool{}
	fmtT := func(t int64) string {
		if t == 0 {
			return ""
		}
		return time.Unix(t, 0).Format("2006-01-02 15:04:05")
	}
	err = s.st.ArchiveRange(r.Context(), accID, from, to, func(e *store.ArchiveEntry) error {
		if e.OwnerID != 0 {
			return nil // eigene Postfächer nie exportieren
		}
		raw, err := arc.Raw(e.SHA256)
		if err != nil {
			problems = append(problems, fmt.Sprintf("Eintrag %d (%s): %v", e.ID, e.Subject, err))
			return nil
		}
		fn := fmt.Sprintf("%s/%06d %s", time.Unix(e.Received, 0).Format("2006/01"), e.ID, emlName(e))
		for used[fn] {
			fn = strings.TrimSuffix(fn, ".eml") + "_.eml"
		}
		used[fn] = true
		f, err := zw.CreateHeader(&zip.FileHeader{Name: fn, Method: zip.Deflate, Modified: time.Unix(e.Received, 0)})
		if err != nil {
			return err
		}
		if _, err := f.Write(raw); err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%s  %s\n", e.SHA256, fn)
		from := e.FromAddr
		if e.FromName != "" {
			from = e.FromName + " <" + e.FromAddr + ">"
		}
		return cw.Write([]string{strconv.FormatInt(e.ID, 10), fn, fmtT(e.Date), fmtT(e.Received), fmtT(e.ArchivedAt), from, e.To, e.Cc,
			e.Subject, e.Folder, e.Source, e.MessageID, strconv.FormatInt(e.Size, 10), e.SHA256, e.EntryHash})
	})
	cw.Flush()
	if f, err := zw.Create("verzeichnis.csv"); err == nil {
		_, _ = f.Write(idx.Bytes())
	}
	if f, err := zw.Create("pruefsummen.sha256"); err == nil {
		_, _ = f.Write([]byte(sums.String()))
	}
	info := fmt.Sprintf("Mail-Archiv aus HotelMail\r\nPostfach: %s\r\nZeitraum: %s bis %s\r\nErstellt: %s\r\n\r\n"+
		"Jede Mail liegt unverändert als .eml-Datei vor (mit allen Anhängen; öffnen z. B. mit Outlook oder Thunderbird).\r\n"+
		"verzeichnis.csv listet alle Mails; pruefsummen.sha256 enthält die SHA-256-Prüfsumme jeder Datei\r\n"+
		"(prüfen z. B. mit: sha256sum -c pruefsummen.sha256).\r\n",
		name, orDash(qs.Get("from")), orDash(qs.Get("to")), time.Now().Format("2006-01-02 15:04"))
	if err != nil {
		problems = append(problems, "Export abgebrochen: "+err.Error())
	}
	if len(problems) > 0 {
		info += "\r\nPROBLEME:\r\n" + strings.Join(problems, "\r\n") + "\r\n"
	}
	if f, err := zw.Create("LIESMICH.txt"); err == nil {
		_, _ = f.Write([]byte(info))
	}
	_ = zw.Close()
}

func orDash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}

func must[T any](v T, _ error) T { return v }
