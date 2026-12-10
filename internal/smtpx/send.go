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
	Body          string // Klartext, vom Benutzer geschrieben
	SignatureHTML string // bereits bereinigt
	InReplyTo     string
	References    string
}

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
	if d.From == nil || len(d.To)+len(d.Cc)+len(d.Bcc) == 0 {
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

	text := strings.ReplaceAll(d.Body, "\r\n", "\n")
	plain := text
	if d.SignatureHTML != "" {
		plain += "\n\n-- \n" + mailparse.HTMLToText(d.SignatureHTML)
	}
	sig, images := extractImages(d.SignatureHTML, domain)
	htmlBody := `<div style="font-family:Arial,Helvetica,sans-serif;font-size:14px">` +
		strings.ReplaceAll(html.EscapeString(text), "\n", "<br>\n") + `</div>`
	if sig != "" {
		htmlBody += "<br>\n<div class=\"signature\">" + sig + "</div>"
	}

	// Aufbau:  multipart/alternative
	//            ├─ text/plain
	//            └─ multipart/related   (nur wenn Bilder in der Signatur)
	//                 ├─ text/html
	//                 └─ image/* (Content-ID, inline)
	var buf bytes.Buffer
	h.SetContentType("multipart/alternative", nil)
	root, err := message.CreateWriter(&buf, h.Header)
	if err != nil {
		return nil, "", err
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
	for i, img := range images {
		var ih message.Header
		ih.SetContentType(img.contentType, nil)
		ih.Set("Content-Transfer-Encoding", "base64")
		ih.Set("Content-ID", "<"+img.cid+">")
		ih.SetContentDisposition("inline", map[string]string{"filename": fmt.Sprintf("signatur-%d.%s", i+1, img.ext)})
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
	cid, contentType, ext string
	data                  []byte
}

var dataImgRe = regexp.MustCompile(`data:image/(png|jpeg|jpg|gif|webp);base64,([A-Za-z0-9+/=\s]+)`)

// extractImages ersetzt eingebettete data:-Bilder durch cid:-Verweise. Viele
// Mailprogramme (Outlook, Gmail) zeigen data:-Bilder nicht an – als echte
// Inline-Anhänge erscheinen sie überall.
func extractImages(sigHTML, domain string) (string, []inlineImage) {
	var imgs []inlineImage
	seen := map[string]string{}
	out := dataImgRe.ReplaceAllStringFunc(sigHTML, func(m string) string {
		sub := dataImgRe.FindStringSubmatch(m)
		if cid, ok := seen[sub[2]]; ok {
			return "cid:" + cid
		}
		data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(sub[2]), ""))
		if err != nil || len(imgs) >= 10 {
			return m
		}
		ext := sub[1]
		if ext == "jpg" {
			ext = "jpeg"
		}
		rnd := make([]byte, 8)
		_, _ = rand.Read(rnd)
		cid := "sig" + hex.EncodeToString(rnd) + "@" + domain
		seen[sub[2]] = cid
		imgs = append(imgs, inlineImage{cid: cid, contentType: "image/" + ext, ext: ext, data: data})
		return "cid:" + cid
	})
	return out, imgs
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
