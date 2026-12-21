package web

// Entwürfe: Mails vorbereiten und später fertig schreiben.
//
// Ein Entwurf liegt an zwei Stellen: als normale Mail im Ordner „Entwürfe“ des
// Postfachs (damit ihn alle mit Zugriff sehen, auch in Outlook oder auf dem
// Handy) und vollständig – mit Signaturstelle und Anhängen – verschlüsselt in
// HotelMail. Beim Speichern ersetzt die neue Kopie die alte; nach dem Senden
// verschwindet der Entwurf. Entwürfe aus anderen Programmen lassen sich
// ebenfalls weiterbearbeiten.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"html"
	"net/http"
	"strings"

	"github.com/emersion/go-imap/v2"

	"hotelmail/internal/smtpx"
	"hotelmail/internal/store"
)

// draftData ist der gespeicherte Stand des Verfassen-Fensters.
type draftData struct {
	IdentityID  int64        `json:"identityId"`
	To          string       `json:"to"`
	Cc          string       `json:"cc"`
	Bcc         string       `json:"bcc"`
	Subject     string       `json:"subject"`
	HTML        string       `json:"html"` // bereinigt, Signaturstelle als smtpx.SignatureMark
	ReplyToID   int64        `json:"replyToId"`
	SigIdentity int64        `json:"sigIdentityId,omitempty"`
	SigHTML     string       `json:"sigHtml,omitempty"` // im Text geänderte Signatur
	Attachments []uploadFile `json:"attachments"`
}

type draftFile struct {
	Name string `json:"name"`
	Size int    `json:"size"`
	Data string `json:"data"` // Base64
}

// draftOut geht an das Verfassen-Fenster.
type draftOut struct {
	DraftID        int64       `json:"draftId"`
	DraftMessageID int64       `json:"draftMessageId"`
	IdentityID     int64       `json:"identityId"`
	To             string      `json:"to"`
	Cc             string      `json:"cc"`
	Bcc            string      `json:"bcc"`
	Subject        string      `json:"subject"`
	HTML           string      `json:"html"`
	ReplyToID      int64       `json:"replyToId"`
	SigIdentityID  int64       `json:"sigIdentityId"`
	SigHTML        string      `json:"sigHtml,omitempty"`
	Attachments    []draftFile `json:"attachments"`
	Mark           string      `json:"mark"`
}

func (s *Server) draftsFolder(ctx context.Context, accountID int64) (*store.Folder, error) {
	return s.st.FolderBySpecialUse(ctx, accountID, string(imap.MailboxAttrDrafts), "Drafts", "Entwürfe", "INBOX.Drafts", "INBOX.Entwürfe")
}

// handleSaveDraft speichert den Entwurf (neu oder als Ersatz für den bisherigen).
func (s *Server) handleSaveDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(r)
	var req composeReq
	if err := readJSON(w, r, &req, maxSendRequest); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	var old *store.ComposeDraft
	if req.DraftID > 0 {
		var err error
		if old, err = s.st.ComposeDraft(ctx, req.DraftID); err != nil || !s.accountAllowed(r, old.AccountID) {
			httpError(w, http.StatusNotFound, "Entwurf nicht gefunden – bitte neu speichern")
			return
		}
	}
	c, err := s.buildCompose(r, &req, true)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := s.draftsFolder(ctx, c.ident.AccountID)
	if err != nil {
		httpError(w, http.StatusBadRequest, "Das Postfach hat keinen Ordner „Entwürfe“.")
		return
	}
	raw, msgID, err := smtpx.Build(c.d)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	data := draftData{IdentityID: c.ident.ID, To: req.To, Cc: req.Cc, Bcc: req.Bcc, Subject: req.Subject,
		HTML: c.d.HTML, ReplyToID: req.ReplyToID, SigIdentity: req.SigIdentityID}
	if c.d.SignatureHTML == "" {
		data.HTML = strings.ReplaceAll(data.HTML, smtpx.SignatureMark, "") // Signatur bewusst entfernt
	} else if strings.TrimSpace(req.SigHTML) != "" && s.st.Setting(r.Context(), SettingSignatureForce) != "1" {
		data.SigHTML = c.d.SignatureHTML
	}
	// Weitergeleitete Anhänge gehen in den Entwurf über – er braucht die Originalmail dann nicht mehr
	for _, f := range c.files {
		data.Attachments = append(data.Attachments, uploadFile{Name: f.Name, Data: base64.StdEncoding.EncodeToString(f.Data)})
	}
	js, err := json.Marshal(data)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.pool.Append(ctx, folder.AccountID, folder.Name, raw, []imap.Flag{imap.FlagDraft, imap.FlagSeen}); err != nil {
		s.log.Error("Entwurf nicht abgelegt", "err", err)
		httpError(w, http.StatusBadGateway, "Entwurf konnte nicht im Postfach gespeichert werden: "+err.Error())
		return
	}
	d := &store.ComposeDraft{AccountID: folder.AccountID, UserID: u.ID, MessageKey: msgID, Data: string(js)}
	if old != nil {
		d.ID = old.ID
	}
	if err := s.st.SaveComposeDraft(ctx, d); err != nil {
		s.internalError(w, r, err)
		return
	}
	// alte Kopie(n) entfernen – erst jetzt, damit nie beide fehlen
	if old != nil && old.MessageKey != "" && old.MessageKey != msgID {
		s.deleteDraftCopy(ctx, old.AccountID, old.MessageKey)
	}
	if req.DraftMessageID > 0 {
		s.dropDraftMessage(r, req.DraftMessageID, d.ID)
	}
	s.syncer.Trigger()
	writeJSON(w, map[string]any{"ok": true, "draftId": d.ID})
}

