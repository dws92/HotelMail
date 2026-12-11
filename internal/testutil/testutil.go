// Package testutil startet IMAP- und SMTP-Testserver im Speicher.
package testutil

import (
	"bytes"
	"io"
	"net"
	"sync"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/emersion/go-smtp"
)

// StartIMAP startet einen IMAP-Server mit Benutzer hotel/geheim-passwort und
// liefert Adresse sowie einen angemeldeten Client zum Befüllen.
func StartIMAP(t *testing.T, folders ...string) (string, *imapclient.Client) {
	t.Helper()
	mem := imapmemserver.New()
	user := imapmemserver.NewUser("hotel", "geheim-passwort")
	mem.AddUser(user)
	_ = user.Create("INBOX", nil)
	for _, f := range folders {
		if err := user.Create(f, nil); err != nil {
			t.Fatal(err)
		}
	}
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapUIDPlus: {}},
		InsecureAuth: true,
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	c, err := imapclient.DialInsecure(ln.Addr().String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login("hotel", "geheim-passwort").Wait(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return ln.Addr().String(), c
}

func Append(t *testing.T, c *imapclient.Client, folder, raw string, flags ...imap.Flag) {
	t.Helper()
	cmd := c.Append(folder, int64(len(raw)), &imap.AppendOptions{Flags: flags})
	if _, err := io.WriteString(cmd, raw); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

// SMTPMail ist eine vom Test-SMTP-Server empfangene Nachricht.
type SMTPMail struct {
	From string
	To   []string
	Data []byte
}

type SMTPSink struct {
	mu   sync.Mutex
	Mail []SMTPMail
}

func (s *SMTPSink) Last() SMTPMail {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Mail) == 0 {
		return SMTPMail{}
	}
	return s.Mail[len(s.Mail)-1]
}

type smtpSession struct {
	sink *SMTPSink
	cur  SMTPMail
}

func (s *smtpSession) Reset()        { s.cur = SMTPMail{} }
func (s *smtpSession) Logout() error { return nil }
func (s *smtpSession) Mail(from string, _ *smtp.MailOptions) error {
	s.cur.From = from
	return nil
}
func (s *smtpSession) Rcpt(to string, _ *smtp.RcptOptions) error {
	s.cur.To = append(s.cur.To, to)
	return nil
}
func (s *smtpSession) Data(r io.Reader) error {
	var b bytes.Buffer
	if _, err := io.Copy(&b, r); err != nil {
		return err
	}
	s.cur.Data = b.Bytes()
	s.sink.mu.Lock()
	s.sink.Mail = append(s.sink.Mail, s.cur)
	s.sink.mu.Unlock()
	return nil
}

// StartSMTP startet einen SMTP-Server, der alle Mails in SMTPSink sammelt.
func StartSMTP(t *testing.T) (string, *SMTPSink) {
	t.Helper()
	sink := &SMTPSink{}
	srv := smtp.NewServer(smtp.BackendFunc(func(*smtp.Conn) (smtp.Session, error) { return &smtpSession{sink: sink}, nil }))
	srv.Domain = "localhost"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().String(), sink
}
