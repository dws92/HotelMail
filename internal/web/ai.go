package web

// KI-Assistent: Antwortvorschläge für Gästemails mit einem lokalen
// Sprachmodell (Ollama), gestützt auf die Hotel-Infos und die eigene Webseite.
//
// Ablauf im Hintergrund (RunAI), immer eine Mail nach der anderen:
//  1. Von Hand angeforderte Vorschläge zuerst, sonst die neueste noch nicht
//     bearbeitete Mail im Posteingang eines Firmenpostfachs (höchstens einige
//     Tage alt, schon im Archiv, ohne Spam-/Phishing-Verdacht).
//  2. Das Modell ordnet die Mail ein (Anfrage, Rechnung, Werbung …) und nennt
//     Stichwörter. Nur Gästeanfragen bekommen automatisch einen Vorschlag.
//  3. Passende Hotel-Infos und Abschnitte der Webseite kommen in den Prompt;
//     das Modell schreibt den Vorschlag. Fehlende Angaben bleiben als
//     „[bitte prüfen: …]“ markiert.
//
// Gesendet wird nie etwas automatisch. Vorschläge werden verschlüsselt gespeichert.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"hotelmail/internal/ai"
	"hotelmail/internal/mailparse"
	"hotelmail/internal/risk"
	"hotelmail/internal/store"
)

const (
	SettingAI     = "ai"      // JSON: aiConfig
	SettingAISite = "ai_site" // JSON: siteResult (letztes Einlesen der Webseite)
	SettingAIKeys = "ai_keys" // JSON: Anbieter → API-Schlüssel (verschlüsselt, Base64)

	factBudget    = 2000 // Zeichen Hotel-Infos im Prompt
	siteBudget    = 2000 // Zeichen Webseite im Prompt (kürzer = schneller auf schwachen Rechnern)
	historyMails  = 3    // frühere Mails des Gesprächs im Prompt
	maxFacts      = 500
	siteChunkSize = 900
)

type aiConfig struct {
	Enabled bool `json:"enabled"`
	Auto    bool `json:"auto"` // neue Mails im Hintergrund bearbeiten
	// Anbieter: ollama (lokal) oder ein Cloud-Dienst (siehe ai.Kinds)
	Provider     string `json:"provider"`
	URL          string `json:"url"`          // Ollama / eigene Adresse, z. B. http://ollama:11434
	Model        string `json:"model"`        // z. B. qwen2.5:3b
	CloudConsent bool   `json:"cloudConsent"` // Cloud: Auftragsverarbeitung geregelt, Daten dürfen das Haus verlassen
	NoRedact     bool   `json:"noRedact"`     // Cloud: Kontaktdaten NICHT schwärzen
	// Verhalten
	Address      string   `json:"address"` // "Sie" oder "du"
	Tone         string   `json:"tone"`    // Hinweise zum Stil
	Role         string   `json:"role"`    // wer antwortet
	Greeting     string   `json:"greeting"`
	Length       string   `json:"length"`   // kurz | mittel | ausfuehrlich
	Language     string   `json:"language"` // gast | de
	Instructions string   `json:"instructions"`
	Avoid        string   `json:"avoid"`
	Example      string   `json:"example"`
	Creativity   string   `json:"creativity"` // niedrig | mittel | hoch
	Categories   []string `json:"categories"` // automatisch Vorschläge zu diesen Kategorien
	MaxAgeDays   int      `json:"maxAgeDays"` // nur Mails der letzten … Tage automatisch
	SiteURL      string   `json:"siteUrl"`    // eigene Webseite
	SiteDaily    bool     `json:"siteDaily"`  // täglich neu einlesen
	SiteOff      bool     `json:"siteOff"`    // Webseite nicht für Vorschläge verwenden
}

func defaultAIConfig() aiConfig {
	return aiConfig{Auto: true, Provider: "ollama", URL: "http://ollama:11434", Model: "qwen2.5:3b", Address: "Sie", MaxAgeDays: 3,
		SiteDaily: true, Length: "mittel", Language: "gast", Creativity: "niedrig", Categories: ai.DefaultDraftCategories}
}

func (s *Server) aiConfig(ctx context.Context) aiConfig {
	c := defaultAIConfig()
	if v := s.st.Setting(ctx, SettingAI); v != "" {
		c.Categories = nil
		if err := json.Unmarshal([]byte(v), &c); err != nil {
			s.log.Warn("KI-Einstellungen nicht lesbar", "err", err)
			return defaultAIConfig()
		}
		if c.Categories == nil { // ältere Einstellungen ohne Auswahl
			c.Categories = ai.DefaultDraftCategories
		}
	}
	if c.MaxAgeDays <= 0 {
		c.MaxAgeDays = 3
	}
	if ai.KindByID(c.Provider) == nil {
		c.Provider = "ollama"
	}
	return c
}

