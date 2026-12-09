// Package smtpx baut ausgehende Nachrichten (MIME) und versendet sie per SMTP.
package smtpx

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net"
	"net/mail"
	"strconv"
	"strings"
	"time"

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

	var buf bytes.Buffer
	w, err := gomail.CreateInlineWriter(&buf, h)
	if err != nil {
		return nil, "", err
	}
	text := strings.ReplaceAll(d.Body, "\r\n", "\n")
	plain := text
	if d.SignatureHTML != "" {
		plain += "\n\n-- \n" + mailparse.HTMLToText(d.SignatureHTML)
	}
	htmlBody := `<div style="font-family:Arial,Helvetica,sans-serif;font-size:14px">` +
		strings.ReplaceAll(html.EscapeString(text), "\n", "<br>\n") + `</div>`
	if d.SignatureHTML != "" {
		htmlBody += "<br>\n<div class=\"signature\">" + d.SignatureHTML + "</div>"
	}
	for _, p := range []struct{ ct, body string }{{"text/plain", plain}, {"text/html", htmlBody}} {
		var ph gomail.InlineHeader
		ph.SetContentType(p.ct, map[string]string{"charset": "utf-8"})
		ph.Set("Content-Transfer-Encoding", "quoted-printable")
		pw, err := w.CreatePart(ph)
		if err != nil {
			return nil, "", err
		}
		if _, err := pw.Write([]byte(p.body)); err != nil {
			return nil, "", err
		}
		pw.Close()
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), msgID, nil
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
	if a.SMTPHost == "" {
		return errors.New("für dieses Konto ist kein SMTP-Server eingerichtet")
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
			return errors.New("unverschlüsselter SMTP-Versand ist deaktiviert")
		}
		c, err = smtp.Dial(addr)
	default:
		return fmt.Errorf("unbekannte Verschlüsselung %q", a.SMTPSecurity)
	}
	if err != nil {
		return err
	}
	defer c.Close()
	if a.SMTPUser != "" {
		pass, err := box.Open(a.SMTPPass)
		if err != nil {
			return err
		}
		if err := c.Auth(sasl.NewPlainClient("", a.SMTPUser, pass)); err != nil {
			return fmt.Errorf("SMTP-Anmeldung fehlgeschlagen: %w", err)
		}
	}
	if err := c.SendMail(from, rcpts, bytes.NewReader(raw)); err != nil {
		return err
	}
	return c.Quit()
}
