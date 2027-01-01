// Package smtpx baut ausgehende Nachrichten (MIME) und versendet sie per SMTP.
package smtpx

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"hotelmail/internal/mailparse"
	"hotelmail/internal/secret"
	"hotelmail/internal/store"
)

type Draft struct {
	From          *mail.Address
	ReplyTo       *mail.Address
	To, Cc, Bcc   []*mail.Address
	Subject       string
	Body          string // Klartext (bei HTML: die daraus erzeugte Textfassung)
	HTML          string // im Editor verfasst, bereits bereinigt (leer = nur Klartext)
	SignatureHTML string // bereits bereinigt
	InReplyTo     string
	References    string
	Attachments   []File // angehängte Dateien
	IsDraft       bool   // Entwurf: Empfänger dürfen fehlen
	AutoReply     bool   // automatische Antwort: Auto-Submitted (RFC 3834), keine Abwesenheitsnotizen zurück
}

// File ist ein Dateianhang.
type File struct {
	Name        string
	ContentType string
	Data        []byte
}

// SignatureMark markiert im Editor-HTML die Stelle der Signatur (wie in Outlook:
// zwischen eigenem Text und Zitat). Fehlt die Marke, steht die Signatur am Ende.
const SignatureMark = "[[hm-signatur]]"

var markRe = regexp.MustCompile(`(?i)<(div|p)>\s*` + regexp.QuoteMeta(SignatureMark) + `\s*</(div|p)>`)

// ParseList liest eine Empfängerliste ("Max <max@x.de>, info@y.de").
func ParseList(s string) ([]*mail.Address, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if strings.ContainsAny(s, "\r\n") {
		return nil, errors.New("ungültige Empfängerliste")
	}
	list, err := mail.ParseAddressList(s)
	if err != nil {
		return nil, fmt.Errorf("ungültige Adresse in %q", s)
	}
	return list, nil
}

func clean(s string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(s) }