// cloud: Daten gehen an einen Dienst außerhalb des Hauses.
func (c aiConfig) cloud() bool { return !ai.KindByID(c.Provider).Local }

func (c aiConfig) wantsDraft(cat string) bool { return slices.Contains(c.Categories, cat) }

func (c aiConfig) temperature() float64 {
	switch c.Creativity {
	case "mittel":
		return 0.5
	case "hoch":
		return 0.8
	}
	return 0.2
}

// --- API-Schlüssel (verschlüsselt, nie in Antworten) ------------------------------------

func (s *Server) aiKeys(ctx context.Context) map[string]string {
	m := map[string]string{}
	_ = json.Unmarshal([]byte(s.st.Setting(ctx, SettingAIKeys)), &m)
	return m
}

func (s *Server) aiKey(ctx context.Context, provider string) string {
	enc, ok := s.aiKeys(ctx)[provider]
	if !ok {
		return ""
	}
	b, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return ""
	}
	key, err := s.box.Open(b)
	if err != nil {
		return ""
	}
	return key
}

func (s *Server) setAIKey(ctx context.Context, provider, key string) error {
	m := s.aiKeys(ctx)
	if key == "" {
		delete(m, provider)
	} else {
		m[provider] = base64.StdEncoding.EncodeToString(s.box.Seal(key))
	}
	b, _ := json.Marshal(m)
	return s.st.SetSetting(ctx, SettingAIKeys, string(b))
}

type siteResult struct {
	Last     int64    `json:"last"`     // Zeitpunkt des letzten Versuchs
	OK       int64    `json:"ok"`       // letztes erfolgreiches Einlesen
	Pages    int      `json:"pages"`    // gelesene Seiten
	Error    string   `json:"error"`    // Fehler des letzten Versuchs
	Problems []string `json:"problems"` // einzelne Seiten, die nicht gingen
}

type aiState struct {
	mu          sync.Mutex
	wake        chan struct{}
	siteRunning bool
	http        *http.Client // nur für Tests
}

func (s *Server) aiWake() {
	select {
	case s.ai.wake <- struct{}{}:
	default:
	}
}

func (s *Server) aiClient(ctx context.Context, c aiConfig) (ai.LLM, error) {
	return ai.New(c.Provider, c.URL, s.aiKey(ctx, c.Provider), c.Model, s.ai.http)
}

// RunAI arbeitet die Warteschlange ab, bis ctx endet.
func (s *Server) RunAI(ctx context.Context) {
	if err := s.st.ResetAIWorking(ctx); err != nil {
		s.log.Warn("KI-Warteschlange", "err", err)
	}
	for {
		wait := 30 * time.Second
		c := s.aiConfig(ctx)
		if c.Enabled {
			s.maybeRefreshSite(ctx, c)
			did, err := s.aiStep(ctx, c)
			switch {
			case errors.Is(err, ai.ErrUnreachable):
				wait = 2 * time.Minute
			case err != nil:
				s.log.Warn("KI-Vorschlag", "err", err)
				wait = 5 * time.Second
			case did:
				wait = 0
			}
		}
		if wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-s.ai.wake:
			case <-time.After(wait):
			}
		} else if ctx.Err() != nil {
			return
		}
	}
}

// aiStep bearbeitet höchstens eine Mail. did=false: nichts zu tun.
func (s *Server) aiStep(ctx context.Context, c aiConfig) (did bool, err error) {
	if !c.Enabled {
		return false, nil
	}
	since := time.Now().Add(-time.Duration(c.MaxAgeDays) * 24 * time.Hour).Unix()
	job, err := s.st.NextAIJob(ctx, c.Auto, since, risk.Suspicious)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	d := &store.AIDraft{AccountID: job.AccountID, Key: job.Key, MessageRef: job.MessageID, Status: store.AIWorking,
		Manual: job.Manual, Model: c.Model}
	if old, err := s.st.AIDraft(ctx, job.AccountID, job.Key); err == nil {
		d.CreatedAt = old.CreatedAt
	}
	if err := s.st.SaveAIDraft(ctx, d); err != nil {
		return false, err
	}
	started := time.Now()
	res, err := s.aiProcess(ctx, c, job)
	d.Seconds = int(time.Since(started).Seconds())
	switch {
	case errors.Is(err, ai.ErrUnreachable) && !job.Manual:
		// später noch einmal – die Mail ist nicht „fertig“
		_ = s.st.DeleteAIDraft(ctx, job.AccountID, job.Key)
		return false, err
	case err != nil:
		d.Status, d.Note = store.AIFailed, aiErrorText(err)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if e := s.st.SaveAIDraft(ctx, d); e != nil {
			return false, e
		}
		s.log.Warn("KI-Vorschlag fehlgeschlagen", "err", err)
		return true, nil
	}
	d.Category, d.Info, d.Draft, d.Note = res.category, res.info, res.draft, res.note
	d.Status = store.AIDone
	if res.draft == "" {
		d.Status = store.AISkipped
	}
	return true, s.st.SaveAIDraft(ctx, d)
}

