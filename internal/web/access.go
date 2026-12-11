package web

import (
	"net/http"

	"hotelmail/internal/store"
)

// Zugriffsschutz: Jede Anfrage, die Postfächer, Ordner oder Mails berührt,
// geht über diese Funktionen. Was nicht erlaubt ist, gilt als "nicht
// gefunden" – so verrät die Antwort nicht einmal, ob es das Postfach gibt.

// access ermittelt, was der Benutzer sehen darf (zwei kleine Abfragen).
func (s *Server) access(r *http.Request) (*store.Access, error) {
	return s.st.AccessFor(r.Context(), userFrom(r))
}

// allowedMessage lädt eine Mail samt Ordner – nur, wenn der Benutzer sie sehen darf.
func (s *Server) allowedMessage(r *http.Request, id int64) (*store.Message, *store.Folder, error) {
	a, err := s.access(r)
	if err != nil {
		return nil, nil, err
	}
	m, err := s.st.Message(r.Context(), id)
	if err != nil {
		return nil, nil, err
	}
	if !a.Folder(m.FolderID) {
		return nil, nil, store.ErrNotFound
	}
	f, err := s.st.Folder(r.Context(), m.FolderID)
	if err != nil {
		return nil, nil, err
	}
	if !a.Account(f.AccountID) {
		return nil, nil, store.ErrNotFound
	}
	return m, f, nil
}

// visible filtert eine Liste auf erlaubte Mails. In eigenen Postfächern gibt
// es keine Team-Funktionen: Notizen und Zuständigkeiten, die Kollegen zu einer
// Mail mit gleicher Message-ID geschrieben haben, werden dort nicht gezeigt.
func visible(a *store.Access, msgs []*store.Message) []*store.Message {
	out := msgs[:0:0]
	for _, m := range msgs {
		if !a.Folder(m.FolderID) {
			continue
		}
		if a.PersonalFolder(m.FolderID) {
			m.Comments, m.AssigneeID, m.Assignee, m.Status, m.Priority = 0, 0, "", "", 0
		}
		out = append(out, m)
	}
	return out
}

// companyAccount: Firmenpostfach (kein eigenes Postfach eines Mitarbeiters).
func (s *Server) companyAccount(r *http.Request, id int64) bool {
	a, err := s.st.Account(r.Context(), id)
	return err == nil && a.OwnerID == 0
}

// identityAllowed: Der Absender gehört zu einem erlaubten Postfach und ist
// für alle oder für genau diesen Mitarbeiter freigegeben.
func (s *Server) identityAllowed(r *http.Request, i *store.Identity) bool {
	u := userFrom(r)
	if i.UserID != 0 && i.UserID != u.ID {
		return false
	}
	a, err := s.access(r)
	return err == nil && a.Account(i.AccountID)
}

// teamFolders: Ordner der erlaubten Firmenpostfächer (für Team-Ansichten).
func teamFolders(a *store.Access) func(int64) bool {
	return func(id int64) bool { return a.Folder(id) && !a.PersonalFolder(id) }
}

func (s *Server) accountAllowed(r *http.Request, id int64) bool {
	a, err := s.access(r)
	return err == nil && a.Account(id)
}
