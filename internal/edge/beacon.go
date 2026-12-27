package edge

import (
	"bytes"
	"cmp"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/convert"
	"github.com/K0I05/signalsmesh/internal/httpauth"
)

// Flashing beacons that are switched with HTTP requests. Every maker has its
// own, so the configuration says what to send and how to read the answer.
//
// A beacon flashes for one or more reasons, each with an end of its own, and
// goes dark when the last one ends. So a wind warning that is over does not
// switch off a beacon that a crew still needs. The reasons are kept on disk:
// the end comes also after a restart, and without the server.

// Beacon is a flashing beacon mapped to one SignalsMesh device.
type Beacon struct {
	Name  string `json:"name"`
	Token string `json:"token"`
	// Every is how often its state is read. Default 10s.
	Every Duration `json:"every"`
	// Timeout is how long a request may take. Default 5s.
	Timeout Duration `json:"timeout"`
	// ConfirmWithin is how long the beacon has to report that it did as told.
	// Default 5s.
	ConfirmWithin Duration `json:"confirmWithin"`
	// Writable lets the server switch it.
	Writable bool `json:"writable"`
	// Username and Password sign in with Basic or Digest, whichever the beacon
	// asks for. Headers go with every request, such as an API key. These, the
	// addresses and the bodies may contain ${ENV_NAME}.
	Username      string            `json:"username"`
	Password      string            `json:"password"`
	Headers       map[string]string `json:"headers"`
	SkipTLSVerify bool              `json:"skipTLSVerify"`

	SwitchOn  BeaconRequest `json:"switchOn"`
	SwitchOff BeaconRequest `json:"switchOff"`
	// Status reads whether it flashes. Without it nobody can tell.
	Status *BeaconStatus `json:"status"`
}

// BeaconRequest is one HTTP request. In the address and the body of switchOn,
// {{seconds}} and {{minutes}} stand for how long it is to flash.
type BeaconRequest struct {
	URL     string            `json:"url"`
	Method  string            `json:"method"` // GET, or POST with a body, unless stated
	Body    string            `json:"body"`
	Headers map[string]string `json:"headers"`
}

// BeaconStatus is the request that reads a beacon's state.
type BeaconStatus struct {
	BeaconRequest
	// Value is where the state is in a JSON answer, like relays[0].on. For
	// other answers, Pattern is a regular expression whose first group is it.
	Value   string `json:"value"`
	Pattern string `json:"pattern"`
	// Flashing and Dark list what it may say. Default 1, true, on, flashing
	// and active, and 0, false, off, dark and inactive.
	Flashing []any `json:"flashing"`
	Dark     []any `json:"dark"`
	// Streams takes other values from a JSON answer, like
	// battery_voltage: power.battery.
	Streams map[string]string `json:"streams"`

	pattern        *regexp.Regexp
	flashing, dark []string
}

const (
	beaconStream   = "beacon"
	beaconRetry    = 10 * time.Second // between attempts to switch it off
	beaconMinutes  = 60
	maxBeaconTime  = 24 * 60 // minutes
	maxBeaconReply = 1 << 20

	// defaultReason goes for commands that give none (see store.undoOf).
	defaultReason = "command"
)

// beaconStreams are those that smedge fills in itself.
var beaconStreams = []string{beaconStream, "flashing", "wanted", "reasons", "minutes_left", "answering", "fault"}

func (c *Config) checkBeacons(names map[string]bool) error {
	for i := range c.Beacons {
		b := &c.Beacons[i]
		where := fmt.Sprintf("beacons[%d] %s", i, b.Name)
		if b.Name == "" || names[b.Name] {
			return fmt.Errorf("%s: each device needs a unique name", where)
		}
		names[b.Name] = true
		if b.Token == "" {
			return fmt.Errorf("%s: token is required", where)
		}
		if b.Every > 0 && time.Duration(b.Every) < time.Second {
			return fmt.Errorf("%s: every is at least 1s", where)
		}
		if err := b.check(); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	}
	return nil
}