func aiErrorText(err error) string {
	if errors.Is(err, ai.ErrUnreachable) {
		return "Der KI-Dienst ist nicht erreichbar – läuft Ollama bzw. hat der Server Internet, stimmt die Adresse in den Einstellungen?"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Der KI-Dienst hat zu lange gebraucht. Ein kleineres Modell wählen oder später noch einmal versuchen."
	}
	return err.Error()
}

type aiResult struct {
	category string
	info     string // JSON: Einordnung und Quellen
	draft    string
	note     string
}

type aiInfo struct {
	ai.Classification
	Facts []string `json:"hotelInfos"` // verwendete Hotel-Infos (Titel)
	Pages []string `json:"webseiten"`  // verwendete Seiten
}

// aiMessage sucht die Mail zum Auftrag (sie kann inzwischen verschoben worden sein).
func (s *Server) aiMessage(ctx context.Context, job *store.AIJob) (*store.Message, *store.Folder, error) {
	if m, err := s.st.Message(ctx, job.MessageID); err == nil && m.MessageID == job.Key {
		if f, err := s.st.Folder(ctx, m.FolderID); err == nil && f.AccountID == job.AccountID {
			return m, f, nil
		}
	}
	m, err := s.st.MessageByKeyIn(ctx, job.Key, func(folderID int64) bool {
		f, err := s.st.Folder(ctx, folderID)
		return err == nil && f.AccountID == job.AccountID
	})
	if err != nil {
		return nil, nil, errors.New("die Mail ist im Postfach nicht mehr vorhanden")
	}
	f, err := s.st.Folder(ctx, m.FolderID)
	return m, f, err
}