// Build erzeugt die fertige Nachricht (multipart/alternative: Text + HTML).
func Build(d *Draft) ([]byte, string, error) {
	if d.From == nil || (!d.IsDraft && len(d.To)+len(d.Cc)+len(d.Bcc) == 0) {
		return nil, "", errors.New("Absender und mindestens ein Empfänger erforderlich")
	}
	var h gomail.Header
	h.SetDate(time.Now())
	h.SetAddressList("From", toGo([]*mail.Address{d.From}))
	if d.ReplyTo != nil {
		h.SetAddressList("Reply-To", toGo([]*mail.Address{d.ReplyTo}))
	}
	h.SetAddressList("To", toGo(d.To))
	if len(d.Cc) > 0 {
		h.SetAddressList("Cc", toGo(d.Cc))
	}
	// BCC steht bewusst NICHT im Kopf – nur im SMTP-Umschlag.
	h.SetSubject(clean(d.Subject))
	domain := "localhost"
	if i := strings.LastIndexByte(d.From.Address, '@'); i >= 0 {
		domain = d.From.Address[i+1:]
	}
	rnd := make([]byte, 12)
	_, _ = rand.Read(rnd)
	msgID := hex.EncodeToString(rnd) + "@" + domain
	h.SetMessageID(msgID)
	if d.InReplyTo != "" {
		h.Set("In-Reply-To", "<"+strings.Trim(clean(d.InReplyTo), "<>")+">")
	}
	if d.References != "" {
		h.Set("References", clean(d.References))
	}
	h.Set("User-Agent", "HotelMail")
	if d.AutoReply {
		h.Set("Auto-Submitted", "auto-replied")
		h.Set("X-Auto-Response-Suppress", "All")
		h.Set("Precedence", "auto_reply")
	}

	text := strings.ReplaceAll(d.Body, "\r\n", "\n")
	plain := text
	inline := d.HTML != "" && strings.Contains(d.HTML, SignatureMark)
	sigText := ""
	if d.SignatureHTML != "" {
		sigText = "-- \n" + mailparse.HTMLToText(d.SignatureHTML)
	}
	if inline {
		plain = strings.Replace(plain, SignatureMark, sigText, 1)
		plain = strings.ReplaceAll(plain, SignatureMark, "")
	} else if sigText != "" {
		plain += "\n\n" + sigText
	}
	ex := &imageExtractor{domain: domain}
	var content string
	if d.HTML != "" {
		content = ex.replace(d.HTML, "bild")
	} else {
		content = strings.ReplaceAll(html.EscapeString(text), "\n", "<br>\n")
	}
	sig := ex.replace(d.SignatureHTML, "signatur")
	if ex.err != nil {
		return nil, "", ex.err
	}
	images := ex.imgs
	sigBlock := ""
	if sig != "" {
		sigBlock = "<div class=\"signature\">" + sig + "</div>"
	}
	if inline {
		done := false
		content = markRe.ReplaceAllStringFunc(content, func(string) string {
			if done {
				return ""
			}
			done = true
			return sigBlock
		})
		if !done {
			content = strings.Replace(content, SignatureMark, sigBlock, 1)
		}
		content = strings.ReplaceAll(content, SignatureMark, "")
	}
	htmlBody := `<!DOCTYPE html><html><head><meta http-equiv="Content-Type" content="text/html; charset=utf-8"></head>` +
		`<body><div style="font-family:Arial,Helvetica,sans-serif;font-size:11pt">` + content + `</div>`
	if sigBlock != "" && !inline {
		htmlBody += "<br>\n" + sigBlock
	}
	htmlBody += "</body></html>"

	// Aufbau:  multipart/mixed            (nur mit Dateianhängen)
	//            ├─ multipart/alternative
	//            │    ├─ text/plain
	//            │    └─ multipart/related   (nur wenn Bilder im Text oder in der Signatur)
	//            │         ├─ text/html
	//            │         └─ image/* (Content-ID, inline)
	//            └─ Dateianhänge
	var buf bytes.Buffer
	var mixed, root *message.Writer
	var err error
	if len(d.Attachments) > 0 {
		h.SetContentType("multipart/mixed", nil)
		if mixed, err = message.CreateWriter(&buf, h.Header); err != nil {
			return nil, "", err
		}
		var ah message.Header
		ah.SetContentType("multipart/alternative", nil)
		if root, err = mixed.CreatePart(ah); err != nil {
			return nil, "", err
		}
	} else {
		h.SetContentType("multipart/alternative", nil)
		if root, err = message.CreateWriter(&buf, h.Header); err != nil {
			return nil, "", err
		}
	}
	if err := writeText(root, "text/plain", plain); err != nil {
		return nil, "", err
	}
	htmlParent := root
	if len(images) > 0 {
		var rh message.Header
		rh.SetContentType("multipart/related", map[string]string{"type": "text/html"})
		if htmlParent, err = root.CreatePart(rh); err != nil {
			return nil, "", err
		}
	}
	if err := writeText(htmlParent, "text/html", htmlBody); err != nil {
		return nil, "", err
	}
	for _, img := range images {
		var ih message.Header
		ih.SetContentType(img.contentType, nil)
		ih.Set("Content-Transfer-Encoding", "base64")
		ih.Set("Content-ID", "<"+img.cid+">")
		ih.SetContentDisposition("inline", map[string]string{"filename": img.name})
		pw, err := htmlParent.CreatePart(ih)
		if err != nil {
			return nil, "", err
		}
		if _, err := pw.Write(img.data); err != nil {
			return nil, "", err
		}
		pw.Close()
	}
	if htmlParent != root {
		if err := htmlParent.Close(); err != nil {
			return nil, "", err
		}
	}
	if err := root.Close(); err != nil {
		return nil, "", err
	}
	if mixed != nil {
		for _, f := range d.Attachments {
			var fh message.Header
			ct := f.ContentType
			if ct == "" {
				ct = "application/octet-stream"
			}
			fh.SetContentType(ct, map[string]string{"name": f.Name})
			fh.Set("Content-Transfer-Encoding", "base64")
			fh.SetContentDisposition("attachment", map[string]string{"filename": f.Name})
			pw, err := mixed.CreatePart(fh)
			if err != nil {
				return nil, "", err
			}
			if _, err := pw.Write(f.Data); err != nil {
				return nil, "", err
			}
			pw.Close()
		}
		if err := mixed.Close(); err != nil {
			return nil, "", err
		}
	}
	return buf.Bytes(), msgID, nil
}

func writeText(w *message.Writer, ct, body string) error {
	var ph message.Header
	ph.SetContentType(ct, map[string]string{"charset": "utf-8"})
	ph.Set("Content-Transfer-Encoding", "quoted-printable")
	pw, err := w.CreatePart(ph)
	if err != nil {
		return err
	}
	if _, err := pw.Write([]byte(body)); err != nil {
		return err
	}
	return pw.Close()
}

type inlineImage struct {
	cid, contentType, name string
	data                   []byte
}

var dataImgRe = regexp.MustCompile(`data:image/(png|jpeg|jpg|gif|webp);base64,([A-Za-z0-9+/=\s]+)`)

