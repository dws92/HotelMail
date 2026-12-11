package web

import (
	"context"
	"errors"
	"fmt"
	"html"
	"mime"
	"net/http"
	"net/mail"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"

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
	if err == nil {
		ok, _ = auth.VerifyPassword(req.Password, u.PasswordHash())
	} else {
		auth.BurnTime(req.Password) // gleiche Antwortzeit wie bei existierendem Benutzer
	}
	if !ok || u.Disabled {
		s.ipLim.Fail(ip)
		s.userLim.Fail(userKey)
		s.st.Audit(r.Context(), 0, "login.failed", userKey, ip)
		time.Sleep(300 * time.Millisecond)
		httpError(w, http.StatusUnauthorized, "Benutzername oder Passwort falsch")
		return
	}
	s.userLim.Reset(userKey)
	if err := s.startSession(w, r, u.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), u.ID, "login", "", ip)
	writeJSON(w, map[string]any{"ok": true})
}

// startSession legt eine neue Sitzung an und setzt das Cookie.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	token, err := s.st.CreateSession(r.Context(), userID, s.clientIP(r), r.UserAgent())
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
	accs, err := s.st.Accounts(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"user": u, "accounts": accs, "defaultTheme": s.defaultTheme(r), "brand": s.brand(r.Context())})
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

const pageSize = 60

func (s *Server) handleFolderMessages(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	qs := r.URL.Query()
	msgs, next, err := s.st.ListFolder(r.Context(), id, store.ParseSort(qs.Get("sort"), qs.Get("dir")), qs.Get("after"), pageSize)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"messages": msgs, "more": next != "", "next": next})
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
	q.FolderID, _ = strconv.ParseInt(qs.Get("folder"), 10, 64)
	if acc, _ := strconv.ParseInt(qs.Get("account"), 10, 64); acc > 0 {
		q.AccountIDs = []int64{acc}
	}
	start := time.Now()
	msgs, next, err := s.st.Search(r.Context(), q, store.ParseSort(qs.Get("sort"), qs.Get("dir")), qs.Get("after"), pageSize)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"messages": msgs, "more": next != "", "next": next, "ms": time.Since(start).Milliseconds()})
}

// --- Einzelne Nachricht -------------------------------------------------------------

