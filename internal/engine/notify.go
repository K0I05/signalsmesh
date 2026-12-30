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
	// What the relationships say when it is raised: what it affects, how many
	// more things there are, and the open alarm that likely explains it.
	Affects     []string    `json:"affects,omitempty"`
	AffectsMore int         `json:"affectsMore,omitempty"`
	Cause       *EventCause `json:"cause,omitempty"`
}

// EventCause is the open alarm that likely explains another.
type EventCause struct {
	AlarmID  string    `json:"alarmId"`
	Rule     string    `json:"rule"`
	Resource string    `json:"resource"`
	RaisedAt time.Time `json:"raisedAt"`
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
	return SMTPMailer{URL: n.SMTPURL}.Send(Mail{To: to, Subject: subject, Text: ev.text()})
}

// text is the body of the email about an event.
func (ev Event) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Alarm %s at %s.\nRule: %s\nResource: %s\nSeverity: %s\n",
		ev.Kind, ev.Alarm.RaisedAt.Format(time.RFC3339), ev.Alarm.RuleName, ev.Alarm.ResourceName, ev.Alarm.Severity)
	if ev.Alarm.RaiseValue != nil {
		fmt.Fprintf(&b, "Value when raised: %g\n", *ev.Alarm.RaiseValue)
	}
	if ev.Alarm.Suspect {
		b.WriteString("The quality checks marked this value as suspect.\n")
	}
	if ev.Cause != nil {
		fmt.Fprintf(&b, "Likely because of: %s on %s, since %s\n", ev.Cause.Rule, ev.Cause.Resource, ev.Cause.RaisedAt.Format(time.RFC3339))
	}
	if len(ev.Affects) > 0 || ev.AffectsMore > 0 {
		list := strings.Join(ev.Affects, ", ")
		switch {
		case list == "":
			list = fmt.Sprintf("%d of other workspaces", ev.AffectsMore)
		case ev.AffectsMore > 0:
			list += fmt.Sprintf(" and %d more", ev.AffectsMore)
		}
		fmt.Fprintf(&b, "Affects: %s\n", list)
	}
	return b.String()
}
