package web

// Ordner verwalten: alles als gelesen markieren, Ordner auf dem IMAP-Server
// anlegen, umbenennen und (leer) löschen. Firmenpostfächer verwalten nur
// Administratoren, eigene Postfächer ihr Besitzer.

import (
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/emersion/go-imap/v2"

	"hotelmail/internal/store"
)

// folderFor lädt einen Ordner, den der Benutzer sehen darf.
func (s *Server) folderFor(w http.ResponseWriter, r *http.Request) (*store.Folder, *store.Access, bool) {
	id, err := pathID(r, "id")
	a, err2 := s.access(r)
	if err != nil || err2 != nil || !a.Folder(id) {
		httpError(w, http.StatusNotFound, "Ordner nicht gefunden")
		return nil, nil, false
	}
	f, err := s.st.Folder(r.Context(), id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Ordner nicht gefunden")
		return nil, nil, false
	}
	return f, a, true
}

// canManageFolders: eigene Postfächer ihr Besitzer, Firmenpostfächer Administratoren.
func canManageFolders(u *store.User, a *store.Access, accountID int64) bool {
	return a.Account(accountID) && (a.Personal[accountID] || u.IsAdmin())
}

func (s *Server) handleFolderReadAll(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.folderFor(w, r)
	if !ok {
		return
	}
	if f.NoSelect {
		httpError(w, http.StatusBadRequest, "Dieser Ordner enthält keine Mails.")
		return
	}
	if f.Total > 0 {
		if err := s.pool.MarkAllRead(r.Context(), f.AccountID, f.Name); err != nil {
			s.imapError(w, r, err)
			return
		}
	}
	if err := s.st.MarkFolderRead(r.Context(), f.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.syncer.MarkChanged(f.AccountID)
	writeJSON(w, map[string]any{"ok": true})
}

// checkFolderName prüft einen einzelnen Namensteil (ohne Trennzeichen).
func checkFolderName(name, delim string) (string, string) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", "Bitte einen Namen eingeben."
	case len([]rune(name)) > 80:
		return "", "Der Name ist zu lang (höchstens 80 Zeichen)."
	case strings.EqualFold(name, "INBOX"):
		return "", "Dieser Name ist reserviert."
	case strings.ContainsAny(name, "%*\"\\") || (delim != "" && strings.Contains(name, delim)):
		return "", "Der Name darf keines dieser Zeichen enthalten: % * \" \\ " + delim
	case strings.HasPrefix(name, "."):
		return "", "Der Name darf nicht mit einem Punkt beginnen."
	}
	for _, c := range name {
		if unicode.IsControl(c) {
			return "", "Der Name enthält ungültige Zeichen."
		}
	}
	return name, ""
}

// accountDelim liefert das Trennzeichen der Ordnerhierarchie eines Postfachs.
func accountDelim(fs []*store.Folder) string {
	for _, f := range fs {
		if strings.EqualFold(f.Name, "INBOX") && f.Delim != "" {
			return f.Delim
		}
	}
	for _, f := range fs {
		if f.Delim != "" {
			return f.Delim
		}
	}
	return "/"
}

func (s *Server) handleCreateFolder(w http.ResponseWriter, r *http.Request) {
	accID, err := pathID(r, "id")
	a, err2 := s.access(r)
	if err != nil || err2 != nil || !a.Account(accID) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	u := userFrom(r)
	if !canManageFolders(u, a, accID) {
		httpError(w, http.StatusForbidden, "Ordner in Firmenpostfächern legt die Verwaltung an.")
		return
	}
	var in struct {
		Name     string `json:"name"`
		ParentID int64  `json:"parentId"` // 0 = oberste Ebene
	}
	if err := readJSON(w, r, &in, 4096); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	ctx := r.Context()
	fs, err := s.st.Folders(ctx, accID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	delim := accountDelim(fs)
	name, msg := checkFolderName(in.Name, delim)
	if msg != "" {
		httpError(w, http.StatusBadRequest, msg)
		return
	}
	full := name
	if in.ParentID != 0 {
		var parent *store.Folder
		for _, f := range fs {
			if f.ID == in.ParentID {
				parent = f
			}
		}
		if parent == nil {
			httpError(w, http.StatusBadRequest, "übergeordneter Ordner nicht gefunden")
			return
		}
		full = parent.Name + delim + name
	}
	for _, f := range fs {
		if strings.EqualFold(f.Name, full) {
			httpError(w, http.StatusConflict, "Diesen Ordner gibt es schon.")
			return
		}
	}
	if err := s.pool.CreateFolder(ctx, accID, full); err != nil {
		s.imapError(w, r, err)
		return
	}
	id, err := s.st.UpsertFolder(ctx, accID, full, delim, "", false)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, u.ID, "folder.create", full, s.clientIP(r))
	s.syncer.MarkChanged(accID)
	writeJSON(w, map[string]any{"id": id, "name": full})
}