func (b *Beacon) check() error {
	if err := errors.Join(expandEnv(&b.Username), expandEnv(&b.Password), expandHeaders(b.Headers)); err != nil {
		return err
	}
	if b.Writable && (b.SwitchOn.URL == "" || b.SwitchOff.URL == "") {
		return errors.New("a writable beacon needs switchOn and switchOff")
	}
	if !b.Writable && b.Status == nil {
		return errors.New("give status to watch it, or writable with switchOn and switchOff")
	}
	for what, r := range map[string]*BeaconRequest{"switchOn": &b.SwitchOn, "switchOff": &b.SwitchOff} {
		if r.URL == "" {
			continue
		}
		if err := r.check(); err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
	}
	if b.Status == nil {
		return nil
	}
	if err := b.Status.check(); err != nil {
		return fmt.Errorf("status: %w", err)
	}
	return nil
}

func (r *BeaconRequest) check() error {
	if err := errors.Join(expandEnv(&r.URL), expandEnv(&r.Body), expandHeaders(r.Headers)); err != nil {
		return err
	}
	u, err := url.Parse(fillTime(r.URL, time.Minute))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("url must be an http or https address")
	}
	if u.User != nil {
		return errors.New("give username and password on their own, not in the url")
	}
	if r.Method == "" {
		r.Method = http.MethodGet
		if r.Body != "" {
			r.Method = http.MethodPost
		}
	}
	r.Method = strings.ToUpper(r.Method)
	if !slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE"}, r.Method) {
		return errors.New("method must be GET, POST, PUT, PATCH or DELETE")
	}
	return nil
}

func (s *BeaconStatus) check() error {
	if err := s.BeaconRequest.check(); err != nil {
		return err
	}
	if (s.Value == "") == (s.Pattern == "") {
		return errors.New("give value for a JSON answer, or pattern for any other")
	}
	if s.Pattern != "" {
		var err error
		if s.pattern, err = regexp.Compile(s.Pattern); err != nil {
			return fmt.Errorf("pattern: %w", err)
		}
		if s.pattern.NumSubexp() < 1 {
			return errors.New("pattern needs a group ( ) around the state")
		}
		if len(s.Streams) > 0 {
			return errors.New("streams need a JSON answer, with value")
		}
	}
	for name := range s.Streams {
		if slices.Contains(beaconStreams, name) || !uniqueStream(map[string]bool{}, name) {
			return fmt.Errorf("streams: %q can't be used as a name", name)
		}
	}
	words := func(list []any, def ...string) []string {
		if len(list) == 0 {
			return def
		}
		var out []string
		for _, v := range list {
			out = append(out, stateWord(v))
		}
		return out
	}
	s.flashing = words(s.Flashing, "1", "true", "flashing", "active")
	s.dark = words(s.Dark, "0", "false", "dark", "inactive")
	for _, w := range s.flashing {
		if slices.Contains(s.dark, w) {
			return fmt.Errorf("%q can't mean both flashing and dark", w)
		}
	}
	return nil
}

// stateWord writes a state so that it can be compared. YAML reads on and off
// as true and false, so these are the same here.
func stateWord(v any) string {
	s := strings.ToLower(strings.TrimSpace(fmt.Sprint(v)))
	switch s {
	case "on", "yes":
		return "true"
	case "off", "no":
		return "false"
	}
	return s
}

var envInside = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expandEnv fills in ${NAME}. A missing one is an error: a beacon would
// refuse the request without saying why.
func expandEnv(s *string) error {
	var err error
	*s = envInside.ReplaceAllStringFunc(*s, func(ref string) string {
		name := envInside.FindStringSubmatch(ref)[1]
		v, ok := os.LookupEnv(name)
		if !ok {
			err = fmt.Errorf("the environment variable %s is not set", name)
		}
		return v
	})
	return err
}

func expandHeaders(h map[string]string) error {
	for k, v := range h {
		if err := expandEnv(&v); err != nil {
			return err
		}
		h[k] = v
	}
	return nil
}

func fillTime(s string, d time.Duration) string {
	secs := int((d + time.Second - 1) / time.Second)
	return strings.NewReplacer("{{seconds}}", strconv.Itoa(secs), "{{minutes}}", strconv.Itoa((secs+59)/60)).Replace(s)
}

// ---- The running beacon ----

type beaconSource struct {
	dev  *Beacon
	http *http.Client
	path string // of the file that keeps state
	now  func() time.Time

	mu      sync.Mutex // held during requests, so that they don't overlap
	state   beaconState
	retryAt time.Time // when to try again to switch it off
}

