package web

// Automatische Antworten (Abwesenheitsnotiz) je Postfach: z. B. „Urlaub“ mit
// Zeitraum oder „Feierabend“ an bestimmten Wochentagen zu bestimmten Uhrzeiten.
//
// Verschickt wird beim Abruf neuer Mails im Posteingang – HotelMail muss also
// laufen. Schutz vor Schleifen und Ärger nach RFC 3834: keine Antwort auf
// automatische Mails, Newsletter, Verteiler, Unzustellbarkeitsmeldungen,
// eigene Adressen, Spam oder Phishing; je Absender höchstens einmal in einigen
// Tagen; Obergrenze je Stunde.

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"

	"hotelmail/internal/archive"
	"hotelmail/internal/mailparse"
	"hotelmail/internal/risk"
	"hotelmail/internal/smtpx"
	"hotelmail/internal/store"
)

const (
	autoMaxPerHour   = 60             // je Postfach
	autoMaxAge       = 24 * time.Hour // ältere Mails (z. B. nach längerem Ausfall) nicht mehr beantworten
	autoDefaultDays  = 4
	autoMaxBody      = 20000
	autoMaxHTML      = 3 << 20 // mit eingebetteten Bildern (Logo)
	autoDateLayout   = "2006-01-02T15:04"
	autoDefaultTitle = "Automatische Antwort: {{betreff}}"
)

var hhmmRe = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// noReplyAddr: Adressen, die nie eine automatische Antwort bekommen.
var noReplyAddr = regexp.MustCompile(`(?i)^(mailer-daemon|postmaster|no-?reply|do-?not-?reply|noreply[-.+\w]*|bounces?|bounce[-+.\w]*|notifications?|abuse|listserv|majordomo)@`)

type autoState struct {
	mu sync.Mutex     // immer ein Abruf nach dem anderen (Prüfen und Protokollieren ohne Wettlauf)
	wg sync.WaitGroup // für Tests: warten, bis alles verschickt ist
}

// queueAutoReplies wird vom Abruf mit neuen Mails des Posteingangs aufgerufen.
func (s *Server) queueAutoReplies(f *store.Folder, msgs []*store.Message) {
	s.auto.wg.Add(1)
	go func() {
		defer s.auto.wg.Done()
		s.auto.mu.Lock()
		defer s.auto.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		s.autoReplyBatch(ctx, f, msgs)
	}()
}

func (s *Server) autoReplyBatch(ctx context.Context, f *store.Folder, msgs []*store.Message) {
	rules, err := s.st.AutoReplies(ctx, f.AccountID)
	if err != nil || len(rules) == 0 {
		return
	}
	acc, err := s.st.Account(ctx, f.AccountID)
	if err != nil {
		return
	}
	own, from := s.ownAddresses(ctx, acc)
	safe := s.st.SafeSenderSet(ctx)
	for _, m := range msgs {
		at := time.Unix(m.Received, 0)
		if m.Received == 0 {
			at = time.Now()
		}
		if time.Since(at) > autoMaxAge {
			continue
		}
		var rule *store.AutoReply
		for _, r := range rules {
			if r.Enabled && autoActive(r, at) {
				rule = r
				break
			}
		}
		if rule == nil {
			continue
		}
		if why := autoSkip(m, own, safe); why != "" {
			s.log.Debug("keine automatische Antwort", "an", m.FromAddr, "grund", why)
			continue
		}
		addr := strings.ToLower(m.FromAddr)
		days := rule.IntervalDays
		if days <= 0 {
			days = autoDefaultDays
		}
		if s.st.AutoReplySentSince(ctx, rule.ID, addr, time.Now().Add(-time.Duration(days)*24*time.Hour).Unix()) {
			continue
		}
		if s.st.AutoRepliesSentSince(ctx, acc.ID, time.Now().Add(-time.Hour).Unix()) >= autoMaxPerHour {
			s.log.Warn("Automatische Antworten: Obergrenze je Stunde erreicht", "postfach", acc.Name)
			return
		}
		if err := s.sendAutoReply(ctx, acc, from, rule, m); err != nil {
			s.log.Error("Automatische Antwort fehlgeschlagen", "postfach", acc.Name, "an", addr, "err", err)
			continue
		}
		_ = s.st.LogAutoReply(ctx, rule.ID, addr)
		s.st.Audit(ctx, 0, "autoreply", fmt.Sprintf("%s an %s: %s", rule.Name, addr, m.Subject), "")
	}
}

