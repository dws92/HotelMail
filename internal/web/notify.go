package web

// Browser-Benachrichtigungen bei neuen Mails. Die Oberfläche fragt alle paar
// Sekunden nach – auch im Hintergrund-Tab – und zeigt neue Mails als
// Benachrichtigung des Browsers. Es wird nichts an fremde Push-Dienste geschickt.

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"hotelmail/internal/risk"
)

const notifyLimit = 20

func (s *Server) handleNotify(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	last, err := s.st.LastMessageID(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	qs := r.URL.Query()
	after, _ := strconv.ParseInt(qs.Get("after"), 10, 64)
	if after <= 0 || after > last {
		// Erster Aufruf (oder Datenbank neu): alles Bisherige gilt als bekannt
		writeJSON(w, map[string]any{"cursor": strconv.FormatInt(last, 10), "mails": []any{}})
		return
	}
	a, err := s.access(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var accs []int64
	if v := strings.TrimSpace(qs.Get("accounts")); v != "" {
		for _, p := range strings.Split(v, ",") {
			if id, err := strconv.ParseInt(p, 10, 64); err == nil && a.Account(id) {
				accs = append(accs, id)
			}
		}
	} else {
		accs = a.AccountIDs()
	}
	since := time.Now().Add(-30 * time.Minute).Unix()
	mails, err := s.st.NewInboxMail(ctx, accs, after, last, since, risk.Suspicious, notifyLimit)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	cursor := last
	if len(mails) == notifyLimit {
		cursor = mails[len(mails)-1].ID
	}
	writeJSON(w, map[string]any{"cursor": strconv.FormatInt(cursor, 10), "mails": mails})
}