// beaconState is what must survive a restart.
type beaconState struct {
	Until map[string]time.Time `json:"until"` // by reason
	// TurnOff says that it still has to be switched off.
	TurnOff bool `json:"turnOff"`
}

func newBeaconSource(cfg *Config, d *Beacon) *beaconSource {
	s := &beaconSource{dev: d, now: time.Now, path: filepath.Join(QueueDir(cfg.DataDir, d.Token), "beacon.json"),
		http: &http.Client{Timeout: d.Timeout.or(5 * time.Second),
			Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: d.SkipTLSVerify}, DisableKeepAlives: true},
			// Following a redirect could hand the password to another host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if b, err := os.ReadFile(s.path); err == nil {
		json.Unmarshal(b, &s.state)
	}
	if s.state.Until == nil {
		s.state.Until = map[string]time.Time{}
	}
	return s
}

func (s *beaconSource) Kind() string         { return "beacon" }
func (s *beaconSource) Name() string         { return s.dev.Name }
func (s *beaconSource) Token() string        { return s.dev.Token }
func (s *beaconSource) Every() time.Duration { return s.dev.Every.or(10 * time.Second) }
func (s *beaconSource) Close()               {}

func (s *beaconSource) Address() string {
	address := s.dev.SwitchOn.URL
	if s.dev.Status != nil {
		address = s.dev.Status.URL
	}
	u, err := url.Parse(fillTime(address, time.Minute))
	if err != nil {
		return ""
	}
	return u.Host // the rest may hold a key
}

// Describe says what can be done with it, for the web app.
func (s *beaconSource) Describe() (map[string]any, error) {
	return map[string]any{"beacon": map[string]any{"writable": s.dev.Writable, "confirms": s.dev.Status != nil}}, nil
}

// errNotSent means that a request did not reach the beacon, or that it said
// no: it is as it was.
type errNotSent struct{ error }

func (e errNotSent) Unwrap() error { return e.error }

// do sends a request and returns the answer. Messages never quote the
// address, which may hold a key.
func (s *beaconSource) do(r *BeaconRequest, last time.Duration) ([]byte, int, error) {
	address, body := fillTime(r.URL, last), fillTime(r.Body, last)
	send := func(authorization string) (*http.Response, error) {
		req, err := http.NewRequest(r.Method, address, strings.NewReader(body))
		if err != nil {
			return nil, errNotSent{errors.New("the address is not valid")}
		}
		if body != "" && json.Valid([]byte(body)) {
			req.Header.Set("Content-Type", "application/json")
		}
		for _, h := range []map[string]string{s.dev.Headers, r.Headers} {
			for k, v := range h {
				req.Header.Set(k, v)
			}
		}
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		res, err := s.http.Do(req)
		if err == nil {
			return res, nil
		}
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return nil, errNotSent{fmt.Errorf("can't reach the beacon: %w", op.Err)}
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			if err = ue.Err; ue.Timeout() {
				err = errors.New("it did not answer in time")
			}
		}
		return nil, fmt.Errorf("no answer from the beacon: %w", err)
	}
	res, err := send("")
	if err != nil {
		return nil, 0, err
	}
	if res.StatusCode == http.StatusUnauthorized && s.dev.Username != "" {
		res.Body.Close()
		authorization, err := httpauth.Answer(res.Header.Values("WWW-Authenticate"), r.Method, res.Request.URL.RequestURI(), s.dev.Username, s.dev.Password)
		if err != nil {
			return nil, 0, errNotSent{err}
		}
		if res, err = send(authorization); err != nil {
			return nil, 0, err
		}
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBeaconReply))
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return nil, res.StatusCode, errNotSent{fmt.Errorf("the beacon refused the sign-in (%s)", res.Status)}
	case res.StatusCode >= 400:
		return nil, res.StatusCode, errNotSent{fmt.Errorf("the beacon answered %s", res.Status)}
	case err != nil:
		return nil, res.StatusCode, errors.New("the beacon's answer did not arrive whole")
	}
	return b, res.StatusCode, nil
}