// Grenzen für eingebettete Bilder (Text + Signatur zusammen).
const (
	maxImages     = 40
	maxImageBytes = 20 << 20
)

// imageExtractor ersetzt eingebettete data:-Bilder durch cid:-Verweise. Viele
// Mailprogramme (Outlook, Gmail) zeigen data:-Bilder nicht an – als echte
// Inline-Anhänge erscheinen sie überall.
type imageExtractor struct {
	domain string
	imgs   []inlineImage
	seen   map[string]string
	total  int
	err    error
}

func (x *imageExtractor) replace(src, prefix string) string {
	if x.seen == nil {
		x.seen = map[string]string{}
	}
	n := 0
	return dataImgRe.ReplaceAllStringFunc(src, func(m string) string {
		sub := dataImgRe.FindStringSubmatch(m)
		if cid, ok := x.seen[sub[2]]; ok {
			return "cid:" + cid
		}
		data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(sub[2]), ""))
		if err != nil {
			return m
		}
		if len(x.imgs) >= maxImages || x.total+len(data) > maxImageBytes {
			if x.err == nil {
				x.err = fmt.Errorf("zu viele oder zu große Bilder (höchstens %d Bilder, zusammen %d MB)", maxImages, maxImageBytes>>20)
			}
			return ""
		}
		ext := sub[1]
		if ext == "jpg" {
			ext = "jpeg"
		}
		rnd := make([]byte, 8)
		_, _ = rand.Read(rnd)
		cid := prefix + hex.EncodeToString(rnd) + "@" + x.domain
		x.seen[sub[2]] = cid
		x.total += len(data)
		n++
		x.imgs = append(x.imgs, inlineImage{cid: cid, contentType: "image/" + ext,
			name: fmt.Sprintf("%s-%d.%s", prefix, n, ext), data: data})
		return "cid:" + cid
	})
}

func toGo(in []*mail.Address) []*gomail.Address {
	out := make([]*gomail.Address, len(in))
	for i, a := range in {
		out[i] = &gomail.Address{Name: clean(a.Name), Address: a.Address}
	}
	return out
}

// Recipients liefert alle Umschlag-Empfänger (To + Cc + Bcc).
func (d *Draft) Recipients() []string {
	var out []string
	for _, l := range [][]*mail.Address{d.To, d.Cc, d.Bcc} {
		for _, a := range l {
			out = append(out, a.Address)
		}
	}
	return out
}

// Send verschickt die Nachricht über den SMTP-Server des Kontos.
func Send(a *store.Account, box *secret.Box, allowInsecure bool, from string, rcpts []string, raw []byte) error {
	c, err := dial(a, box, allowInsecure)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.SendMail(from, rcpts, bytes.NewReader(raw)); err != nil {
		return err
	}
	return c.Quit()
}

// Test prüft Verbindung und Anmeldung, ohne etwas zu versenden.
func Test(a *store.Account, box *secret.Box, allowInsecure bool) error {
	c, err := dial(a, box, allowInsecure)
	if err != nil {
		return err
	}
	defer c.Close()
	return c.Quit()
}

func dial(a *store.Account, box *secret.Box, allowInsecure bool) (*smtp.Client, error) {
	if a.SMTPHost == "" {
		return nil, errors.New("für dieses Konto ist kein SMTP-Server eingerichtet")
	}
	addr := net.JoinHostPort(a.SMTPHost, strconv.Itoa(a.SMTPPort))
	tlsCfg := &tls.Config{ServerName: a.SMTPHost, MinVersion: tls.VersionTLS12}
	var c *smtp.Client
	var err error
	switch a.SMTPSecurity {
	case "tls":
		c, err = smtp.DialTLS(addr, tlsCfg)
	case "starttls":
		c, err = smtp.DialStartTLS(addr, tlsCfg)
	case "none":
		if !allowInsecure {
			return nil, errors.New("unverschlüsselter SMTP-Versand ist deaktiviert")
		}
		c, err = smtp.Dial(addr)
	default:
		return nil, fmt.Errorf("unbekannte Verschlüsselung %q", a.SMTPSecurity)
	}
	if err != nil {
		return nil, err
	}
	if a.SMTPUser != "" {
		pass, err := box.Open(a.SMTPPass)
		if err != nil {
			c.Close()
			return nil, err
		}
		if err := c.Auth(sasl.NewPlainClient("", a.SMTPUser, pass)); err != nil {
			c.Close()
			return nil, fmt.Errorf("SMTP-Anmeldung fehlgeschlagen: %w", err)
		}
	}
	return c, nil
}
