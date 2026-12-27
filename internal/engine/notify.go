package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/egress"
	"github.com/K0I05/signalsmesh/internal/store"
)

// Event is an alarm being raised or cleared.
type Event struct {
	Kind  string      `json:"kind"` // raised, cleared
	Alarm store.Alarm `json:"alarm"`
	Key   string      `json:"-"` // the same when it is sent again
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

// defaultHTTP sends webhooks unless another client is set.
var defaultHTTP = egress.Client(15*time.Second, true)

// Notify sends to every configured target and joins the errors.
func (n *DefaultNotifier) Notify(ctx context.Context, to AlarmNotify, ev Event) error {
	var errs []error
	if to.Webhook != "" {
		errs = append(errs, n.webhook(ctx, to.Webhook, to.Headers, ev))
	}
	if len(to.Emails) > 0 {
		errs = append(errs, n.email(to.Emails, ev))
	}
	return errors.Join(errs...)
}

func (n *DefaultNotifier) webhook(ctx context.Context, target string, headers map[string]string, ev Event) error {
	body, _ := json.Marshal(ev)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "SignalsMesh")
	if ev.Key != "" {
		req.Header.Set("Idempotency-Key", ev.Key)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	c := n.Client
	if c == nil {
		c = defaultHTTP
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
	subject := fmt.Sprintf("[%s] %s %s on %s", ev.Alarm.Severity, ev.Alarm.RuleName, ev.Kind, ev.Alarm.ResourceName)
	var b strings.Builder
	fmt.Fprintf(&b, "Alarm %s at %s.\nRule: %s\nResource: %s\nSeverity: %s\n",
		ev.Kind, ev.Alarm.RaisedAt.Format(time.RFC3339), ev.Alarm.RuleName, ev.Alarm.ResourceName, ev.Alarm.Severity)
	if ev.Alarm.RaiseValue != nil {
		fmt.Fprintf(&b, "Value when raised: %g\n", *ev.Alarm.RaiseValue)
	}
	if ev.Alarm.Suspect {
		b.WriteString("The quality checks marked this value as suspect.\n")
	}
	return SMTPMailer{URL: n.SMTPURL}.Send(Mail{To: to, Subject: subject, Text: b.String()})
}