// flashing asks the beacon whether it flashes. values are the other streams
// its answer has.
func (s *beaconSource) flashing() (on bool, values map[string]any, errs []error) {
	st := s.dev.Status
	b, code, err := s.do(&st.BeaconRequest, 0)
	if err != nil {
		return false, nil, []error{err}
	}
	if code >= 300 {
		return false, nil, []error{errors.New("the beacon sends its status request to another address: use that one")}
	}
	values = map[string]any{}
	var raw any
	if st.pattern != nil {
		m := st.pattern.FindSubmatch(b)
		if m == nil {
			return false, values, []error{errors.New("status.pattern does not match the beacon's answer")}
		}
		raw = string(m[1])
	} else {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber() // so that 1 stays "1"
		var doc any
		if dec.Decode(&doc) != nil {
			return false, values, []error{errors.New("the beacon's answer is not JSON: use status.pattern")}
		}
		for _, name := range slices.Sorted(maps.Keys(st.Streams)) {
			v, ok := convert.Get(doc, st.Streams[name])
			switch x := v.(type) {
			case json.Number:
				if v, err = x.Float64(); err != nil {
					ok = false
				}
			case string, bool:
			default:
				ok = false
			}
			if !ok {
				errs = append(errs, fmt.Errorf("%s: the beacon's answer has no value at %s", name, st.Streams[name]))
				continue
			}
			values[name] = v
		}
		var ok bool
		if raw, ok = convert.Get(doc, st.Value); !ok {
			return false, values, append(errs, fmt.Errorf("the beacon's answer has nothing at %s", st.Value))
		}
	}
	w := stateWord(raw)
	on = slices.Contains(st.flashing, w)
	if on || slices.Contains(st.dark, w) {
		values["flashing"] = on
		return on, values, errs
	}
	return false, values, append(errs, fmt.Errorf("the beacon's state is %q: say in status.flashing or status.dark what that means", brief([]byte(w))))
}

// Read reports what the beacon does, and what it is told to do.
func (s *beaconSource) Read() (map[string]any, []error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	values := map[string]any{}
	var errs []error
	if s.dev.Status != nil {
		var got map[string]any
		_, got, errs = s.flashing()
		values["answering"] = got != nil
		maps.Copy(values, got)
	}
	if !s.dev.Writable {
		return values, errs
	}
	now, wanted := s.now(), len(s.state.Until) > 0
	values["wanted"] = wanted
	values["reasons"] = strings.Join(slices.Sorted(maps.Keys(s.state.Until)), ", ")
	values["minutes_left"] = int((max(0, s.latest().Sub(now)) + time.Minute - 1) / time.Minute)
	if on, ok := values["flashing"].(bool); ok {
		// Someone at the beacon may switch it on. That is no fault.
		values["fault"] = wanted && !on || s.state.TurnOff && on
	}
	return values, errs
}

// latest is when the last reason ends, the zero time without any.
func (s *beaconSource) latest() time.Time {
	var out time.Time
	for _, t := range s.state.Until {
		if t.After(out) {
			out = t
		}
	}
	return out
}

func (s *beaconSource) save() error {
	b, _ := json.Marshal(s.state)
	if err := saveFile(s.path, b); err != nil {
		return fmt.Errorf("the edge node can't note when the beacon is to go off: %w", err)
	}
	return nil
}

// beaconCommand is the value of a write command:
// {"on": true, "minutes": 60, "reason": "wind"}, or plain true or false.
type beaconCommand struct {
	On      *bool   `json:"on"`
	Minutes *int    `json:"minutes"`
	Reason  *string `json:"reason"`
}

func parseBeaconCommand(value json.RawMessage) (beaconCommand, error) {
	var c beaconCommand
	var plain bool
	if string(value) != "null" && json.Unmarshal(value, &plain) == nil {
		c.On = &plain
	} else {
		dec := json.NewDecoder(bytes.NewReader(value))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil || c.On == nil {
			return c, errors.New(`a beacon takes true, false or {"on": true, "minutes": 60, "reason": "..."}`)
		}
	}
	if c.Minutes != nil && (!*c.On || *c.Minutes < 1 || *c.Minutes > maxBeaconTime) {
		return c, fmt.Errorf("minutes are 1 to %d, for switching on", maxBeaconTime)
	}
	if c.Reason != nil {
		*c.Reason = strings.TrimSpace(*c.Reason)
		if *c.Reason == "" {
			*c.Reason = defaultReason
		}
		if len(*c.Reason) > 100 || strings.ContainsAny(*c.Reason, ",\n\r\t") {
			return c, errors.New("the reason is at most 100 characters, without commas")
		}
	}
	return c, nil
}