// handleOpenDraft liefert eine Mail aus „Entwürfe“ zum Weiterschreiben.
func (s *Server) handleOpenDraft(w http.ResponseWriter, r *http.Request) {
	m, f, p, ok := s.msgOr404(w, r)
	if !ok {
		return
	}
	if f.SpecialUse != string(imap.MailboxAttrDrafts) {
		httpError(w, http.StatusBadRequest, "Das ist kein Entwurf.")
		return
	}
	out := draftOut{DraftMessageID: m.ID, Mark: smtpx.SignatureMark, Attachments: []draftFile{}}
	if d, err := s.st.ComposeDraftByKey(r.Context(), f.AccountID, m.MessageID); err == nil {
		var data draftData
		if err := json.Unmarshal([]byte(d.Data), &data); err == nil && d.Data != "" {
			out.DraftID, out.IdentityID, out.To, out.Cc, out.Bcc = d.ID, data.IdentityID, data.To, data.Cc, data.Bcc
			out.Subject, out.HTML, out.ReplyToID, out.SigIdentityID = data.Subject, data.HTML, data.ReplyToID, data.SigIdentity
			out.SigHTML = data.SigHTML
			for _, a := range data.Attachments {
				out.Attachments = append(out.Attachments, draftFile{Name: a.Name, Size: base64.StdEncoding.DecodedLen(len(a.Data)) - strings.Count(a.Data, "="), Data: a.Data})
			}
			writeJSON(w, out)
			return
		}
	}
	// Entwurf aus einem anderen Programm: Inhalt der Mail übernehmen
	out.To, out.Cc, out.Subject = m.To, m.Cc, m.Subject
	if ids, err := s.st.Identities(r.Context(), userFrom(r).ID, false); err == nil {
		for _, i := range ids {
			if i.AccountID == f.AccountID && strings.EqualFold(i.Email, m.FromAddr) && s.identityAllowed(r, i) {
				out.IdentityID = i.ID
				break
			}
		}
	}
	if out.HTML = p.ForwardHTML(false); out.HTML == "" {
		out.HTML = strings.ReplaceAll(html.EscapeString(p.Text), "\n", "<br>")
	}
	for _, a := range p.Attachments {
		if !a.Inline {
			out.Attachments = append(out.Attachments, draftFile{Name: a.Filename, Size: len(a.Data()), Data: base64.StdEncoding.EncodeToString(a.Data())})
		}
	}
	writeJSON(w, out)
}

// handleDeleteDraft verwirft einen Entwurf (gespeichert und/oder in „Entwürfe“).
func (s *Server) handleDeleteDraft(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DraftID        int64 `json:"draftId"`
		DraftMessageID int64 `json:"draftMessageId"`
	}
	if err := readJSON(w, r, &req, 1024); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	s.dropDrafts(r, req.DraftID, req.DraftMessageID)
	s.st.Audit(r.Context(), userFrom(r).ID, "draft_delete", "Entwurf verworfen", s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}

// dropDrafts entfernt den Entwurf nach dem Senden oder Verwerfen (ohne Fehlermeldung:
// die Mail ist dann schon versendet).
func (s *Server) dropDrafts(r *http.Request, draftID, draftMessageID int64) {
	ctx := r.Context()
	if draftID > 0 {
		if d, err := s.st.ComposeDraft(ctx, draftID); err == nil && s.accountAllowed(r, d.AccountID) {
			s.deleteDraftCopy(ctx, d.AccountID, d.MessageKey)
			_ = s.st.DeleteComposeDraft(ctx, d.ID)
		}
	}
	if draftMessageID > 0 {
		s.dropDraftMessage(r, draftMessageID, draftID)
	}
	s.syncer.Trigger()
}

// dropDraftMessage löscht eine Mail aus „Entwürfe“ samt zugehörigem Entwurf
// (außer keep: der gerade gespeicherte).
func (s *Server) dropDraftMessage(r *http.Request, id, keep int64) {
	ctx := r.Context()
	m, f, err := s.allowedMessage(r, id)
	if err != nil || f.SpecialUse != string(imap.MailboxAttrDrafts) {
		return
	}
	if d, err := s.st.ComposeDraftByKey(ctx, f.AccountID, m.MessageID); err == nil && d.ID != keep {
		_ = s.st.DeleteComposeDraft(ctx, d.ID)
	}
	if err := s.pool.Delete(ctx, f.AccountID, f.Name, m.UID); err != nil {
		s.log.Error("Entwurf nicht gelöscht", "err", err)
	}
}

func (s *Server) deleteDraftCopy(ctx context.Context, accountID int64, key string) {
	f, err := s.draftsFolder(ctx, accountID)
	if err != nil {
		return
	}
	if err := s.pool.DeleteByMessageID(ctx, accountID, f.Name, key); err != nil {
		s.log.Error("alte Entwurfskopie nicht gelöscht", "err", err)
	}
}