// ownAddresses: alle Adressen des Postfachs (für „an uns gerichtet?“) und der
// Absender der automatischen Antwort (Standard-Absender des Postfachs).
func (s *Server) ownAddresses(ctx context.Context, acc *store.Account) (map[string]bool, *mail.Address) {
	own := map[string]bool{}
	if acc.Email != "" {
		own[strings.ToLower(acc.Email)] = true
	}
	from := &mail.Address{Name: acc.Name, Address: acc.Email}
	if ids, err := s.st.Identities(ctx, 0, true); err == nil {
		// Absender: Standard-Absender für alle, sonst ein Absender für alle, sonst das Postfach selbst
		rank := func(i *store.Identity) int {
			switch {
			case i.UserID == 0 && i.IsDefault:
				return 3
			case i.UserID == 0:
				return 2
			}
			return 0 // persönlicher Absender eines Mitarbeiters: nicht für automatische Antworten
		}
		best := 0
		for _, id := range ids {
			if id.AccountID != acc.ID {
				continue
			}
			if id.Email != "" {
				own[strings.ToLower(id.Email)] = true
			}
			if r := rank(id); r > best {
				best, from = r, &mail.Address{Name: id.Name, Address: id.Email}
			}
		}
	}
	if accs, err := s.st.Accounts(ctx); err == nil {
		for _, a := range accs {
			if a.Email != "" {
				own["@self:"+strings.ToLower(a.Email)] = true
			} // eigene Postfächer antworten sich nie gegenseitig
		}
	}
	return own, from
}

// autoSkip nennt den Grund, warum eine Mail keine automatische Antwort bekommt ("" = antworten).
func autoSkip(m *store.Message, own map[string]bool, safe map[string]bool) string {
	addr := strings.ToLower(strings.TrimSpace(m.FromAddr))
	switch {
	case addr == "" || !strings.Contains(addr, "@"):
		return "kein Absender"
	case m.NoAutoReply:
		return "automatische Mail, Newsletter oder Verteiler"
	case own[addr] || own["@self:"+addr]:
		return "eigene Adresse"
	case noReplyAddr.MatchString(addr):
		return "Systemadresse"
	case m.Phish >= risk.Suspicious:
		return "Phishing-Verdacht"
	case m.Spam >= risk.Suspicious && !store.SafeIn(safe, addr):
		return "Spam-Verdacht"
	}
	// Nur Mails, die direkt an dieses Postfach gingen (nicht als Blindkopie oder über Verteiler)
	rcpt := strings.ToLower(m.To + "," + m.Cc)
	for a := range own {
		if a != "" && !strings.HasPrefix(a, "@self:") && strings.Contains(rcpt, a) {
			return ""
		}
	}
	return "nicht direkt an dieses Postfach adressiert"
}

// autoActive: gilt die automatische Antwort zum Zeitpunkt t?
func autoActive(r *store.AutoReply, t time.Time) bool {
	loc := autoLoc(r.TZ)
	lt := t.In(loc)
	if r.Start != "" {
		if st, err := time.ParseInLocation(autoDateLayout, r.Start, loc); err == nil && lt.Before(st) {
			return false
		}
	}
	if r.End != "" {
		if en, err := time.ParseInLocation(autoDateLayout, r.End, loc); err == nil && !lt.Before(en) {
			return false
		}
	}
	day := func(d time.Weekday) bool { return r.Weekdays == 0 || r.Weekdays&(1<<uint(d)) != 0 }
	from, okF := minutes(r.TimeFrom)
	to, okT := minutes(r.TimeTo)
	now := lt.Hour()*60 + lt.Minute()
	switch {
	case !okF || !okT || from == to: // ganzer Tag
		return day(lt.Weekday())
	case from < to:
		return day(lt.Weekday()) && now >= from && now < to
	default: // über Mitternacht, z. B. 18:00–08:00: der Abend gehört zum angehakten Tag
		return (day(lt.Weekday()) && now >= from) || (day(lt.AddDate(0, 0, -1).Weekday()) && now < to)
	}
}

