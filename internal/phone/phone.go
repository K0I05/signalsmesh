// Package phone sends text messages and makes phone calls through Twilio, or
// a service that offers the same requests. It asks for answers instead of
// waiting to be told, so that a server nobody can reach from outside can use
// it too.
package phone

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// DefaultURL is where Twilio takes requests.
const DefaultURL = "https://api.twilio.com"

// SecretName is the secret of a workspace that holds the token.
const SecretName = "phone-service-token"

// Ring is how long a phone rings before the call counts as not answered.
// Voicemail often picks up after about 25 s.
const Ring = 25 * time.Second

const (
	maxText = 600 // characters: four parts of a text message
	maxSaid = 900 // and what a call says, twice, within the 4,000 of a script
)

var (
	number  = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)
	account = regexp.MustCompile(`^AC[0-9a-fA-F]{32}$`)
	apiKey  = regexp.MustCompile(`^SK[0-9a-fA-F]{32}$`)
)

// ValidNumber reports whether s is a number with + and its country code.
func ValidNumber(s string) bool { return number.MatchString(s) }

// CleanNumber leaves out what people write into numbers to read them better.
func CleanNumber(s string) string {
	return strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "", "\u00a0", "").Replace(s)
}

// Service is an account at a phone service.
type Service struct {
	Account string `json:"account"`       // Account SID
	Key     string `json:"key,omitempty"` // SID of an API key, whose secret is the token then
	From    string `json:"from"`          // the number that texts and calls
	URL     string `json:"url,omitempty"` // of a service with the same requests; Twilio if empty
	// Reachable says that the service can reach this server, so that a call
	// can be answered by pressing a key.
	Reachable bool `json:"reachable,omitempty"`
}

// Validate checks and tidies a service.
func (s *Service) Validate() error {
	s.Account, s.Key, s.From = strings.TrimSpace(s.Account), strings.TrimSpace(s.Key), CleanNumber(s.From)
	s.URL = strings.TrimRight(strings.TrimSpace(s.URL), "/")
	if !account.MatchString(s.Account) {
		return errors.New("the account SID is AC and 32 digits or letters a to f")
	}
	if s.Key != "" && !apiKey.MatchString(s.Key) {
		return errors.New("the SID of an API key is SK and 32 digits or letters a to f")
	}
	if !ValidNumber(s.From) {
		return errors.New("the number to send from needs + and its country code, like +19025550100")
	}
	if s.URL != "" {
		if u, err := url.Parse(s.URL); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.RawQuery != "" || u.User != nil {
			return errors.New("the address of the service must be an http(s) URL")
		}
	}
	return nil
}

// Client talks to a service.
type Client struct {
	Service
	Token string
	HTTP  *http.Client
}

// Error is an answer that says no.
type Error struct {
	Status  int
	Code    int
	Message string
}

func (e *Error) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("the phone service says: %s (error %d)", strings.TrimSuffix(e.Message, "."), e.Code)
	}
	return fmt.Sprintf("the phone service answered %d", e.Status)
}

// Final reports whether the service refuses this very text or call, so that
// trying it again is pointless. It is not when the service cannot be reached
// or does not know the account: then nobody else can be told either.
func Final(err error) bool {
	var e *Error
	if !errors.As(err, &e) || e.Status/100 != 4 {
		return false
	}
	switch e.Status {
	case http.StatusUnauthorized, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	}
	return true
}

// Sent is a text or a call at the service.
type Sent struct {
	SID    string
	Status string
	At     time.Time // by its clock
	Error  string
}

// Over reports whether the status will not change any more.
func (s Sent) Over() bool {
	switch s.Status {
	case "delivered", "undelivered", "failed", "canceled", "completed", "busy", "no-answer":
		return true
	}
	return false
}

// Failed reports whether nobody can have read or heard it.
func Failed(status string) bool {
	switch status {
	case "undelivered", "failed", "canceled", "busy", "no-answer":
		return true
	}
	return false
}

type resource struct {
	SID       string `json:"sid"`
	Status    string `json:"status"`
	Created   string `json:"date_created"`
	SentAt    string `json:"date_sent"`
	From      string `json:"from"`
	Body      string `json:"body"`
	Direction string `json:"direction"`
	ErrorCode *int   `json:"error_code"`
	Error     string `json:"error_message"`
}