func (s *Server) aiProcess(ctx context.Context, c aiConfig, job *store.AIJob) (*aiResult, error) {
	m, f, err := s.aiMessage(ctx, job)
	if err != nil {
		return nil, err
	}
	if e := blockedBy(s.aiBlocked(ctx), m.FromAddr); e != "" && !job.Manual {
		return &aiResult{note: "Für diesen Absender sind KI-Vorschläge abgeschaltet („" + e + "“)."}, nil
	}
	raw, err := s.rawMessage(ctx, m, f, "geoeffnet")
	if err != nil {
		return nil, fmt.Errorf("Mail nicht lesbar: %w", err)
	}
	p, err := mailparse.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("Mail nicht lesbar: %w", err)
	}
	text := p.Text
	if strings.TrimSpace(text) == "" && p.HTML != "" {
		text = mailparse.HTMLToText(p.HTML)
	}
	// Vollständige Einschätzung wie beim Öffnen: verdächtige Mails nicht automatisch bearbeiten
	names := make([]string, 0, len(p.Attachments))
	for _, a := range p.Attachments {
		names = append(names, a.Filename)
	}
	rk := risk.Analyze(risk.Input{FromName: m.FromName, FromAddr: m.FromAddr, Subject: m.Subject, Text: text,
		HTML: p.HTML, Attachments: names, H: p.RiskHeaders})
	trustRisk(&rk, s.st.IsSafeSender(ctx, m.FromAddr))
	if rk.Phish != m.Phish || rk.Spam != m.Spam {
		_ = s.st.SetRisk(ctx, m.ID, rk.Phish, rk.Spam)
	}
	if rk.Phish >= risk.Likely || (!job.Manual && (rk.Phish >= risk.Suspicious || rk.Spam >= risk.Suspicious)) {
		return &aiResult{note: "Verdacht auf Spam oder Phishing – nicht automatisch bearbeitet."}, nil
	}
	body := ai.StripQuoted(text)
	cl, err := s.aiClient(ctx, c)
	if err != nil {
		return nil, err
	}
	if c.cloud() && !c.CloudConsent {
		return nil, errors.New("Cloud-Anbieter ohne Bestätigung des Datenschutzes – bitte in den KI-Einstellungen bestätigen")
	}
	now := time.Now()
	// Cloud: Kontaktdaten schwärzen, die Absenderadresse geht gar nicht mit
	redact := func(t string) string { return t }
	from := strings.TrimSpace(m.FromName + " <" + m.FromAddr + ">")
	fromAddr := m.FromAddr
	if c.cloud() && !c.NoRedact {
		redact = ai.Redact
		from, fromAddr = m.FromName, ""
		body = ai.Redact(body)
	}

	out, err := cl.Chat(ctx, ai.ClassifyPrompt(redact(m.Subject), from, body, now), ai.Options{JSON: true, MaxTokens: 300, Temperature: 0.1})
	if err != nil {
		return nil, err
	}
	cls := ai.ParseClassification(out)
	res := &aiResult{category: cls.Category}
	info := aiInfo{Classification: cls}
	if !job.Manual && !c.wantsDraft(cls.Category) {
		res.note = "Keine Gästeanfrage (" + ai.Categories[cls.Category] + ") – kein Vorschlag nötig."
		b, _ := json.Marshal(info)
		res.info = string(b)
		return res, nil
	}

	// Wissen zusammenstellen
	kw := ai.Keywords(strings.Join(cls.Topics, " "), m.Subject, body)
	all, err := s.st.Facts(ctx)
	if err != nil {
		return nil, err
	}
	facts := make([]ai.Fact, 0, len(all))
	for _, f := range all {
		facts = append(facts, ai.Fact{Category: f.Category, Title: f.Title, Content: f.Content})
	}
	facts = ai.PickFacts(facts, kw, factBudget)
	terms := append(append([]string{}, cls.Topics...), kw...)
	if len(terms) > 25 {
		terms = terms[:25]
	}
	var found []store.SiteSnippet
	if !c.SiteOff {
		if found, err = s.st.SearchSite(ctx, terms, 5); err != nil {
			s.log.Warn("Suche in der Webseite", "err", err)
		}
	}
	var snips []ai.Snippet
	for _, f := range found {
		snips = append(snips, ai.Snippet{URL: f.URL, Title: f.Title, Text: f.Text})
	}
	snips = ai.PickSnippets(snips, siteBudget)
	for _, f := range facts {
		info.Facts = append(info.Facts, f.Title)
	}
	seen := map[string]bool{}
	for _, sn := range snips {
		if !seen[sn.URL] {
			seen[sn.URL] = true
			info.Pages = append(info.Pages, sn.URL)
		}
	}

	hist := s.aiHistory(ctx, m, f)
	for i := range hist {
		hist[i].Text = redact(hist[i].Text)
	}
	draft, err := cl.Chat(ctx, ai.DraftPrompt(ai.DraftInput{
		Hotel: s.brand(ctx).Name, Address: c.Address, Tone: c.Tone, Role: c.Role, Greeting: c.Greeting, Length: c.Length,
		Language: c.Language, Instructions: c.Instructions, Avoid: c.Avoid, Example: c.Example,
		Subject: redact(m.Subject), FromName: m.FromName, FromAddr: fromAddr, Body: body,
		Class: cls, Facts: facts, Snippets: snips, History: hist, Today: now,
	}), ai.Options{MaxTokens: draftTokens(c.Length), Temperature: c.temperature()})
	if err != nil {
		return nil, err
	}
	res.draft = ai.CleanDraft(draft)
	if res.draft == "" {
		return nil, errors.New("das Modell hat keinen Text geliefert")
	}
	b, _ := json.Marshal(info)
	res.info = string(b)
	return res, nil
}

func draftTokens(length string) int {
	switch length {
	case "kurz":
		return 450
	case "ausfuehrlich":
		return 1100
	}
	return 700
}

// --- Webseite einlesen -------------------------------------------------------------

func (s *Server) siteResult(ctx context.Context) siteResult {
	var r siteResult
	_ = json.Unmarshal([]byte(s.st.Setting(ctx, SettingAISite)), &r)
	return r
}

// maybeRefreshSite liest die Webseite einmal täglich neu ein (nach einem
// Fehler frühestens nach 6 Stunden wieder).
func (s *Server) maybeRefreshSite(ctx context.Context, c aiConfig) {
	if c.SiteURL == "" || !c.SiteDaily {
		return
	}
	r := s.siteResult(ctx)
	due := time.Since(time.Unix(r.OK, 0)) > 24*time.Hour && time.Since(time.Unix(r.Last, 0)) > 6*time.Hour
	if due {
		s.startCrawl(ctx, c.SiteURL)
	}
}

