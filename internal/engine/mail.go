package engine

import (
	"bytes"
	"crypto/rand"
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
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "587")
	}
	for _, to := range m.To {
		if strings.ContainsAny(to, "\r\n") {
			return errors.New("bad recipient address")
		}
	}
	return smtp.SendMail(host, auth, from, m.To, buildMIME(from, m, subject))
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