func minutes(hhmm string) (int, bool) {
	if !hhmmRe.MatchString(hhmm) {
		return 0, false
	}
	return int(hhmm[0]-'0')*600 + int(hhmm[1]-'0')*60 + int(hhmm[3]-'0')*10 + int(hhmm[4]-'0'), true
}

func autoLoc(tz string) *time.Location {
	if tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			return l
		}
	}
	return time.Local
}

// autoFill setzt die Platzhalter ein: {{gast}}, {{betreff}}, {{von}}, {{bis}}.
func autoFill(s string, r *store.AutoReply, m *store.Message) string {
	return autoFillWith(s, r, m, func(v string) string { return v })
}

// autoFillWith setzt die Platzhalter ein und maskiert die Werte mit esc (HTML).
func autoFillWith(s string, r *store.AutoReply, m *store.Message, esc func(string) string) string {
	guest := strings.TrimSpace(m.FromName)
	if guest == "" {
		guest = m.FromAddr
	}
	date := func(v string) string {
		t, err := time.Parse(autoDateLayout, v)
		if err != nil {
			return ""
		}
		if t.Hour() == 0 && t.Minute() == 0 {
			return t.Format("02.01.2006")
		}
		return t.Format("02.01.2006, 15:04") + " Uhr"
	}
	end := r.End
	if t, err := time.Parse(autoDateLayout, end); err == nil && t.Hour() == 0 && t.Minute() == 0 {
		end = t.AddDate(0, 0, -1).Format(autoDateLayout) // „bis 15.07. 00:00“ heißt: einschließlich 14.07.
	}
	return strings.NewReplacer("{{gast}}", esc(guest), "{{betreff}}", esc(strings.TrimSpace(m.Subject)),
		"{{von}}", esc(date(r.Start)), "{{bis}}", esc(date(end))).Replace(s)
}

func (s *Server) sendAutoReply(ctx context.Context, acc *store.Account, from *mail.Address, r *store.AutoReply, m *store.Message) error {
	subject := r.Subject
	if strings.TrimSpace(subject) == "" {
		subject = autoDefaultTitle
	}
	body := autoFill(r.Body, r, m)
	htm := "<div>" + strings.ReplaceAll(html.EscapeString(body), "\n", "<br>") + "</div>"
	if strings.TrimSpace(r.BodyHTML) != "" {
		// Werte (Name, Betreff des Absenders) maskiert einsetzen, danach wie jede Mail streng bereinigen
		htm = mailparse.SanitizeCompose(autoFillWith(r.BodyHTML, r, m, html.EscapeString))
		if t := mailparse.ComposeText(htm); strings.TrimSpace(t) != "" {
			body = t
		}
	}
	to := &mail.Address{Name: m.FromName, Address: m.FromAddr}
	d := &smtpx.Draft{
		From: from, To: []*mail.Address{to},
		Subject:   strings.TrimSpace(autoFill(subject, r, m)),
		Body:      body,
		HTML:      htm,
		AutoReply: true,
	}
	if m.MessageID != "" {
		d.InReplyTo = m.MessageID
		d.References = strings.TrimSpace(m.References + " <" + strings.Trim(m.MessageID, "<>") + ">")
	}
	raw, _, err := smtpx.Build(d)
	if err != nil {
		return err
	}
	if err := smtpx.Send(acc, s.box, s.cfg.AllowInsecure, from.Address, []string{m.FromAddr}, raw); err != nil {
		return err
	}
	if arc := s.archive(); arc != nil {
		if _, err := arc.Put(ctx, raw, archive.Meta{AccountID: acc.ID, AccountName: acc.Name, OwnerID: acc.OwnerID,
			Folder: "(versendet)", Source: "automatische Antwort"}); err != nil {
			s.log.Error("Archivieren der automatischen Antwort fehlgeschlagen", "err", err)
		}
	}
	// Kopie in „Gesendet“, damit das Team sieht, was rausging
	if s.pool != nil {
		if sent, err := s.st.FolderBySpecialUse(ctx, acc.ID, string(imap.MailboxAttrSent), "Sent", "Gesendet", "INBOX.Sent"); err == nil {
			if err := s.pool.Append(ctx, acc.ID, sent.Name, raw, []imap.Flag{imap.FlagSeen}); err != nil {
				s.log.Warn("Automatische Antwort nicht in „Gesendet“ abgelegt", "err", err)
			}
		}
	}
	return nil
}