func when(texts ...string) time.Time {
	for _, s := range texts {
		if t, err := time.Parse(time.RFC1123Z, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func (r resource) sent() Sent {
	s := Sent{SID: r.SID, Status: r.Status, At: when(r.Created), Error: r.Error}
	if s.Error == "" && r.ErrorCode != nil && *r.ErrorCode != 0 {
		s.Error = fmt.Sprintf("error %d", *r.ErrorCode)
	}
	return s
}

func (c *Client) do(ctx context.Context, method, path string, values url.Values, out any) error {
	base := c.URL
	if base == "" {
		base = DefaultURL
	}
	target := base + "/2010-04-01/Accounts/" + c.Account + "/" + path
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(values.Encode())
	} else if len(values) > 0 {
		target += "?" + values.Encode()
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	user := c.Key
	if user == "" {
		user = c.Account
	}
	req.SetBasicAuth(user, c.Token)
	h := c.HTTP
	if h == nil {
		h = http.DefaultClient
	}
	res, err := h.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // without the address, which people would see
		}
		return fmt.Errorf("the phone service cannot be reached: %w", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("the phone service cannot be reached: %w", err)
	}
	if res.StatusCode/100 != 2 {
		e := &Error{Status: res.StatusCode}
		var in struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &in) == nil {
			e.Code, e.Message = in.Code, in.Message
		}
		return e
	}
	if err := json.Unmarshal(b, out); err != nil {
		return errors.New("the phone service answered something that is not expected")
	}
	return nil
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

// Text sends a text message.
func (c *Client) Text(ctx context.Context, to, body string) (Sent, error) {
	var r resource
	err := c.do(ctx, http.MethodPost, "Messages.json", url.Values{"To": {to}, "From": {c.From}, "Body": {cut(body, maxText)}}, &r)
	return r.sent(), err
}

// Call rings somebody and says something. pressed is the address that is told
// which key they press; without it they are asked to answer the text message.
func (c *Client) Call(ctx context.Context, to, say, pressed string) (Sent, error) {
	var r resource
	err := c.do(ctx, http.MethodPost, "Calls.json", url.Values{"To": {to}, "From": {c.From}, "Twiml": {Script(say, pressed)},
		"Timeout": {fmt.Sprint(int(Ring.Seconds()))}}, &r)
	return r.sent(), err
}

// Look returns how a text or call is doing.
func (c *Client) Look(ctx context.Context, way, sid string) (Sent, error) {
	kind := "Messages/"
	if way == "call" {
		kind = "Calls/"
	}
	var r resource
	err := c.do(ctx, http.MethodGet, kind+url.PathEscape(sid)+".json", nil, &r)
	return r.sent(), err
}

// Reply is a text message that somebody sent to the number.
type Reply struct {
	From string
	Body string
	At   time.Time
}

// Replies returns the text messages that came since then, newest first.
func (c *Client) Replies(ctx context.Context, since time.Time) ([]Reply, error) {
	var in struct {
		Messages []resource `json:"messages"`
	}
	// The service only knows whole days.
	err := c.do(ctx, http.MethodGet, "Messages.json", url.Values{"To": {c.From}, "DateSent>": {since.UTC().Format(time.DateOnly)}, "PageSize": {"200"}}, &in)
	if err != nil {
		return nil, err
	}
	var out []Reply
	for _, r := range in.Messages {
		if at := when(r.SentAt, r.Created); r.Direction == "inbound" && !at.Before(since) {
			out = append(out, Reply{From: r.From, Body: r.Body, At: at})
		}
	}
	return out, nil
}

// Takes reports whether a text message says that somebody takes care of it.
func Takes(body string) bool {
	word, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(body)), " ")
	switch strings.Trim(word, ".,!\"'") {
	case "1", "ok", "okay", "yes", "oui":
		return true
	}
	return false
}

type say struct {
	XMLName xml.Name `xml:"Say"`
	Text    string   `xml:",chardata"`
}

type gather struct {
	XMLName xml.Name `xml:"Gather"`
	Action  string   `xml:"action,attr"`
	Digits  int      `xml:"numDigits,attr"`
	Timeout int      `xml:"timeout,attr"`
	Say     []say
}

type pause struct {
	XMLName xml.Name `xml:"Pause"`
	Length  int      `xml:"length,attr"`
}

func script(parts ...any) string {
	b, _ := xml.Marshal(struct {
		XMLName xml.Name `xml:"Response"`
		Parts   []any
	}{Parts: parts})
	return string(b)
}

// Script is what a call does: it says something twice and waits for a key.
func Script(text, pressed string) string {
	text = cut(text, maxSaid)
	if pressed == "" {
		all := say{Text: text + " Answer the text message with 1 if you take care of it."}
		return script(pause{Length: 1}, all, pause{Length: 2}, all)
	}
	g := gather{Action: pressed, Digits: 1, Timeout: 5, Say: []say{{Text: text + " Press 1 if you take care of it."}}}
	return script(pause{Length: 1}, g, g, say{Text: "No key was pressed. Goodbye."})
}

// Say is the script that says something and hangs up.
func Say(text string) string { return script(say{Text: text}) }
