package web

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"

	"hotelmail/internal/archive"
	"hotelmail/internal/auth"
	"hotelmail/internal/mailparse"
	"hotelmail/internal/risk"
	"hotelmail/internal/smtpx"
	"hotelmail/internal/store"
)

// --- Anmeldung -----------------------------------------------------------------

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &req, 4096); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if !s.passwordLoginAllowed(r.Context()) {
		httpError(w, http.StatusForbidden, "Die Anmeldung ist nur über Authelia möglich.")
		return
	}
	ip := s.clientIP(r)
	userKey := strings.ToLower(strings.TrimSpace(req.Username))
	if s.ipLim.Blocked(ip) || s.userLim.Blocked(userKey) {
		s.st.Audit(r.Context(), 0, "login.blocked", userKey, ip)
		httpError(w, http.StatusTooManyRequests, "Zu viele Fehlversuche – bitte 15 Minuten warten.")
		return
	}
	u, err := s.st.UserByName(r.Context(), userKey)
	ok := false
	if err == nil && u.PasswordHash() != "" {
		ok, _ = auth.VerifyPassword(req.Password, u.PasswordHash())
	} else { // unbekannt oder ohne Passwort (nur PIN im Hotelnetz)
		auth.BurnTime(req.Password) // gleiche Antwortzeit wie bei existierendem Benutzer
	}
	if !ok || u.Disabled {
		s.authFailed(r, "passwort", ip, userKey, s.userLim, userKey)
		s.st.Audit(r.Context(), 0, "login.failed", userKey, ip)
		time.Sleep(300 * time.Millisecond)
		httpError(w, http.StatusUnauthorized, "Benutzername oder Passwort falsch")
		return
	}
	s.userLim.Reset(userKey)
	if err := s.startSession(w, r, u.ID, false); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), u.ID, "login", "", ip)
	writeJSON(w, map[string]any{"ok": true})
}

// startSession legt eine neue Sitzung an und setzt das Cookie. local=true:
// mit PIN im Hotelnetz angemeldet (gilt nur im Hotelnetz, siehe pin.go).
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64, local bool) error {
	token, err := s.st.CreateSession(r.Context(), userID, s.clientIP(r), r.UserAgent(), local)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName(), Value: token, Path: "/",
		HttpOnly: true, Secure: s.cfg.SecureCookies, SameSite: http.SameSiteStrictMode,
	})
	return nil
}

func (s *Server) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.cfg.SecureCookies, SameSite: http.SameSiteStrictMode})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.cookieName()); err == nil {
		s.st.DeleteSession(r.Context(), c.Value)
	}
	s.clearCookie(w)
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	ctx := r.Context()
	all, err := s.st.Accounts(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	a, err := s.access(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	accs := []*store.Account{}
	for _, acc := range all {
		if a.Account(acc.ID) {
			accs = append(accs, acc)
		}
	}
	writeJSON(w, map[string]any{"user": u, "accounts": accs, "defaultTheme": s.defaultTheme(r), "brand": s.brand(ctx),
		"idle": s.idleFor(ctx, u), "ownAccounts": s.ownAccountsAllowed(ctx), "localSession": u.SessionLocal,
		"ai": s.aiConfig(ctx).Enabled})
}

// --- Ordner & Listen -------------------------------------------------------------

func pathID(r *http.Request, name string) (int64, error) {
	return strconv.ParseInt(r.PathValue(name), 10, 64)
}

func (s *Server) handleFolders(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	if a, err := s.access(r); err != nil || !a.Account(id) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	fs, err := s.st.Folders(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if fs == nil {
		fs = []*store.Folder{}
	}
	writeJSON(w, fs)
}

// handleChanges: Änderungszähler eines Postfachs. Die Oberfläche fragt ihn alle
// paar Sekunden ab und lädt Liste und Ordner nur neu, wenn er sich geändert hat.
func (s *Server) handleChanges(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	if a, err := s.access(r); err != nil || !a.Account(id) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	writeJSON(w, map[string]any{"gen": strconv.FormatUint(s.syncer.Changes(id), 10)})
}

const pageSize = 60

func (s *Server) handleFolderMessages(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	a, err := s.access(r)
	if err != nil || !a.Folder(id) {
		httpError(w, http.StatusNotFound, "Ordner nicht gefunden")
		return
	}
	qs := r.URL.Query()
	msgs, next, err := s.st.ListFolder(r.Context(), id, store.ParseSort(qs.Get("sort"), qs.Get("dir")), qs.Get("after"), pageSize)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"messages": visible(a, msgs), "more": next != "", "next": next})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	raw := qs.Get("q")
	if len(raw) > 500 {
		httpError(w, http.StatusBadRequest, "Suchanfrage zu lang")
		return
	}
	q := store.ParseQuery(raw)
	if q.IsEmpty() {
		writeJSON(w, map[string]any{"messages": []any{}, "more": false})
		return
	}
	a, err := s.access(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// nur in erlaubten Postfächern suchen
	q.FolderID, _ = strconv.ParseInt(qs.Get("folder"), 10, 64)
	if q.FolderID != 0 && !a.Folder(q.FolderID) {
		q.FolderID = -1
	}
	q.AccountIDs = a.AccountIDs()
	if acc, _ := strconv.ParseInt(qs.Get("account"), 10, 64); acc > 0 {
		q.AccountIDs = []int64{acc}
		if !a.Account(acc) {
			q.AccountIDs = nil
		}
	}
	if len(q.AccountIDs) == 0 || q.FolderID == -1 {
		writeJSON(w, map[string]any{"messages": []any{}, "more": false})
		return
	}
	start := time.Now()
	msgs, next, err := s.st.Search(r.Context(), q, store.ParseSort(qs.Get("sort"), qs.Get("dir")), qs.Get("after"), pageSize)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"messages": visible(a, msgs), "more": next != "", "next": next, "ms": time.Since(start).Milliseconds()})
}