// --- API ---------------------------------------------------------------------------

// canManageAuto: Firmenpostfächer verwalten Administratoren, eigene Postfächer ihr Besitzer.
func (s *Server) canManageAuto(r *http.Request, acc *store.Account) bool {
	u := userFrom(r)
	if acc.OwnerID != 0 {
		return acc.OwnerID == u.ID
	}
	return u.IsAdmin()
}

type autoAccount struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	Active string `json:"active"` // Name der gerade gültigen automatischen Antwort
}

// handleAutoReplies: Postfächer, die der Benutzer verwalten darf, mit ihren automatischen Antworten.
func (s *Server) handleAutoReplies(w http.ResponseWriter, r *http.Request) {
	a, err := s.access(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	accs, err := s.st.Accounts(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	all, err := s.st.AutoReplies(r.Context(), 0)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	outAcc := []autoAccount{}
	outRep := []*store.AutoReply{}
	now := time.Now()
	for _, acc := range accs {
		if !a.Account(acc.ID) || !s.canManageAuto(r, acc) {
			continue
		}
		x := autoAccount{ID: acc.ID, Name: acc.Name, Email: acc.Email}
		for _, rep := range all {
			if rep.AccountID != acc.ID {
				continue
			}
			outRep = append(outRep, rep)
			if x.Active == "" && rep.Enabled && autoActive(rep, now) {
				x.Active = rep.Name
			}
		}
		outAcc = append(outAcc, x)
	}
	writeJSON(w, map[string]any{"accounts": outAcc, "replies": outRep})
}

// handleAutoReplyStatus: für den Hinweis über der Mailliste – jeder mit Zugriff sieht, ob eine gilt.
func (s *Server) handleAutoReplyStatus(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	a, err := s.access(r)
	if err != nil || !a.Account(id) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	acc, err := s.st.Account(r.Context(), id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return
	}
	reps, _ := s.st.AutoReplies(r.Context(), id)
	out := map[string]any{"active": nil, "canEdit": s.canManageAuto(r, acc)}
	for _, rep := range reps {
		if rep.Enabled && autoActive(rep, time.Now()) {
			out["active"] = map[string]any{"id": rep.ID, "name": rep.Name, "end": rep.End, "weekly": rep.Weekdays != 0 || rep.TimeFrom != ""}
			break
		}
	}
	writeJSON(w, out)
}

type autoIn struct {
	ID           int64  `json:"id"`
	AccountID    int64  `json:"accountId"`
	Name         string `json:"name"`
	Enabled      bool   `json:"enabled"`
	Start        string `json:"start"`
	End          string `json:"end"`
	Weekdays     int    `json:"weekdays"`
	TimeFrom     string `json:"timeFrom"`
	TimeTo       string `json:"timeTo"`
	TZ           string `json:"tz"`
	Subject      string `json:"subject"`
	Body         string `json:"body"`
	BodyHTML     string `json:"bodyHtml"`
	IntervalDays int    `json:"intervalDays"`
}

func (in *autoIn) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Subject = strings.TrimSpace(in.Subject)
	if len(in.BodyHTML) > autoMaxHTML {
		return errors.New("Text zu groß (Bilder zusammen höchstens etwa 2 MB)")
	}
	if strings.TrimSpace(in.BodyHTML) != "" {
		in.BodyHTML = mailparse.SanitizeEditable(in.BodyHTML)
		in.Body = mailparse.ComposeText(in.BodyHTML)
		if strings.TrimSpace(in.Body) == "" && strings.Contains(in.BodyHTML, "<img") {
			in.Body = "[Bild]"
		}
	} else {
		in.BodyHTML = ""
	}
	in.Body = strings.TrimSpace(strings.ReplaceAll(in.Body, "\r\n", "\n"))
	switch {
	case in.Name == "" || len([]rune(in.Name)) > 60:
		return errors.New("Bitte einen Namen angeben (höchstens 60 Zeichen), z. B. „Urlaub“")
	case len([]rune(in.Subject)) > 200 || strings.ContainsAny(in.Subject, "\r\n"):
		return errors.New("Betreff zu lang")
	case in.Body == "":
		return errors.New("Bitte den Text der automatischen Antwort eingeben")
	case len(in.Body) > autoMaxBody:
		return errors.New("Text zu lang")
	case in.Weekdays < 0 || in.Weekdays > 127:
		return errors.New("ungültige Wochentage")
	case in.TimeFrom != "" && !hhmmRe.MatchString(in.TimeFrom), in.TimeTo != "" && !hhmmRe.MatchString(in.TimeTo):
		return errors.New("Uhrzeit bitte als HH:MM")
	case (in.TimeFrom == "") != (in.TimeTo == ""):
		return errors.New("Bitte beide Uhrzeiten angeben (von und bis) oder keine")
	}
	if in.TZ != "" {
		if _, err := time.LoadLocation(in.TZ); err != nil || len(in.TZ) > 64 {
			return errors.New("unbekannte Zeitzone")
		}
	}
	var st, en time.Time
	var err error
	if in.Start != "" {
		if st, err = time.Parse(autoDateLayout, in.Start); err != nil {
			return errors.New("Beginn: ungültiges Datum")
		}
	}
	if in.End != "" {
		if en, err = time.Parse(autoDateLayout, in.End); err != nil {
			return errors.New("Ende: ungültiges Datum")
		}
	}
	if in.Start != "" && in.End != "" && !en.After(st) {
		return errors.New("Das Ende muss nach dem Beginn liegen")
	}
	if in.IntervalDays <= 0 {
		in.IntervalDays = autoDefaultDays
	}
	if in.IntervalDays > 60 {
		return errors.New("Höchstens alle 60 Tage")
	}
	return nil
}

func (s *Server) handleSaveAutoReply(w http.ResponseWriter, r *http.Request) {
	var in autoIn
	if err := readJSON(w, r, &in, 4<<20); err != nil { // Platz für ein Logo
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if err := in.validate(); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	acc, ok := s.autoAccount(w, r, in.AccountID)
	if !ok {
		return
	}
	if in.ID != 0 {
		old, err := s.st.AutoReply(r.Context(), in.ID)
		if err != nil || old.AccountID != acc.ID {
			httpError(w, http.StatusNotFound, "Automatische Antwort nicht gefunden")
			return
		}
	}
	rep := &store.AutoReply{ID: in.ID, AccountID: acc.ID, Name: in.Name, Enabled: in.Enabled, Start: in.Start, End: in.End,
		Weekdays: in.Weekdays, TimeFrom: in.TimeFrom, TimeTo: in.TimeTo, TZ: in.TZ, Subject: in.Subject, Body: in.Body, BodyHTML: in.BodyHTML,
		IntervalDays: in.IntervalDays}
	u := userFrom(r)
	if err := s.st.SaveAutoReply(r.Context(), rep, u.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	state := "aus"
	if rep.Enabled {
		state = "an"
	}
	s.st.Audit(r.Context(), u.ID, "autoreply.save", fmt.Sprintf("%s: %s (%s)", acc.Name, rep.Name, state), s.clientIP(r))
	writeJSON(w, map[string]any{"id": rep.ID, "active": rep.Enabled && autoActive(rep, time.Now())})
}

func (s *Server) handleDeleteAutoReply(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	rep, err := s.st.AutoReply(r.Context(), id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Automatische Antwort nicht gefunden")
		return
	}
	acc, ok := s.autoAccount(w, r, rep.AccountID)
	if !ok {
		return
	}
	if err := s.st.DeleteAutoReply(r.Context(), id); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "autoreply.delete", acc.Name+": "+rep.Name, s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}

// autoAccount prüft Zugriff und Verwaltungsrecht für ein Postfach.
func (s *Server) autoAccount(w http.ResponseWriter, r *http.Request, id int64) (*store.Account, bool) {
	a, err := s.access(r)
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	acc, err := s.st.Account(r.Context(), id)
	if err != nil || !a.Account(id) {
		httpError(w, http.StatusNotFound, "Postfach nicht gefunden")
		return nil, false
	}
	if !s.canManageAuto(r, acc) {
		httpError(w, http.StatusForbidden, "Automatische Antworten für Firmenpostfächer richtet ein Administrator ein")
		return nil, false
	}
	return acc, true
}
