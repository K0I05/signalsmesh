package engine

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/smtp"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Attachment is a file sent with an email.
type Attachment struct {
	Name        string
	ContentType string
	Data        []byte
}

// Mail is one email.
type Mail struct {
	To          []string
	Subject     string
	Text        string
	Attachments []Attachment
}

// Mailer sends email.
type Mailer interface {
	Send(m Mail) error
}

// SMTPMailer sends through SIGNALSMESH_SMTP_URL (or URL when set), like
// smtp://user:pass@host:587?from=alerts@example.com. With neither set, mail
// is only logged.
type SMTPMailer struct{ URL string }

// Configured reports whether mail is really sent, not only logged.
func (s SMTPMailer) Configured() bool {
	return s.URL != "" || os.Getenv("SIGNALSMESH_SMTP_URL") != ""
}

func headerSafe(s string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(s) }

// Send delivers m.
func (s SMTPMailer) Send(m Mail) error {
	raw := s.URL
	if raw == "" {
		raw = os.Getenv("SIGNALSMESH_SMTP_URL")
	}
	subject := headerSafe(m.Subject)
	if raw == "" {
		slog.Info("email not sent (SIGNALSMESH_SMTP_URL unset)", "to", m.To, "subject", subject)
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("SIGNALSMESH_SMTP_URL is not a valid smtp:// URL")
	}
	from := u.Query().Get("from")
	if from == "" {
		from = "signalsmesh@" + u.Hostname()
	}
	var auth smtp.Auth
	if u.User != nil {
		pw, _ := u.User.Password()
		auth = smtp.PlainAuth("", u.User.Username(), pw, u.Hostname())
	}
	host, tlsFirst := u.Host, u.Scheme == "smtps"
	if u.Port() == "" {
		port := "587"
		if tlsFirst {
			port = "465"
		}
		host = net.JoinHostPort(u.Hostname(), port)
	}
	for _, to := range m.To {
		if strings.ContainsAny(to, "\r\n") {
			return errors.New("bad recipient address")
		}
	}
	return deliver(host, tlsFirst, auth, from, m.To, buildMIME(from, m, subject))
}

// mailCount counts the emails of each workspace in the current hour, one for
// each recipient. Each server counts its own.
type mailCount struct {
	mu   sync.Mutex
	hour time.Time
	sent map[string]int
}

// sendMail sends an email of an automation or report, unless the workspace
// has sent too many: anyone who can edit these can write to any address.
// Alarms don't count and always go out.
func (e *Engine) sendMail(workspace string, m Mail) error {
	if e.Mail == nil {
		return errors.New("no mailer configured")
	}
	if e.MailPerHour > 0 {
		c := &e.mailed
		c.mu.Lock()
		if hour := e.Now().Truncate(time.Hour); !hour.Equal(c.hour) {
			c.hour, c.sent = hour, map[string]int{}
		}
		over := c.sent[workspace]+len(m.To) > e.MailPerHour
		if !over {
			c.sent[workspace] += len(m.To)
		}
		c.mu.Unlock()
		if over {
			return fmt.Errorf("not sent: this workspace has reached the limit of %d emails an hour", e.MailPerHour)
		}
	}
	return e.Mail.Send(m)
}

// mailTimeout is how long a mail server may take. Alarms are sent one after
// the other, so one that hangs must not hold up the next.
var mailTimeout = 30 * time.Second

// deliver hands an email to a mail server. smtp.SendMail does the same, but
// waits forever.
func deliver(addr string, tlsFirst bool, auth smtp.Auth, from string, to []string, msg []byte) error {
	conn, err := net.DialTimeout("tcp", addr, mailTimeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(mailTimeout)); err != nil {
		return err
	}
	name, _, _ := net.SplitHostPort(addr)
	if tlsFirst {
		conn = tls.Client(conn, &tls.Config{ServerName: name})
	}
	c, err := smtp.NewClient(conn, name)
	if err != nil {
		return err
	}
	defer c.Close()
	if ok, _ := c.Extension("STARTTLS"); ok && !tlsFirst {
		if err := c.StartTLS(&tls.Config{ServerName: name}); err != nil {
			return err
		}
	}
	if auth != nil {
		if ok, _ := c.Extension("AUTH"); !ok {
			return errors.New("the mail server does not take a sign-in")
		}
		if err := c.Auth(auth); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, r := range to {
		if err := c.Rcpt(r); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func buildMIME(from string, m Mail, subject string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\n", headerSafe(from), strings.Join(m.To, ", "),
		mime.QEncoding.Encode("utf-8", subject))
	text := strings.ReplaceAll(strings.ReplaceAll(m.Text, "\r\n", "\n"), "\n", "\r\n")
	if len(m.Attachments) == 0 {
		b.WriteString("Content-Type: text/plain; charset=utf-8\r\n\r\n")
		b.WriteString(text)
		return b.Bytes()
	}
	rb := make([]byte, 12)
	_, _ = rand.Read(rb)
	boundary := "sm-" + hex.EncodeToString(rb)
	fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", boundary)
	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n", boundary, text)
	for _, a := range m.Attachments {
		fmt.Fprintf(&b, "--%s\r\nContent-Type: %s\r\nContent-Transfer-Encoding: base64\r\nContent-Disposition: attachment; filename=%q\r\n\r\n",
			boundary, headerSafe(a.ContentType), headerSafe(a.Name))
		enc := base64.StdEncoding.EncodeToString(a.Data)
		for len(enc) > 76 {
			b.WriteString(enc[:76] + "\r\n")
			enc = enc[76:]
		}
		b.WriteString(enc + "\r\n")
	}
	fmt.Fprintf(&b, "--%s--\r\n", boundary)
	return b.Bytes()
}