// --- Einzelne Nachricht -------------------------------------------------------------

// loadMessage holt Metadaten aus dem Index und die vollständige Nachricht vom Server.
func (s *Server) loadMessage(r *http.Request, id int64) (*store.Message, *store.Folder, *mailparse.Parsed, error) {
	ctx := r.Context()
	m, f, err := s.allowedMessage(r, id)
	if err != nil {
		return nil, nil, nil, err
	}
	if p := s.cache.get(id); p != nil {
		return m, f, p, nil
	}
	raw, err := s.rawMessage(ctx, m, f, "geoeffnet")
	if err != nil {
		return nil, nil, nil, err
	}
	p, err := mailparse.Parse(raw)
	if err != nil {
		return nil, nil, nil, err
	}
	s.cache.put(id, p, len(raw))
	return m, f, p, nil
}

// rawMessage liefert die Originalmail: aus dem Archiv auf diesem Server, sonst
// vom Mailserver – dann wird sie dabei gleich archiviert.
func (s *Server) rawMessage(ctx context.Context, m *store.Message, f *store.Folder, source string) ([]byte, error) {
	arc := s.archive()
	if arc != nil && m.ArchiveID != 0 {
		if e, err := s.st.ArchiveEntry(ctx, m.ArchiveID); err == nil {
			raw, err := arc.Raw(e.SHA256)
			if err == nil {
				return raw, nil
			}
			s.log.Error("Archivkopie nicht lesbar – lade vom Mailserver", "archiv", m.ArchiveID, "err", err)
		}
	}
	raw, err := s.pool.FetchRaw(ctx, f.AccountID, f.Name, m.UID)
	if err != nil {
		return nil, err
	}
	if arc != nil && m.ArchiveID == 0 && f.SpecialUse != string(imap.MailboxAttrDrafts) {
		if err := s.archiveRaw(ctx, m, f, raw, source); err != nil {
			s.log.Error("Archivieren fehlgeschlagen", "err", err)
		}
	}
	return raw, nil
}

// archiveRaw legt eine Mail aus dem Postfach im Archiv ab und vermerkt das im Index.
func (s *Server) archiveRaw(ctx context.Context, m *store.Message, f *store.Folder, raw []byte, source string) error {
	acc, err := s.st.Account(ctx, f.AccountID)
	if err != nil {
		return err
	}
	id, err := s.archive().Put(ctx, raw, archive.Meta{AccountID: acc.ID, AccountName: acc.Name, OwnerID: acc.OwnerID,
		Folder: f.Name, Source: source, Msg: m})
	if err != nil {
		return err
	}
	m.ArchiveID = id
	return s.st.LinkArchive(ctx, m.ID, id)
}