// Write switches the beacon on for a reason, or off: for one reason if it
// gives one, otherwise altogether.
func (s *beaconSource) Write(stream string, value json.RawMessage) error {
	if stream != beaconStream {
		return fmt.Errorf("%q is not a writable point on %s, only %q", stream, s.dev.Name, beaconStream)
	}
	if !s.dev.Writable {
		return fmt.Errorf("%s is read-only: set writable for it on the edge node", s.dev.Name)
	}
	c, err := parseBeaconCommand(value)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	if !*c.On {
		if c.Reason != nil {
			if _, ok := s.state.Until[*c.Reason]; !ok {
				if s.state.TurnOff {
					return errors.New("the beacon would not go off yet. The edge node keeps trying to switch it off")
				}
				return nil // over already; whatever else has it flash stays
			}
			if delete(s.state.Until, *c.Reason); len(s.state.Until) > 0 {
				return s.save()
			}
		}
		s.state.Until = map[string]time.Time{}
		if err := s.turnOff(); err != nil {
			return fmt.Errorf("%w. The edge node keeps trying to switch it off", err)
		}
		return nil
	}
	reason, minutes := defaultReason, beaconMinutes
	if c.Reason != nil {
		reason = *c.Reason
	}
	if c.Minutes != nil {
		minutes = *c.Minutes
	}
	before := beaconState{maps.Clone(s.state.Until), s.state.TurnOff}
	s.state.Until[reason] = s.now().Add(time.Duration(minutes) * time.Minute)
	s.state.TurnOff = false
	// First on disk: one that flashes must also go off after a power cut.
	if err := s.save(); err != nil {
		s.state = before
		return err
	}
	_, _, err = s.do(&s.dev.SwitchOn, s.latest().Sub(s.now()))
	var not errNotSent
	if errors.As(err, &not) {
		s.state = before
		return errors.Join(err, s.save())
	}
	if err != nil {
		// It may have heard it, so the end stands.
		return err
	}
	return s.confirm(true)
}

// turnOff switches it off, or notes that this still has to be done.
func (s *beaconSource) turnOff() error {
	s.state.TurnOff, s.retryAt = true, s.now().Add(beaconRetry)
	saved := s.save()
	if _, _, err := s.do(&s.dev.SwitchOff, 0); err != nil {
		return err
	}
	if err := s.confirm(false); err != nil {
		return err
	}
	s.state.TurnOff = false
	return cmp.Or(saved, s.save())
}

// confirm waits until the beacon says that it does as it was told.
func (s *beaconSource) confirm(on bool) error {
	if s.dev.Status == nil {
		return nil
	}
	deadline := time.Now().Add(s.dev.ConfirmWithin.or(5 * time.Second))
	for {
		got, values, errs := s.flashing()
		_, known := values["flashing"]
		if known && got == on {
			return nil
		}
		if time.Now().After(deadline) {
			switch {
			case !known:
				return fmt.Errorf("the beacon took the command, but its state can't be read: %w", errors.Join(errs...))
			case on:
				return errors.New("the beacon took the command, but reports that it is not flashing")
			}
			return errors.New("the beacon took the command, but reports that it still flashes")
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// expire forgets the reasons that are over and reports whether there were any.
func (s *beaconSource) expire() bool {
	now, any := s.now(), false
	for r, t := range s.state.Until {
		if !now.Before(t) {
			delete(s.state.Until, r)
			any = true
		}
	}
	if any && len(s.state.Until) == 0 {
		s.state.TurnOff, s.retryAt = true, time.Time{}
	}
	return any
}

// Tend switches the beacon off when its time is up, again and again until it
// says that it did. It reports whether anything happened.
func (s *beaconSource) Tend() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := s.expire()
	if !s.dev.Writable || !s.state.TurnOff || s.now().Before(s.retryAt) {
		if changed {
			return true, s.save()
		}
		return false, nil
	}
	return true, s.turnOff()
}
