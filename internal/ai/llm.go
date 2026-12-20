package ai

// Anbieter für das Sprachmodell. Standard ist Ollama im eigenen Haus. Cloud-Anbieter
// (OpenAI, Anthropic, Google, Mistral, xAI, Azure oder ein OpenAI-kompatibler Dienst)
// sind möglich – dann verlassen Gästemails das Haus. Die Oberfläche verlangt dafür
// eine ausdrückliche Bestätigung (Auftragsverarbeitungsvertrag), und Kontaktdaten
// werden vorher geschwärzt (Redact).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Options steuern eine Anfrage.
type Options struct {
	JSON        bool    // Antwort als JSON-Objekt (Einordnung)
	MaxTokens   int     // Länge der Antwort
	Temperature float64 // 0 = sachlich … 1 = frei (nicht jeder Anbieter nimmt das an)
}

func (o Options) withDefaults() Options {
	if o.MaxTokens <= 0 {
		o.MaxTokens = 700
	}
	if o.Temperature <= 0 {
		o.Temperature = 0.3
	}
	return o
}

// LLM ist ein Sprachmodell bei einem Anbieter.
type LLM interface {
	Chat(ctx context.Context, msgs []Message, o Options) (string, error)
	Models(ctx context.Context) ([]string, error)
}

// Kind beschreibt einen Anbieter für die Einstellungen.
type Kind struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Local    bool   `json:"local"`    // im eigenen Haus – keine Daten nach außen
	URL      string `json:"url"`      // feste Adresse ("" = vom Haus einzutragen)
	NeedsKey bool   `json:"needsKey"` // API-Schlüssel nötig
	Hint     string `json:"hint"`
}

var Kinds = []Kind{
	{ID: "ollama", Label: "Ollama – lokal im eigenen Haus", Local: true,
		Hint: "Adresse des Ollama-Servers, z. B. http://ollama:11434 oder http://192.168.1.11:11434"},
	{ID: "openai", Label: "OpenAI (ChatGPT)", URL: "https://api.openai.com/v1", NeedsKey: true},
	{ID: "anthropic", Label: "Anthropic (Claude)", URL: "https://api.anthropic.com", NeedsKey: true},
	{ID: "gemini", Label: "Google Gemini", URL: "https://generativelanguage.googleapis.com/v1beta/openai", NeedsKey: true},
	{ID: "mistral", Label: "Mistral AI (Frankreich, EU)", URL: "https://api.mistral.ai/v1", NeedsKey: true},
	{ID: "xai", Label: "xAI (Grok)", URL: "https://api.x.ai/v1", NeedsKey: true},
	{ID: "azure", Label: "Microsoft Azure OpenAI (eigene Ressource, EU-Rechenzentrum wählbar)", NeedsKey: true,
		Hint: "Adresse der Ressource mit /openai/v1, z. B. https://mein-hotel.openai.azure.com/openai/v1 – als Modell den Namen der Bereitstellung eintragen"},
	{ID: "compat", Label: "Anderer Dienst mit OpenAI-Schnittstelle (z. B. IONOS, DeepSeek, LM Studio)", NeedsKey: true,
		Hint: "Basisadresse der Schnittstelle, z. B. https://openai.inference.de-txl.ionos.com/v1"},
}

// KindByID liefert den Anbieter (unbekannt → nil).
func KindByID(id string) *Kind {
	for i := range Kinds {
		if Kinds[i].ID == id {
			return &Kinds[i]
		}
	}
	return nil
}

// New baut den Zugang zum Anbieter. baseURL gilt nur, wo der Anbieter keine feste Adresse hat.
func New(kind, baseURL, key, model string, hc *http.Client) (LLM, error) {
	k := KindByID(kind)
	if k == nil {
		return nil, fmt.Errorf("unbekannter Anbieter %q", kind)
	}
	if k.URL != "" {
		baseURL = k.URL
	}
	if strings.TrimSpace(baseURL) == "" {
		return nil, errors.New("bitte die Adresse des KI-Dienstes eintragen")
	}
	if k.NeedsKey && key == "" {
		return nil, errors.New("bitte den API-Schlüssel des Anbieters eintragen")
	}
	if kind == "ollama" {
		return &Client{BaseURL: baseURL, Model: model, HTTP: hc}, nil // ohne hc: lange Zeitgrenze für schwache Rechner
	}
	if hc == nil {
		hc = &http.Client{Timeout: 3 * time.Minute}
	}
	switch kind {
	case "anthropic":
		return &anthropicLLM{base: strings.TrimRight(baseURL, "/"), key: key, model: model, hc: hc}, nil
	default:
		return &openAILLM{kind: kind, base: strings.TrimRight(baseURL, "/"), key: key, model: model, hc: hc}, nil
	}
}

// --- gemeinsame Hilfen ------------------------------------------------------------------

func postJSON(ctx context.Context, hc *http.Client, url string, hdr map[string]string, body any) (int, []byte, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	return do(hc, req)
}

func getJSON(ctx context.Context, hc *http.Client, url string, hdr map[string]string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	return do(hc, req)
}