// ensureArchived: Bevor HotelMail eine Mail vom Mailserver entfernt, muss sie im Archiv liegen.
func (s *Server) ensureArchived(ctx context.Context, m *store.Message, f *store.Folder) error {
	arc := s.archive()
	if arc == nil {
		return errors.New("Archiv ist nicht eingerichtet")
	}
	if m.ArchiveID != 0 {
		if e, err := s.st.ArchiveEntry(ctx, m.ArchiveID); err == nil {
			if _, err := arc.Raw(e.SHA256); err == nil {
				return nil
			}
		}
	}
	raw, err := s.pool.FetchRaw(ctx, f.AccountID, f.Name, m.UID)
	if err != nil {
		return err
	}
	return s.archiveRaw(ctx, m, f, raw, "loeschen")
}

func (s *Server) msgOr404(w http.ResponseWriter, r *http.Request) (*store.Message, *store.Folder, *mailparse.Parsed, bool) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return nil, nil, nil, false
	}
	m, f, p, err := s.loadMessage(r, id)
	if errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusNotFound, "Nachricht nicht gefunden")
		return nil, nil, nil, false
	}
	if err != nil {
		s.internalError(w, r, err)
		return nil, nil, nil, false
	}
	return m, f, p, true
}

func (s *Server) handleMessage(w http.ResponseWriter, r *http.Request) {
	m, f, p, ok := s.msgOr404(w, r)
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
	// Vollständige Spam-/Phishing-Einschätzung (mit Links und allen Anhängen)
	names := make([]string, 0, len(p.Attachments))
	for _, a := range p.Attachments {
		names = append(names, a.Filename)
	}
	rk := risk.Analyze(risk.Input{FromName: m.FromName, FromAddr: m.FromAddr, Subject: m.Subject, Text: text,
		HTML: p.HTML, Attachments: names, H: p.RiskHeaders})
	trusted := s.st.IsSafeSender(r.Context(), m.FromAddr)
	trustRisk(&rk, trusted)
	if rk.Phish != m.Phish || rk.Spam != m.Spam {
		_ = s.st.SetRisk(r.Context(), m.ID, rk.Phish, rk.Spam)
		m.Phish, m.Spam = rk.Phish, rk.Spam
	}
	// Eigene Postfächer haben keine Team-Funktionen (Notizen, Zuweisung)
	acc, _ := s.access(r)
	writeJSON(w, map[string]any{
		"personal": acc != nil && acc.PersonalFolder(f.ID),
		"message":  m, "folder": f, "attachments": atts, "text": text,
		"references": p.References, "hasHtml": p.HTML != "",
		"trusted": trusted,
		"risk":    rk,
		"replyTo": replyToList(p.RiskHeaders.ReplyTo, m.FromAddr),
	})
}

// replyAddr ist eine Antwortadresse aus dem Kopf „Reply-To“.
type replyAddr struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Foreign bool   `json:"foreign"` // andere Domain als der Absender (Warnhinweis)
}

// replyToList liest „Reply-To“: dorthin geht eine Antwort statt an den Absender.
// Höchstens 10 Adressen; ist nur der Absender selbst eingetragen, bleibt die Liste leer.
func replyToList(header, from string) []replyAddr {
	out := []replyAddr{}
	header = strings.TrimSpace(header)
	if header == "" {
		return out
	}
	list, err := mailparse.ParseAddressList(header)
	if err != nil {
		return out
	}
	from = strings.ToLower(from)
	fromDom := from[strings.LastIndex(from, "@")+1:]
	same := true
	for _, a := range list {
		addr := strings.ToLower(a.Address)
		if addr == "" || !strings.Contains(addr, "@") || len(out) >= 10 {
			continue
		}
		dom := addr[strings.LastIndex(addr, "@")+1:]
		same = same && addr == from
		out = append(out, replyAddr{Name: strings.TrimSpace(a.Name), Address: a.Address,
			Foreign: dom != fromDom && !strings.HasSuffix(dom, "."+fromDom) && !strings.HasSuffix(fromDom, "."+dom)})
	}
	if same {
		return []replyAddr{}
	}
	return out
}