// protectedFolder: Posteingang und Systemordner (Gesendet, Papierkorb …) bleiben.
func protectedFolder(f *store.Folder) bool {
	return strings.EqualFold(f.Name, "INBOX") || f.SpecialUse != ""
}

func (s *Server) handleRenameFolder(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.folderFor(w, r)
	if !ok {
		return
	}
	u := userFrom(r)
	if !canManageFolders(u, a, f.AccountID) {
		httpError(w, http.StatusForbidden, "Ordner in Firmenpostfächern verwaltet die Verwaltung.")
		return
	}
	if protectedFolder(f) {
		httpError(w, http.StatusBadRequest, "Posteingang und Systemordner können nicht umbenannt werden.")
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &in, 4096); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	ctx := r.Context()
	fs, err := s.st.Folders(ctx, f.AccountID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	delim := f.Delim
	if delim == "" {
		delim = accountDelim(fs)
	}
	name, msg := checkFolderName(in.Name, delim)
	if msg != "" {
		httpError(w, http.StatusBadRequest, msg)
		return
	}
	full := name
	if i := strings.LastIndex(f.Name, delim); i >= 0 {
		full = f.Name[:i+len(delim)] + name
	}
	if full == f.Name {
		writeJSON(w, map[string]any{"id": f.ID, "name": full})
		return
	}
	for _, o := range fs {
		if strings.EqualFold(o.Name, full) && o.ID != f.ID {
			httpError(w, http.StatusConflict, "Diesen Ordner gibt es schon.")
			return
		}
	}
	if err := s.pool.RenameFolder(ctx, f.AccountID, f.Name, full); err != nil {
		s.imapError(w, r, err)
		return
	}
	if err := s.st.RenameFolderTree(ctx, f.AccountID, f.Name, full, delim); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, u.ID, "folder.rename", f.Name+" → "+full, s.clientIP(r))
	s.syncer.MarkChanged(f.AccountID)
	writeJSON(w, map[string]any{"id": f.ID, "name": full})
}

func (s *Server) handleDeleteFolder(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.folderFor(w, r)
	if !ok {
		return
	}
	u := userFrom(r)
	if !canManageFolders(u, a, f.AccountID) {
		httpError(w, http.StatusForbidden, "Ordner in Firmenpostfächern verwaltet die Verwaltung.")
		return
	}
	if protectedFolder(f) {
		httpError(w, http.StatusBadRequest, "Posteingang und Systemordner können nicht gelöscht werden.")
		return
	}
	ctx := r.Context()
	fs, err := s.st.Folders(ctx, f.AccountID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for _, o := range fs {
		if f.Delim != "" && strings.HasPrefix(o.Name, f.Name+f.Delim) {
			httpError(w, http.StatusBadRequest, "Der Ordner hat Unterordner. Bitte diese zuerst löschen oder verschieben.")
			return
		}
	}
	if f.Total > 0 {
		httpError(w, http.StatusBadRequest, "Der Ordner enthält noch Mails. Bitte zuerst verschieben oder löschen – so geht nichts aus Versehen verloren.")
		return
	}
	if err := s.pool.DeleteFolder(ctx, f.AccountID, f.Name); err != nil {
		s.imapError(w, r, err)
		return
	}
	if err := s.st.DeleteFolder(ctx, f.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, u.ID, "folder.delete", f.Name, s.clientIP(r))
	s.syncer.MarkChanged(f.AccountID)
	writeJSON(w, map[string]any{"ok": true})
}

// imapError meldet eine Ablehnung des Mailservers mit dessen Begründung; andere
// Fehler (Verbindung …) nur allgemein.
func (s *Server) imapError(w http.ResponseWriter, r *http.Request, err error) {
	var ie *imap.Error
	if errors.As(err, &ie) {
		s.log.Warn("Mailserver lehnt ab", "path", r.URL.Path, "err", err)
		text := strings.TrimSpace(ie.Text)
		if len(text) > 200 {
			text = text[:200]
		}
		httpError(w, http.StatusBadGateway, "Der Mailserver hat abgelehnt: "+text)
		return
	}
	s.internalError(w, r, err)
}