// startCrawl liest die Webseite im Hintergrund ein; false, wenn schon ein Lauf aktiv ist.
func (s *Server) startCrawl(ctx context.Context, site string) bool {
	s.ai.mu.Lock()
	if s.ai.siteRunning {
		s.ai.mu.Unlock()
		return false
	}
	s.ai.siteRunning = true
	s.ai.mu.Unlock()
	go func() {
		defer func() {
			s.ai.mu.Lock()
			s.ai.siteRunning = false
			s.ai.mu.Unlock()
		}()
		s.crawlSite(context.WithoutCancel(ctx), site)
	}()
	return true
}

func (s *Server) crawlSite(ctx context.Context, site string) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	r := s.siteResult(ctx)
	r.Last, r.Error, r.Problems = time.Now().Unix(), "", nil
	save := func() {
		if len(r.Problems) > 20 {
			r.Problems = r.Problems[:20]
		}
		b, _ := json.Marshal(r)
		_ = s.st.SetSetting(ctx, SettingAISite, string(b))
	}
	start, err := ai.ParseStart(site)
	if err != nil {
		r.Error = err.Error()
		save()
		return
	}
	cr := &ai.Crawler{HTTP: s.ai.http}
	if s.ai.http != nil {
		cr.Delay = time.Millisecond
	}
	pages, problems, err := cr.Crawl(ctx, start)
	r.Problems = problems
	if err != nil {
		r.Error = err.Error()
		s.log.Warn("Webseite einlesen fehlgeschlagen", "adresse", site, "err", err)
		save()
		return
	}
	sp := make([]store.SitePage, 0, len(pages))
	for _, p := range pages {
		sp = append(sp, store.SitePage{URL: p.URL, Title: p.Title, Chunks: ai.Chunks(p.Text, siteChunkSize)})
	}
	if err := s.st.ReplaceSite(ctx, sp); err != nil {
		r.Error = err.Error()
		save()
		return
	}
	r.OK, r.Pages = time.Now().Unix(), len(pages)
	save()
	s.log.Info("Webseite eingelesen", "adresse", site, "seiten", len(pages))
}

// --- API: Vorschlag zu einer Mail ----------------------------------------------------

func (s *Server) aiView(ctx context.Context, m *store.Message, f *store.Folder) map[string]any {
	c := s.aiConfig(ctx)
	out := map[string]any{"enabled": c.Enabled, "status": ""}
	if !c.Enabled || m.MessageID == "" {
		return out
	}
	out["blocked"] = blockedBy(s.aiBlocked(ctx), m.FromAddr)
	if _, dom, ok := strings.Cut(strings.ToLower(m.FromAddr), "@"); ok && !risk.Freemail(dom) {
		out["domain"] = dom // ganze Domain sperrbar (nicht bei gmail.com & Co.)
	}
	d, err := s.st.AIDraft(ctx, f.AccountID, m.MessageID)
	if err != nil {
		return out
	}
	out["status"] = d.Status
	out["category"] = d.Category
	out["categoryLabel"] = ai.Categories[d.Category]
	out["draft"] = d.Draft
	out["gaps"] = ai.OpenGaps(d.Draft)
	out["note"] = d.Note
	out["model"] = d.Model
	out["seconds"] = d.Seconds
	out["updatedAt"] = d.UpdatedAt
	if d.Status == store.AIWaiting {
		out["position"] = s.st.AIQueuePosition(ctx, f.AccountID, m.MessageID)
	}
	if d.Info != "" {
		var in aiInfo
		if json.Unmarshal([]byte(d.Info), &in) == nil {
			out["info"] = in
		}
	}
	return out
}

func (s *Server) handleMessageAI(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	m, f, err := s.allowedMessage(r, id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Nachricht nicht gefunden")
		return
	}
	writeJSON(w, s.aiView(r.Context(), m, f))
}