// handleMessageBody liefert den Mailinhalt als eigenes Dokument für ein
// <iframe sandbox>. Eigene, sehr strenge CSP: keine Skripte; externe Bilder
// (Tracking-Pixel!) nur, wenn der Benutzer sie ausdrücklich lädt.
func (s *Server) handleMessageBody(w http.ResponseWriter, r *http.Request) {
	m, _, p, ok := s.msgOr404(w, r)
	if !ok {
		return
	}
	img := "data:"
	// Externe Bilder: auf ausdrücklichen Klick oder bei sicheren Absendern (wie Outlook)
	// Bei Phishing-Verdacht keine automatischen Bilder, auch nicht für "sichere" Absender
	// (der Name kann gefälscht sein).
	if r.URL.Query().Get("images") == "1" || (s.st.IsSafeSender(r.Context(), m.FromAddr) && m.Phish < risk.Suspicious) {
		img = "data: https: http:"
	}
	writeMailDoc(w, p, img, r.URL.Query().Get("mode") == "text", m.Phish)
}

// writeMailDoc gibt eine Mail als eigenes, abgeschottetes Dokument aus (für <iframe sandbox>).
func writeMailDoc(w http.ResponseWriter, p *mailparse.Parsed, img string, textOnly bool, phish int) {
	h := w.Header()
	h.Set("Content-Security-Policy", "sandbox allow-popups allow-popups-to-escape-sandbox; default-src 'none'; img-src "+img+
		"; style-src 'unsafe-inline'; font-src data:; frame-ancestors 'self'")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!DOCTYPE html><html><head><meta charset="utf-8"><base target="_blank">`+
		`<style>body{font-family:system-ui,Arial,sans-serif;font-size:14px;margin:12px;color:#222;word-wrap:break-word}`+
		`pre.hm-plain{white-space:pre-wrap;font-family:inherit}img{max-width:100%;height:auto}blockquote{border-left:3px solid #ccc;margin-left:0;padding-left:10px;color:#555}</style>`+
		`</head><body>`)
	if textOnly {
		t := p.Text
		if t == "" {
			t = mailparse.HTMLToText(p.HTML)
		}
		if phish >= risk.Likely {
			// Phishing-Verdacht: Adressen nur als Text, nicht anklickbar
			fmt.Fprint(w, `<pre class="hm-plain">`+html.EscapeString(t)+`</pre>`)
		} else {
			fmt.Fprint(w, (&mailparse.Parsed{Text: t}).SafeHTML())
		}
	} else {
		fmt.Fprint(w, p.SafeHTML())
	}
	fmt.Fprint(w, `</body></html>`)
}

// handleForward liefert den Inhalt einer Mail als bearbeitbares HTML zum
// Weiterleiten (Formatierung und eingebettete Bilder bleiben erhalten).
// Externe Bilder nur nach den gleichen Regeln wie in der Anzeige.
func (s *Server) handleForward(w http.ResponseWriter, r *http.Request) {
	m, _, p, ok := s.msgOr404(w, r)
	if !ok {
		return
	}
	remote := r.URL.Query().Get("images") == "1" || (s.st.IsSafeSender(r.Context(), m.FromAddr) && m.Phish < risk.Suspicious)
	writeJSON(w, map[string]any{"html": p.ForwardHTML(remote)})
}

