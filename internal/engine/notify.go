package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

// Event is an alarm being raised or cleared.
type Event struct {
	Kind  string      `json:"kind"` // raised, cleared
	Alarm store.Alarm `json:"alarm"`
}

// Notifier delivers alarm events.
type Notifier interface {
	Notify(ctx context.Context, to AlarmNotify, ev Event) error
}

// DefaultNotifier posts JSON to webhooks and sends email through SMTP.
// SMTPURL looks like smtp://user:pass@host:587?from=alerts@example.com;
// when empty, it is read from SIGNALSMESH_SMTP_URL, and emails are only
// logged if neither is set.
type DefaultNotifier struct {
	Client  *http.Client
	SMTPURL string
}

// Notify sends to every configured target and joins the errors.
func (n *DefaultNotifier) Notify(ctx context.Context, to AlarmNotify, ev Event) error {
	var errs []error
	if to.Webhook != "" {
		errs = append(errs, n.webhook(ctx, to.Webhook, ev))
	}
	if len(to.Emails) > 0 {
		errs = append(errs, n.email(to.Emails, ev))
	}
	return errors.Join(errs...)
}

func (n *DefaultNotifier) webhook(ctx context.Context, target string, ev Event) error {
	body, _ := json.Marshal(ev)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "SignalsMesh")
	c := n.Client
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("webhook answered %s", res.Status)
	}
	return nil
}

func (n *DefaultNotifier) email(to []string, ev Event) error {
	raw := n.SMTPURL
	if raw == "" {
		raw = os.Getenv("SIGNALSMESH_SMTP_URL")
	}
	subject := fmt.Sprintf("[%s] %s %s on %s", ev.Alarm.Severity, ev.Alarm.RuleName, ev.Kind, ev.Alarm.ResourceName)
	subject = strings.NewReplacer("\r", " ", "\n", " ").Replace(subject)
	if raw == "" {
		slog.Info("alarm email not sent (SIGNALSMESH_SMTP_URL unset)", "to", to, "subject", subject)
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
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\n\r\n", from, strings.Join(to, ", "), subject)
	fmt.Fprintf(&b, "Alarm %s at %s.\r\nRule: %s\r\nResource: %s\r\nSeverity: %s\r\n",
		ev.Kind, ev.Alarm.RaisedAt.Format(time.RFC3339), ev.Alarm.RuleName, ev.Alarm.ResourceName, ev.Alarm.Severity)
	if ev.Alarm.RaiseValue != nil {
		fmt.Fprintf(&b, "Value when raised: %g\r\n", *ev.Alarm.RaiseValue)
	}
	return smtp.SendMail(host, auth, from, to, []byte(b.String()))
}