func do(hc *http.Client, req *http.Request) (int, []byte, error) {
	res, err := hc.Do(req)
	if err != nil {
		return 0, nil, wrapNet(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	return res.StatusCode, data, err
}

// apiError macht aus einer Fehlerantwort einen verständlichen Text.
func apiError(name string, code int, data []byte) error {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := ""
	if json.Unmarshal(data, &e) == nil {
		msg = e.Error.Message
	} else {
		var list []struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &list) == nil && len(list) > 0 {
			msg = list[0].Error.Message
		}
	}
	msg = Truncate(oneLine(msg), 200)
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%s: API-Schlüssel ungültig oder ohne Berechtigung (%s)", name, msg)
	case http.StatusNotFound:
		return fmt.Errorf("%s: Modell oder Adresse nicht gefunden – Modellnamen prüfen (%s)", name, msg)
	case http.StatusTooManyRequests:
		return fmt.Errorf("%s: Kontingent oder Anfragegrenze erreicht – später erneut versuchen oder Guthaben prüfen (%s)", name, msg)
	case http.StatusPaymentRequired:
		return fmt.Errorf("%s: Abrechnung prüfen – kein Guthaben (%s)", name, msg)
	}
	if msg == "" {
		return fmt.Errorf("%s antwortet mit Status %d", name, code)
	}
	return fmt.Errorf("%s: %s", name, msg)
}

// --- OpenAI und Dienste mit derselben Schnittstelle ---------------------------------------

type openAILLM struct {
	kind, base, key, model string
	hc                     *http.Client
}

func (c *openAILLM) name() string { return KindByID(c.kind).Label }

func (c *openAILLM) headers() map[string]string {
	if c.kind == "azure" {
		return map[string]string{"api-key": c.key}
	}
	if c.key == "" {
		return nil
	}
	return map[string]string{"Authorization": "Bearer " + c.key}
}

func (c *openAILLM) Chat(ctx context.Context, msgs []Message, o Options) (string, error) {
	o = o.withDefaults()
	body := map[string]any{"model": c.model, "messages": msgs}
	switch c.kind {
	case "openai", "azure":
		// Neuere Modelle dort nehmen nur diese Längenangabe und keine eigene Temperatur an.
		body["max_completion_tokens"] = o.MaxTokens * 6 // Denkschritte zählen mit
	default:
		body["max_tokens"] = o.MaxTokens
		body["temperature"] = o.Temperature
	}
	if o.JSON && c.kind != "compat" {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	code, data, err := postJSON(ctx, c.hc, c.base+"/chat/completions", c.headers(), body)
	if err != nil {
		return "", err
	}
	if code != http.StatusOK {
		return "", apiError(c.name(), code, data)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
				Refusal string `json:"refusal"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &out); err != nil || len(out.Choices) == 0 {
		return "", fmt.Errorf("%s: unerwartete Antwort", c.name())
	}
	if m := out.Choices[0].Message; m.Content == "" && m.Refusal != "" {
		return "", fmt.Errorf("%s hat die Anfrage abgelehnt: %s", c.name(), Truncate(m.Refusal, 200))
	}
	return out.Choices[0].Message.Content, nil
}

func (c *openAILLM) Models(ctx context.Context) ([]string, error) {
	code, data, err := getJSON(ctx, c.hc, c.base+"/models", c.headers())
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, apiError(c.name(), code, data)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("%s: unerwartete Antwort – ist die Adresse richtig?", c.name())
	}
	var ids []string
	for _, m := range out.Data {
		id := strings.TrimPrefix(m.ID, "models/") // Google liefert „models/…“
		if id != "" && chatModel(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// chatModel blendet Modelle aus, die keine Texte schreiben (Bilder, Sprache, Vektoren …).
func chatModel(id string) bool {
	id = strings.ToLower(id)
	for _, x := range []string{"embed", "whisper", "tts", "dall-e", "image", "audio", "moderation", "transcribe", "realtime", "search", "vision-preview", "aqa", "imagen", "veo"} {
		if strings.Contains(id, x) {
			return false
		}
	}
	return true
}

// --- Anthropic ----------------------------------------------------------------------------

type anthropicLLM struct {
	base, key, model string
	hc               *http.Client
}

const anthropicName = "Anthropic"

func (c *anthropicLLM) headers() map[string]string {
	return map[string]string{"x-api-key": c.key, "anthropic-version": "2026-10-21"}
}

func (c *anthropicLLM) Chat(ctx context.Context, msgs []Message, o Options) (string, error) {
	o = o.withDefaults()
	var system []string
	var conv []Message
	for _, m := range msgs {
		if m.Role == "system" {
			system = append(system, m.Content)
		} else {
			conv = append(conv, m)
		}
	}
	// Keine Temperatur (wird nicht mehr angenommen); Denkschritte zählen zur Länge – daher großzügig.
	body := map[string]any{"model": c.model, "max_tokens": 16000, "messages": conv}
	if len(system) > 0 {
		body["system"] = strings.Join(system, "\n\n")
	}
	code, data, err := postJSON(ctx, c.hc, c.base+"/v1/messages", c.headers(), body)
	if err != nil {
		return "", err
	}
	if code != http.StatusOK {
		return "", apiError(anthropicName, code, data)
	}
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", fmt.Errorf("%s: unerwartete Antwort", anthropicName)
	}
	if out.StopReason == "refusal" {
		return "", fmt.Errorf("%s hat die Anfrage abgelehnt", anthropicName)
	}
	var sb strings.Builder
	for _, b := range out.Content {
		if b.Type == "text" {
			sb.WriteString(b.Text)
		}
	}
	return sb.String(), nil
}

func (c *anthropicLLM) Models(ctx context.Context) ([]string, error) {
	code, data, err := getJSON(ctx, c.hc, c.base+"/v1/models?limit=100", c.headers())
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, apiError(anthropicName, code, data)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("%s: unerwartete Antwort", anthropicName)
	}
	ids := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		ids = append(ids, m.ID)
	}
	return ids, nil // neueste zuerst, wie vom Anbieter geliefert
}