func (s *Server) handleAttachment(w http.ResponseWriter, r *http.Request) {
	_, _, p, ok := s.msgOr404(w, r)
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

// --- Aktionen -----------------------------------------------------------------------

func (s *Server) handleFlag(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	var req struct {
		Flag  string `json:"flag"`
		Value bool   `json:"value"`
	}
	if err := readJSON(w, r, &req, 1024); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	m, f, err := s.allowedMessage(r, id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Nachricht nicht gefunden")
		return
	}
	if err := s.pool.SetFlag(r.Context(), f.AccountID, f.Name, m.UID, req.Flag, req.Value); err != nil {
		s.internalError(w, r, err)
		return
	}
	_ = s.st.SetMessageFlag(r.Context(), id, req.Flag, req.Value)
	_ = s.st.RecountFolder(r.Context(), f.ID)
	s.syncer.MarkChanged(f.AccountID)
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleMove(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	var req struct {
		FolderID int64 `json:"folderId"`
	}
	if err := readJSON(w, r, &req, 1024); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	m, src, err := s.allowedMessage(r, id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Nachricht nicht gefunden")
		return
	}
	dst, err2 := s.st.Folder(r.Context(), req.FolderID)
	if err2 != nil || src.AccountID != dst.AccountID || dst.NoSelect {
		httpError(w, http.StatusBadRequest, "ungültiger Zielordner")
		return
	}
	if err := s.moveMessage(r.Context(), m, src, dst); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "move", fmt.Sprintf("%s -> %s: %s", src.Name, dst.Name, m.Subject), s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}

// slowIMAP schreibt ins Protokoll, wenn eine Aktion am Mailserver auffällig lange dauert
// (zur Fehlersuche, z. B. abgerissene Verbindung oder langsamer Server).
func (s *Server) slowIMAP(what string, start time.Time) {
	if d := time.Since(start); d > 2*time.Second {
		s.log.Warn("HotelMail: Mailserver antwortet langsam", "aktion", what, "dauer", d.Round(100*time.Millisecond).String())
	}
}

func (s *Server) moveMessage(ctx context.Context, m *store.Message, src, dst *store.Folder) error {
	defer s.slowIMAP("verschieben", time.Now())
	if err := s.pool.Move(ctx, src.AccountID, src.Name, m.UID, dst.Name); err != nil {
		return err
	}
	_ = s.st.DeleteMessages(ctx, []int64{m.ID})
	_ = s.st.RecountFolder(ctx, src.ID)
	s.cache.drop(m.ID)
	s.syncer.MarkChanged(src.AccountID)
	s.syncer.Trigger() // Zielordner neu einlesen
	return nil
}

// handleDelete verschiebt in den Papierkorb; im Papierkorb wird endgültig gelöscht.
func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	m, src, err := s.allowedMessage(r, id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Nachricht nicht gefunden")
		return
	}
	trash, err := s.st.FolderBySpecialUse(r.Context(), src.AccountID, string(imap.MailboxAttrTrash), "Trash", "Papierkorb", "INBOX.Trash")
	toTrash := err == nil && trash.ID != src.ID
	if toTrash {
		err = s.moveMessage(r.Context(), m, src, trash)
	} else {
		// Endgültig aus dem Postfach entfernen – aber nie, ohne dass die Mail im Archiv liegt.
		if aerr := s.ensureArchived(r.Context(), m, src); aerr != nil {
			s.log.Error("Löschen abgelehnt: Mail konnte nicht archiviert werden", "err", aerr)
			httpError(w, http.StatusConflict, "Die Mail konnte nicht archiviert werden und wurde deshalb nicht gelöscht: "+aerr.Error())
			return
		}
		start := time.Now()
		err = s.pool.Delete(r.Context(), src.AccountID, src.Name, m.UID)
		s.slowIMAP("löschen", start)
		if err == nil {
			_ = s.st.DeleteMessages(r.Context(), []int64{m.ID})
			_ = s.st.RecountFolder(r.Context(), src.ID)
			s.syncer.MarkChanged(src.AccountID)
		}
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if toTrash {
		s.st.Audit(r.Context(), userFrom(r).ID, "delete", src.Name+": "+m.Subject, s.clientIP(r))
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "delete.final", fmt.Sprintf("%s: %s (Archiv %d)", src.Name, m.Subject, m.ArchiveID), s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true, "archived": true})
}

func (s *Server) handleSyncNow(w http.ResponseWriter, r *http.Request) {
	s.syncer.RetryNow()
	writeJSON(w, map[string]any{"ok": true})
}

// --- Senden -------------------------------------------------------------------------

// composeReq ist der Inhalt des Verfassen-Fensters (Senden und Entwurf speichern).
type composeReq struct {
	IdentityID int64  `json:"identityId"`
	To         string `json:"to"`
	Cc         string `json:"cc"`
	Bcc        string `json:"bcc"`
	Subject    string `json:"subject"`
	Body       string `json:"body"`
	HTML       string `json:"html"` // aus dem Editor; hat Vorrang vor body
	ReplyToID  int64  `json:"replyToId"`
	// SigInline: die Signatur steht im Editor (Marke smtpx.SignatureMark). Fehlt die
	// Marke dann, hat der Benutzer sie gelöscht – außer bei erzwungener Firmensignatur.
	SigInline bool `json:"sigInline"`
	// SigIdentityID: Signatur eines anderen erlaubten Absenders (0 = die des Absenders)
	SigIdentityID int64 `json:"sigIdentityId"`
	// SigHTML: die Signatur, wie sie im Text steht (vom Benutzer geändert);
	// leer = unverändert. Bei erzwungener Firmensignatur ignoriert.
	SigHTML     string       `json:"sigHtml"`
	Attachments []uploadFile `json:"attachments"`
	ForwardID   int64        `json:"forwardId"`   // weitergeleitete Mail …
	ForwardAtts []int        `json:"forwardAtts"` // … und welche ihrer Anhänge mitgehen
	// Entwurf, aus dem die Mail entsteht: gespeicherter Entwurf von HotelMail
	// und/oder eine Mail im Ordner „Entwürfe“ (z. B. aus Outlook)
	DraftID        int64 `json:"draftId"`
	DraftMessageID int64 `json:"draftMessageId"`
}

// composed ist eine aus dem Verfassen-Fenster gebaute Mail.
type composed struct {
	d          *smtpx.Draft
	ident      *store.Identity
	files      []smtpx.File
	orig       *store.Message // beantwortete Mail
	origFolder *store.Folder
}

// buildCompose prüft Absender, Empfänger und Anhänge. Fehlertexte gehen an den
// Benutzer (400). Beim Entwurf dürfen Empfänger fehlen oder noch unvollständig sein.
func (s *Server) buildCompose(r *http.Request, req *composeReq, draft bool) (*composed, error) {
	u := userFrom(r)
	ident, err := s.st.Identity(r.Context(), req.IdentityID)
	if err != nil || !s.identityAllowed(r, ident) {
		return nil, errors.New("Absender nicht erlaubt")
	}
	d := &smtpx.Draft{
		From:          &mail.Address{Name: ident.Name, Address: ident.Email},
		Subject:       req.Subject,
		Body:          req.Body,
		SignatureHTML: mailparse.SanitizeSignature(s.expandSig(r.Context(), s.signatureOf(r.Context(), ident), u)),
		IsDraft:       draft,
	}
	if req.SigIdentityID > 0 && req.SigIdentityID != ident.ID {
		other, err := s.st.Identity(r.Context(), req.SigIdentityID)
		if err != nil || !s.identityAllowed(r, other) {
			return nil, errors.New("Signatur nicht erlaubt")
		}
		d.SignatureHTML = mailparse.SanitizeSignature(s.expandSig(r.Context(), s.signatureOf(r.Context(), other), u))
	}
	if strings.TrimSpace(req.HTML) != "" {
		d.HTML = mailparse.SanitizeCompose(req.HTML)
		d.Body = mailparse.ComposeText(d.HTML)
	}
	if req.SigInline && s.st.Setting(r.Context(), SettingSignatureForce) != "1" {
		if !strings.Contains(d.HTML, smtpx.SignatureMark) {
			d.SignatureHTML = "" // im Editor entfernt
		} else if strings.TrimSpace(req.SigHTML) != "" {
			d.SignatureHTML = mailparse.SanitizeSignature(req.SigHTML) // im Text geändert
		}
	}
	files, err := s.sendFiles(r, req.Attachments, req.ForwardID, req.ForwardAtts)
	if err != nil {
		return nil, err
	}
	d.Attachments = files
	if ident.ReplyTo != "" {
		d.ReplyTo = &mail.Address{Address: ident.ReplyTo}
	}
	for _, f := range []struct {
		in  string
		out *[]*mail.Address
	}{{req.To, &d.To}, {req.Cc, &d.Cc}, {req.Bcc, &d.Bcc}} {
		if *f.out, err = smtpx.ParseList(f.in); err != nil {
			if !draft {
				return nil, err
			}
			*f.out = nil // im Entwurf darf eine Adresse noch halb getippt sein
		}
	}
	if n := len(d.Recipients()); (!draft && n == 0) || n > 100 {
		return nil, errors.New("1 bis 100 Empfänger erlaubt")
	}
	c := &composed{d: d, ident: ident, files: files}
	if req.ReplyToID > 0 {
		if orig, origFolder, err := s.allowedMessage(r, req.ReplyToID); err == nil {
			c.orig, c.origFolder = orig, origFolder
			if orig.MessageID != "" {
				d.InReplyTo = orig.MessageID
				refs := orig.References
				if refs == "" && orig.InReplyTo != "" {
					refs = "<" + orig.InReplyTo + ">"
				}
				d.References = strings.TrimSpace(refs + " <" + orig.MessageID + ">")
			}
		}
	}
	return c, nil
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var req composeReq
	if err := readJSON(w, r, &req, maxSendRequest); err != nil { // Platz für Bilder und Anhänge
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	c, err := s.buildCompose(r, &req, false)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	d, ident, files, orig, origFolder := c.d, c.ident, c.files, c.orig, c.origFolder
	raw, _, err := smtpx.Build(d)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	acc, err := s.st.Account(r.Context(), ident.AccountID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := smtpx.Send(acc, s.box, s.cfg.AllowInsecure, ident.Email, d.Recipients(), raw); err != nil {
		s.log.Error("Versand fehlgeschlagen", "err", err)
		httpError(w, http.StatusBadGateway, "Versand fehlgeschlagen: "+err.Error())
		return
	}
	att := ""
	if len(files) > 0 {
		att = fmt.Sprintf(" (%d Anhänge)", len(files))
	}
	s.st.Audit(r.Context(), u.ID, "send", fmt.Sprintf("an %s: %s%s", strings.Join(d.Recipients(), ", "), req.Subject, att), s.clientIP(r))
	// Ausgehende Mail sofort archivieren (auch wenn die Ablage in „Gesendet“ scheitert)
	if arc := s.archive(); arc != nil {
		if _, err := arc.Put(r.Context(), raw, archive.Meta{AccountID: acc.ID, AccountName: acc.Name, OwnerID: acc.OwnerID,
			Folder: "(versendet)", Source: "versand"}); err != nil {
			s.log.Error("Archivieren der gesendeten Mail fehlgeschlagen", "err", err)
		}
	}

	// Kopie in "Gesendet" ablegen und Original als beantwortet markieren.
	warn := ""
	if sent, err := s.st.FolderBySpecialUse(r.Context(), acc.ID, string(imap.MailboxAttrSent), "Sent", "Gesendet", "INBOX.Sent"); err == nil {
		if err := s.pool.Append(r.Context(), acc.ID, sent.Name, raw, []imap.Flag{imap.FlagSeen}); err != nil {
			s.log.Error("Ablage in Gesendet fehlgeschlagen", "err", err)
			warn = "Gesendet, aber Kopie konnte nicht in 'Gesendet' abgelegt werden."
		}
	}
	s.dropDrafts(r, req.DraftID, req.DraftMessageID)
	if orig != nil && origFolder != nil {
		if err := s.pool.SetFlag(r.Context(), origFolder.AccountID, origFolder.Name, orig.UID, "answered", true); err == nil {
			_ = s.st.SetMessageFlag(r.Context(), orig.ID, "answered", true)
		}
	}
	s.syncer.Trigger()
	writeJSON(w, map[string]any{"ok": true, "warning": warn})
}

// expandSignature ersetzt Platzhalter wie {{name}} durch Benutzerdaten.
// Platzhalter: {{name}}, {{position}}, {{telefon}}, {{email}}, {{benutzer}}
func expandSignature(sig string, u *store.User) string {
	return strings.NewReplacer(
		"{{name}}", htmlEsc(u.DisplayName),
		"{{position}}", htmlEsc(u.Position),
		"{{telefon}}", htmlEsc(u.Phone),
		"{{email}}", htmlEsc(u.Email),
		"{{benutzer}}", htmlEsc(u.Username),
	).Replace(sig)
}

func htmlEsc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// --- Identitäten ------------------------------------------------------------------

func (s *Server) handleIdentities(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	all := u.IsAdmin() && r.URL.Query().Get("all") == "1"
	s.ensureIdentities(r)
	ids, err := s.st.Identities(r.Context(), u.ID, all)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := []*store.Identity{}
	for _, i := range ids {
		// Verwaltung: alle Absender der Firmenpostfächer; sonst nur, was man benutzen darf
		if (all && s.companyAccount(r, i.AccountID)) || s.identityAllowed(r, i) {
			out = append(out, i)
		}
	}
	writeJSON(w, out)
}

// ensureIdentities legt für erlaubte Postfächer ohne jeden Absender einen an
// (Name und Adresse des Postfachs). Sonst fehlt z. B. beim allgemeinen Postfach
// der Absender, und man antwortet versehentlich aus einem anderen Postfach.
func (s *Server) ensureIdentities(r *http.Request) {
	ctx := r.Context()
	accs, err := s.st.Accounts(ctx)
	if err != nil {
		return
	}
	ids, err := s.st.Identities(ctx, 0, true)
	if err != nil {
		return
	}
	has := map[int64]bool{}
	for _, i := range ids {
		has[i.AccountID] = true
	}
	for _, a := range accs {
		if has[a.ID] || !s.accountAllowed(r, a.ID) {
			continue
		}
		email := strings.TrimSpace(a.Email)
		if email == "" && strings.Contains(a.IMAPUser, "@") {
			email = a.IMAPUser
		}
		addr, err := mail.ParseAddress(email)
		if err != nil {
			continue
		}
		name := a.Name
		if a.OwnerID != 0 {
			if o, err := s.st.UserByID(ctx, a.OwnerID); err == nil {
				name = o.DisplayName
			}
		}
		_ = s.st.SaveIdentity(ctx, &store.Identity{AccountID: a.ID, UserID: a.OwnerID, Name: name, Email: addr.Address, IsDefault: true})
	}
}

// handleIdentityPreview zeigt die Signatur so, wie sie verschickt wird.
func (s *Server) handleIdentityPreview(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	id, _ := pathID(r, "id")
	ident, err := s.st.Identity(r.Context(), id)
	if err != nil || !(s.identityAllowed(r, ident) || (u.IsAdmin() && s.companyAccount(r, ident.AccountID))) {
		httpError(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	writeSignaturePreview(w, s.expandSig(r.Context(), s.signatureOf(r.Context(), ident), u))
}

// handleIdentitySignature liefert die fertige Signatur (Platzhalter ersetzt, bereinigt)
// zum Einsetzen in den Editor – wie in Outlook zwischen eigenem Text und Zitat.
func (s *Server) handleIdentitySignature(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	ident, err := s.st.Identity(r.Context(), id)
	if err != nil || !s.identityAllowed(r, ident) {
		httpError(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	html := mailparse.SanitizeSignature(s.expandSig(r.Context(), s.signatureOf(r.Context(), ident), userFrom(r)))
	// locked: Firmensignatur ist erzwungen und im Text nicht änderbar
	writeJSON(w, map[string]any{"html": html, "mark": smtpx.SignatureMark, "locked": s.st.Setting(r.Context(), SettingSignatureForce) == "1"})
}

func (s *Server) handleSaveIdentity(w http.ResponseWriter, r *http.Request) {
	var in store.Identity
	if err := readJSON(w, r, &in, 3<<20); err != nil { // Signatur darf Bilder (Logo) enthalten
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	addr, err := mail.ParseAddress(in.Email)
	if err != nil || strings.TrimSpace(in.Name) == "" {
		httpError(w, http.StatusBadRequest, "Name und gültige E-Mail-Adresse erforderlich")
		return
	}
	in.Email = addr.Address
	if in.ReplyTo != "" {
		if a, err := mail.ParseAddress(in.ReplyTo); err == nil {
			in.ReplyTo = a.Address
		} else {
			httpError(w, http.StatusBadRequest, "ungültige Antwort-an-Adresse")
			return
		}
	}
	// Verwaltung: nur Absender von Firmenpostfächern (eigene Postfächer pflegt der Mitarbeiter selbst)
	if !s.companyAccount(r, in.AccountID) {
		httpError(w, http.StatusBadRequest, "unbekanntes Konto")
		return
	}
	if in.ID != 0 {
		if old, err := s.st.Identity(r.Context(), in.ID); err != nil || !s.companyAccount(r, old.AccountID) {
			httpError(w, http.StatusNotFound, "Absender nicht gefunden")
			return
		}
	}
	in.SignatureHTML = mailparse.SanitizeSignature(in.SignatureHTML)
	if err := s.st.SaveIdentity(r.Context(), &in); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "identity.save", in.Email, s.clientIP(r))
	writeJSON(w, in)
}

func (s *Server) handleDeleteIdentity(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	if old, err := s.st.Identity(r.Context(), id); err != nil || !s.companyAccount(r, old.AccountID) {
		httpError(w, http.StatusNotFound, "Absender nicht gefunden")
		return
	}
	if err := s.st.DeleteIdentity(r.Context(), id); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func writeSignaturePreview(w http.ResponseWriter, sig string) {
	h := w.Header()
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src data: https:; style-src 'unsafe-inline'; frame-ancestors 'self'")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!DOCTYPE html><html><head><meta charset="utf-8"><style>body{font:13px Arial,Helvetica,sans-serif;margin:6px;color:#222}p{margin:0 0 6px}</style></head><body>`)
	fmt.Fprint(w, mailparse.SanitizeSignature(sig))
	fmt.Fprint(w, `</body></html>`)
}