// loadMessage holt Metadaten aus dem Index und die vollständige Nachricht vom Server.
func (s *Server) loadMessage(ctx context.Context, id int64) (*store.Message, *store.Folder, *mailparse.Parsed, error) {
	m, err := s.st.Message(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	f, err := s.st.Folder(ctx, m.FolderID)
	if err != nil {
		return nil, nil, nil, err
	}
	if p := s.cache.get(id); p != nil {
		return m, f, p, nil
	}
	raw, err := s.pool.FetchRaw(ctx, f.AccountID, f.Name, m.UID)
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

func (s *Server) msgOr404(w http.ResponseWriter, r *http.Request) (*store.Message, *store.Folder, *mailparse.Parsed, bool) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return nil, nil, nil, false
	}
	m, f, p, err := s.loadMessage(r.Context(), id)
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
	if rk.Phish != m.Phish || rk.Spam != m.Spam {
		_ = s.st.SetRisk(r.Context(), m.ID, rk.Phish, rk.Spam)
		m.Phish, m.Spam = rk.Phish, rk.Spam
	}
	writeJSON(w, map[string]any{
		"message": m, "folder": f, "attachments": atts, "text": text,
		"references": p.References, "hasHtml": p.HTML != "",
		"trusted": s.st.IsSafeSender(r.Context(), m.FromAddr),
		"risk":    rk,
	})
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
	textOnly := r.URL.Query().Get("mode") == "text"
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
		if m.Phish >= risk.Likely {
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
	a := p.Attachments[idx]
	name := filepath.Base(strings.ReplaceAll(a.Filename, "\\", "/"))
	h := w.Header()
	// Immer als Download – nie im Browser anzeigen (HTML-Anhänge könnten sonst Skripte ausführen).
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Content-Length", strconv.Itoa(len(a.Data())))
	_, _ = w.Write(a.Data())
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
	m, err := s.st.Message(r.Context(), id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Nachricht nicht gefunden")
		return
	}
	f, err := s.st.Folder(r.Context(), m.FolderID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.pool.SetFlag(r.Context(), f.AccountID, f.Name, m.UID, req.Flag, req.Value); err != nil {
		s.internalError(w, r, err)
		return
	}
	_ = s.st.SetMessageFlag(r.Context(), id, req.Flag, req.Value)
	_ = s.st.RecountFolder(r.Context(), f.ID)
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
	m, err := s.st.Message(r.Context(), id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Nachricht nicht gefunden")
		return
	}
	src, err1 := s.st.Folder(r.Context(), m.FolderID)
	dst, err2 := s.st.Folder(r.Context(), req.FolderID)
	if err1 != nil || err2 != nil || src.AccountID != dst.AccountID || dst.NoSelect {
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

func (s *Server) moveMessage(ctx context.Context, m *store.Message, src, dst *store.Folder) error {
	if err := s.pool.Move(ctx, src.AccountID, src.Name, m.UID, dst.Name); err != nil {
		return err
	}
	_ = s.st.DeleteMessages(ctx, []int64{m.ID})
	_ = s.st.RecountFolder(ctx, src.ID)
	s.cache.drop(m.ID)
	s.syncer.Trigger() // Zielordner neu einlesen
	return nil
}

// handleDelete verschiebt in den Papierkorb; im Papierkorb wird endgültig gelöscht.
func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r, "id")
	m, err := s.st.Message(r.Context(), id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Nachricht nicht gefunden")
		return
	}
	src, err := s.st.Folder(r.Context(), m.FolderID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	trash, err := s.st.FolderBySpecialUse(r.Context(), src.AccountID, string(imap.MailboxAttrTrash), "Trash", "Papierkorb", "INBOX.Trash")
	if err == nil && trash.ID != src.ID {
		err = s.moveMessage(r.Context(), m, src, trash)
	} else {
		err = s.pool.Delete(r.Context(), src.AccountID, src.Name, m.UID)
		if err == nil {
			_ = s.st.DeleteMessages(r.Context(), []int64{m.ID})
			_ = s.st.RecountFolder(r.Context(), src.ID)
		}
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "delete", src.Name+": "+m.Subject, s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleSyncNow(w http.ResponseWriter, r *http.Request) {
	s.syncer.Trigger()
	writeJSON(w, map[string]any{"ok": true})
}

// --- Senden -------------------------------------------------------------------------

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var req struct {
		IdentityID int64  `json:"identityId"`
		To         string `json:"to"`
		Cc         string `json:"cc"`
		Bcc        string `json:"bcc"`
		Subject    string `json:"subject"`
		Body       string `json:"body"`
		ReplyToID  int64  `json:"replyToId"`
	}
	if err := readJSON(w, r, &req, 2<<20); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	ident, err := s.st.Identity(r.Context(), req.IdentityID)
	if err != nil || (ident.UserID != 0 && ident.UserID != u.ID) {
		httpError(w, http.StatusBadRequest, "Absender nicht erlaubt")
		return
	}
	d := &smtpx.Draft{
		From:          &mail.Address{Name: ident.Name, Address: ident.Email},
		Subject:       req.Subject,
		Body:          req.Body,
		SignatureHTML: mailparse.SanitizeSignature(expandSignature(ident.SignatureHTML, u)),
	}
	if ident.ReplyTo != "" {
		d.ReplyTo = &mail.Address{Address: ident.ReplyTo}
	}
	for _, f := range []struct {
		in  string
		out *[]*mail.Address
	}{{req.To, &d.To}, {req.Cc, &d.Cc}, {req.Bcc, &d.Bcc}} {
		if *f.out, err = smtpx.ParseList(f.in); err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if n := len(d.Recipients()); n == 0 || n > 100 {
		httpError(w, http.StatusBadRequest, "1 bis 100 Empfänger erlaubt")
		return
	}
	var orig *store.Message
	var origFolder *store.Folder
	if req.ReplyToID > 0 {
		if orig, err = s.st.Message(r.Context(), req.ReplyToID); err == nil {
			origFolder, _ = s.st.Folder(r.Context(), orig.FolderID)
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
	s.st.Audit(r.Context(), u.ID, "send", fmt.Sprintf("an %s: %s", strings.Join(d.Recipients(), ", "), req.Subject), s.clientIP(r))

	// Kopie in "Gesendet" ablegen und Original als beantwortet markieren.
	warn := ""
	if sent, err := s.st.FolderBySpecialUse(r.Context(), acc.ID, string(imap.MailboxAttrSent), "Sent", "Gesendet", "INBOX.Sent"); err == nil {
		if err := s.pool.Append(r.Context(), acc.ID, sent.Name, raw, []imap.Flag{imap.FlagSeen}); err != nil {
			s.log.Error("Ablage in Gesendet fehlgeschlagen", "err", err)
			warn = "Gesendet, aber Kopie konnte nicht in 'Gesendet' abgelegt werden."
		}
	}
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
	ids, err := s.st.Identities(r.Context(), u.ID, u.IsAdmin() && r.URL.Query().Get("all") == "1")
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, ids)
}

// handleIdentityPreview zeigt die Signatur so, wie sie verschickt wird.
func (s *Server) handleIdentityPreview(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	id, _ := pathID(r, "id")
	ident, err := s.st.Identity(r.Context(), id)
	if err != nil || (ident.UserID != 0 && ident.UserID != u.ID && !u.IsAdmin()) {
		httpError(w, http.StatusNotFound, "nicht gefunden")
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src data: https:; style-src 'unsafe-inline'; frame-ancestors 'self'")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!DOCTYPE html><html><head><meta charset="utf-8"><style>body{font:13px Arial,Helvetica,sans-serif;margin:6px;color:#222}p{margin:0 0 6px}</style></head><body>`)
	fmt.Fprint(w, mailparse.SanitizeSignature(expandSignature(ident.SignatureHTML, u)))
	fmt.Fprint(w, `</body></html>`)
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
	if _, err := s.st.Account(r.Context(), in.AccountID); err != nil {
		httpError(w, http.StatusBadRequest, "unbekanntes Konto")
		return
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
	if err := s.st.DeleteIdentity(r.Context(), id); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}
