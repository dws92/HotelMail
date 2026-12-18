// Package ai: Antwortvorschläge mit einem lokalen Sprachmodell (Ollama).
//
// Alles bleibt im Haus: HotelMail spricht nur mit dem eigenen Ollama-Server
// (z. B. http://ollama:11434 im Docker-Netz). Das Modell bekommt die Gästemail,
// die passenden Hotel-Infos und Auszüge der eigenen Webseite und schreibt
// daraus einen Vorschlag. Es kann nichts ausführen – der Vorschlag ist nur
// Text, den ein Mitarbeiter prüft und selbst abschickt.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// ErrUnreachable: Ollama antwortet nicht (Container aus, falsche Adresse).
var ErrUnreachable = errors.New("Ollama ist nicht erreichbar")

type Client struct {
	BaseURL string // z. B. http://ollama:11434
	Model   string // z. B. qwen2.5:3b
	HTTP    *http.Client
}

type Message struct {
	Role    string `json:"role"` // system | user | assistant
	Content string `json:"content"`
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	// Auf einem NAS ohne Grafikkarte kann eine Antwort mehrere Minuten dauern.
	return &http.Client{Timeout: 10 * time.Minute}
}

func (c *Client) url(path string) string { return strings.TrimRight(c.BaseURL, "/") + path }

func wrapNet(err error) error {
	var ne net.Error
	var oe *net.OpError
	if errors.As(err, &oe) || (errors.As(err, &ne) && !ne.Timeout()) {
		return fmt.Errorf("%w (%v)", ErrUnreachable, err)
	}
	return err
}

// Chat schickt die Nachrichten an das Modell. asJSON verlangt eine Antwort
// als JSON-Objekt (für die Einordnung).
func (c *Client) Chat(ctx context.Context, msgs []Message, asJSON bool) (string, error) {
	body := map[string]any{
		// keine eigene Haltezeit: es gilt OLLAMA_KEEP_ALIVE des Ollama-Servers
		"model": c.Model, "messages": msgs, "stream": false,
		// num_predict begrenzt die Länge (und damit die Rechenzeit auf schwachen Rechnern)
		"options": map[string]any{"temperature": 0.3, "num_ctx": 8192, "num_predict": 700},
	}
	if asJSON {
		body["format"] = "json"
		body["options"].(map[string]any)["temperature"] = 0.1
		body["options"].(map[string]any)["num_predict"] = 300
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/api/chat"), bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http().Do(req)
	if err != nil {
		return "", wrapNet(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return "", err
	}
	var out struct {
		Message Message `json:"message"`
		Error   string  `json:"error"`
	}
	_ = json.Unmarshal(data, &out)
	if res.StatusCode != http.StatusOK {
		if out.Error != "" {
			if strings.Contains(out.Error, "not found") {
				return "", fmt.Errorf("Modell „%s“ ist in Ollama nicht vorhanden – bitte mit „ollama pull %s“ laden", c.Model, c.Model)
			}
			return "", fmt.Errorf("Ollama: %s", out.Error)
		}
		return "", fmt.Errorf("Ollama antwortet mit Status %d", res.StatusCode)
	}
	return out.Message.Content, nil
}

// Models listet die in Ollama geladenen Modelle (für „Verbindung testen“).
func (c *Client) Models(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/api/tags"), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http().Do(req)
	if err != nil {
		return nil, wrapNet(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Ollama antwortet mit Status %d – ist die Adresse richtig?", res.StatusCode)
	}
	var out struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("unerwartete Antwort – ist das wirklich Ollama? (%v)", err)
	}
	names := make([]string, 0, len(out.Models))
	for _, m := range out.Models {
		names = append(names, m.Name)
	}
	return names, nil
}

// HasModel: ist das Modell geladen? „qwen2.5:3b“ passt auch ohne/mit „:latest“.
func HasModel(models []string, want string) bool {
	norm := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		if !strings.Contains(s, ":") {
			s += ":latest"
		}
		return s
	}
	for _, m := range models {
		if norm(m) == norm(want) {
			return true
		}
	}
	return false
}