func (s *Server) handleRequestAI(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	m, f, err := s.allowedMessage(r, id)
	if err != nil {
		httpError(w, http.StatusNotFound, "Nachricht nicht gefunden")
		return
	}
	ctx := r.Context()
	if !s.aiConfig(ctx).Enabled {
		httpError(w, http.StatusBadRequest, "Der KI-Assistent ist nicht eingeschaltet.")
		return
	}
	if m.MessageID == "" {
		httpError(w, http.StatusBadRequest, "Diese Mail hat keine Message-ID – dafür ist kein Vorschlag möglich.")
		return
	}
	if m.Phish >= risk.Likely {
		httpError(w, http.StatusBadRequest, "Bei Phishing-Verdacht gibt es keinen Vorschlag.")
		return
	}
	if err := s.st.RequestAIDraft(ctx, f.AccountID, m.MessageID, m.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.aiWake()
	writeJSON(w, s.aiView(ctx, m, f))
}

// --- Hotel-Infos -----------------------------------------------------------------

func (s *Server) handleFacts(w http.ResponseWriter, r *http.Request) {
	fs, err := s.st.Facts(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if fs == nil {
		fs = []store.Fact{}
	}
	writeJSON(w, fs)
}

func (s *Server) handleSaveFact(w http.ResponseWriter, r *http.Request) {
	var in store.Fact
	if err := readJSON(w, r, &in, 16384); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	in.Category = strings.TrimSpace(in.Category)
	in.Title = strings.TrimSpace(in.Title)
	in.Content = strings.TrimSpace(in.Content)
	switch {
	case in.Title == "" || in.Content == "":
		httpError(w, http.StatusBadRequest, "Bitte Stichwort und Information angeben.")
		return
	case utf8.RuneCountInString(in.Category) > 60 || utf8.RuneCountInString(in.Title) > 100 || utf8.RuneCountInString(in.Content) > 2000:
		httpError(w, http.StatusBadRequest, "Zu lang: Bereich höchstens 60, Stichwort 100, Information 2000 Zeichen.")
		return
	case hasCtl(in.Category) || hasCtl(in.Title):
		httpError(w, http.StatusBadRequest, "ungültige Zeichen")
		return
	}
	ctx := r.Context()
	if in.ID == 0 {
		if all, err := s.st.Facts(ctx); err == nil && len(all) >= maxFacts {
			httpError(w, http.StatusBadRequest, fmt.Sprintf("Höchstens %d Hotel-Infos.", maxFacts))
			return
		}
	}
	id, err := s.st.SaveFact(ctx, &in, userFrom(r).ID)
	if errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusNotFound, "Eintrag nicht gefunden")
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, userFrom(r).ID, "fact.save", in.Title, s.clientIP(r))
	writeJSON(w, map[string]any{"id": id})
}

func (s *Server) handleDeleteFact(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		httpError(w, http.StatusBadRequest, "ungültige ID")
		return
	}
	if err := s.st.DeleteFact(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusNotFound, "Eintrag nicht gefunden")
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(r.Context(), userFrom(r).ID, "fact.delete", fmt.Sprintf("#%d", id), s.clientIP(r))
	writeJSON(w, map[string]any{"ok": true})
}

// --- Einstellungen ----------------------------------------------------------------

func (s *Server) handleAISettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	stats, _ := s.st.AIStats(ctx)
	pages, chunks, _ := s.st.SiteStats(ctx)
	list, _ := s.st.SitePages(ctx, 300)
	s.ai.mu.Lock()
	running := s.ai.siteRunning
	s.ai.mu.Unlock()
	if list == nil {
		list = []string{}
	}
	// welche Anbieter einen gespeicherten Schlüssel haben (der Schlüssel selbst geht nie hinaus)
	keys := map[string]bool{}
	for k := range s.aiKeys(ctx) {
		keys[k] = true
	}
	cats := make([]map[string]string, 0, len(ai.CategoryOrder))
	for _, id := range ai.CategoryOrder {
		cats = append(cats, map[string]string{"id": id, "label": ai.Categories[id]})
	}
	writeJSON(w, map[string]any{"config": s.aiConfig(ctx), "blocked": s.aiBlocked(ctx), "stats": stats, "kinds": ai.Kinds, "keySaved": keys, "categories": cats,
		"site": map[string]any{"result": s.siteResult(ctx), "running": running, "pages": pages, "chunks": chunks, "list": list}})
}

var modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,119}$`)

// checkAIURL: http(s)-Adresse mit Rechnername, ohne Zugangsdaten und Suchteil. Ollama ohne Pfad,
// andere Dienste mit Pfad (z. B. /v1). Außer im eigenen Netz (Ollama, eigener Dienst) nur https.
func checkAIURL(provider, raw string) (string, error) {
	u, err := ai.ParseStart(raw)
	if provider == "ollama" {
		if err != nil || u.RawQuery != "" || (u.Path != "/" && u.Path != "") {
			return "", errors.New("Adresse von Ollama: z. B. http://ollama:11434")
		}
		return strings.TrimSuffix(u.String(), "/"), nil
	}
	if err != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("bitte die Adresse des Dienstes angeben, z. B. https://…/v1")
	}
	if provider == "azure" && u.Scheme != "https" {
		return "", errors.New("Azure nur über https")
	}
	return strings.TrimSuffix(u.String(), "/"), nil
}

type aiIn struct {
	aiConfig
	APIKey   string   `json:"apiKey"`   // neu eingegeben (leer = gespeicherten behalten)
	ClearKey bool     `json:"clearKey"` // gespeicherten Schlüssel löschen
	Blocked  []string `json:"blocked"`  // Absender ohne KI-Vorschläge (nil = unverändert)
}

const (
	maxAIText    = 2000
	maxAIShort   = 100
	maxAIKeySize = 400
)

// validAI prüft und bereinigt die Einstellungen; Fehlertexte gehen an den Benutzer.
func validAI(in *aiConfig) error {
	if in.Provider == "" {
		in.Provider = "ollama"
	}
	k := ai.KindByID(in.Provider)
	if k == nil {
		return errors.New("Bitte einen Anbieter wählen.")
	}
	var err error
	if k.URL != "" {
		in.URL = ""
	} else if in.URL, err = checkAIURL(in.Provider, in.URL); err != nil {
		return err
	}
	in.Model = strings.TrimSpace(in.Model)
	if !modelRe.MatchString(in.Model) {
		return errors.New("Bitte das Modell angeben („Modelle laden“ zeigt die verfügbaren).")
	}
	if !k.Local && in.Enabled && !in.CloudConsent {
		return errors.New("Bei einem Cloud-Anbieter verlassen Gästemails das Haus. Bitte den Datenschutz-Hinweis bestätigen.")
	}
	if in.Address != "du" {
		in.Address = "Sie"
	}
	if in.Length != "kurz" && in.Length != "ausfuehrlich" {
		in.Length = "mittel"
	}
	if in.Language != "de" {
		in.Language = "gast"
	}
	if in.Creativity != "mittel" && in.Creativity != "hoch" {
		in.Creativity = "niedrig"
	}
	for _, f := range []struct {
		v    *string
		max  int
		name string
	}{{&in.Tone, 800, "Stil"}, {&in.Role, maxAIShort, "Wer antwortet"}, {&in.Greeting, maxAIShort, "Anrede"},
		{&in.Instructions, maxAIText, "Weitere Anweisungen"}, {&in.Avoid, 1000, "Niemals"}, {&in.Example, maxAIText, "Beispielantwort"}} {
		*f.v = strings.TrimSpace(*f.v)
		if utf8.RuneCountInString(*f.v) > f.max {
			return fmt.Errorf("%s: höchstens %d Zeichen.", f.name, f.max)
		}
	}
	if hasCtl(in.Role) || hasCtl(in.Greeting) {
		return errors.New("ungültige Zeichen")
	}
	if in.Categories == nil { // nicht angegeben: Standard
		in.Categories = ai.DefaultDraftCategories
	}
	cats := []string{}
	for _, c := range ai.CategoryOrder { // nur bekannte, feste Reihenfolge
		if slices.Contains(in.Categories, c) {
			cats = append(cats, c)
		}
	}
	in.Categories = cats
	if in.MaxAgeDays < 1 || in.MaxAgeDays > 30 {
		return errors.New("Automatisch bearbeiten: 1 bis 30 Tage.")
	}
	in.SiteURL = strings.TrimSpace(in.SiteURL)
	if in.SiteURL != "" {
		u, err := ai.ParseStart(in.SiteURL)
		if err != nil {
			return err
		}
		in.SiteURL = u.String()
	}
	return nil
}

func (s *Server) handleSaveAI(w http.ResponseWriter, r *http.Request) {
	var in aiIn
	if err := readJSON(w, r, &in, 65536); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if err := validAI(&in.aiConfig); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	var blocked []string
	if in.Blocked != nil {
		var err error
		if blocked, err = cleanBlockList(in.Blocked); err != nil {
			httpError(w, http.StatusBadRequest, "Keine KI-Vorschläge für: "+err.Error())
			return
		}
	}
	key := strings.TrimSpace(in.APIKey)
	if len(key) > maxAIKeySize || hasCtl(key) || strings.ContainsAny(key, " \t") {
		httpError(w, http.StatusBadRequest, "Der API-Schlüssel sieht nicht gültig aus.")
		return
	}
	k := ai.KindByID(in.Provider)
	if in.Enabled && k.NeedsKey && key == "" && (in.ClearKey || s.aiKey(ctx, in.Provider) == "") {
		httpError(w, http.StatusBadRequest, "Bitte den API-Schlüssel des Anbieters eintragen.")
		return
	}
	if in.ClearKey || key != "" {
		if err := s.setAIKey(ctx, in.Provider, key); err != nil {
			s.internalError(w, r, err)
			return
		}
		what := "gelöscht"
		if key != "" {
			what = "gespeichert"
		}
		s.st.Audit(ctx, userFrom(r).ID, "settings.ai.key", in.Provider+": Schlüssel "+what, s.clientIP(r))
	}
	if blocked != nil {
		if err := s.setAIBlocked(ctx, blocked); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	old := s.aiConfig(ctx)
	b, _ := json.Marshal(in.aiConfig)
	if err := s.st.SetSetting(ctx, SettingAI, string(b)); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.st.Audit(ctx, userFrom(r).ID, "settings.ai", fmt.Sprintf("an=%v auto=%v anbieter=%s modell=%s", in.Enabled, in.Auto, in.Provider, in.Model), s.clientIP(r))
	// neue Webseite: gleich einlesen
	if in.Enabled && in.SiteURL != "" && in.SiteURL != old.SiteURL {
		s.startCrawl(ctx, in.SiteURL)
	}
	s.aiWake()
	s.handleAISettings(w, r)
}

// handleTestAI prüft den Zugang und liefert die Modelle des Anbieters.
func (s *Server) handleTestAI(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Provider string `json:"provider"`
		URL      string `json:"url"`
		Model    string `json:"model"`
		APIKey   string `json:"apiKey"`
	}
	if err := readJSON(w, r, &in, 4096); err != nil {
		httpError(w, http.StatusBadRequest, "ungültige Anfrage")
		return
	}
	if in.Provider == "" {
		in.Provider = "ollama"
	}
	k := ai.KindByID(in.Provider)
	if k == nil {
		httpError(w, http.StatusBadRequest, "unbekannter Anbieter")
		return
	}
	u := in.URL
	if k.URL == "" {
		var err error
		if u, err = checkAIURL(in.Provider, in.URL); err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	key := strings.TrimSpace(in.APIKey)
	if key == "" {
		key = s.aiKey(r.Context(), in.Provider)
	}
	cl, err := ai.New(in.Provider, u, key, in.Model, s.ai.http)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	models, err := cl.Models(ctx)
	if err != nil {
		httpError(w, http.StatusBadGateway, aiErrorText(err))
		return
	}
	if models == nil {
		models = []string{}
	}
	writeJSON(w, map[string]any{"ok": true, "models": models, "hasModel": ai.HasModel(models, strings.TrimSpace(in.Model))})
}

func (s *Server) handleCrawlSite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c := s.aiConfig(ctx)
	if c.SiteURL == "" {
		httpError(w, http.StatusBadRequest, "Bitte zuerst die Adresse der Webseite speichern.")
		return
	}
	if !s.startCrawl(ctx, c.SiteURL) {
		httpError(w, http.StatusConflict, "Die Webseite wird gerade eingelesen.")
		return
	}
	s.st.Audit(ctx, userFrom(r).ID, "ai.site", c.SiteURL, s.clientIP(r))
	s.handleAISettings(w, r)
}

// aiHistory liest die letzten früheren Mails desselben Gesprächs – nur aus demselben
// Postfach (keine Inhalte aus Postfächern anderer Mitarbeiter).
func (s *Server) aiHistory(ctx context.Context, m *store.Message, f *store.Folder) []ai.Turn {
	thread, err := s.st.Thread(ctx, m)
	if err != nil {
		return nil
	}
	acc, _ := s.st.Account(ctx, f.AccountID)
	var earlier []*store.Message
	for _, x := range thread {
		if x.Key() != m.Key() && x.Date <= m.Date {
			earlier = append(earlier, x)
		}
	}
	if len(earlier) > historyMails {
		earlier = earlier[len(earlier)-historyMails:]
	}
	var out []ai.Turn
	for _, x := range earlier {
		xf, err := s.st.Folder(ctx, x.FolderID)
		if err != nil || xf.AccountID != f.AccountID {
			continue
		}
		raw, err := s.rawMessage(ctx, x, xf, "ki-verlauf")
		if err != nil {
			continue
		}
		p, err := mailparse.Parse(raw)
		if err != nil {
			continue
		}
		text := p.Text
		if strings.TrimSpace(text) == "" && p.HTML != "" {
			text = mailparse.HTMLToText(p.HTML)
		}
		hotel := xf.SpecialUse == "\\Sent" || (acc != nil && acc.Email != "" && strings.EqualFold(x.FromAddr, acc.Email))
		out = append(out, ai.Turn{FromHotel: hotel, Date: time.Unix(x.Date, 0), Text: ai.StripQuoted(text)})
	}
	return out
}
