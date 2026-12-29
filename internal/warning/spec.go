// Package warning holds the logic of a warning system: which readings it
// looks at, what makes each of its levels start and end, and what its signs,
// beacons and cameras do at each level. People set all of it up themselves, so
// that one system can warn of ice with four signs and another of high water
// with a siren. This package decides on the level; the engine reads the
// equipment and carries out the responses.
package warning

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/expr"
)

// Streams that a system gets from its warning. The inputs are kept beside them
// under their own keys.
const (
	StreamLevel   = "warning_level"      // 0 for none, else the number of the level
	StreamName    = "warning_level.name" // "none" or its name
	StreamMissing = "warning_missing"    // how many inputs have no reading
	None          = "none"
	streamPrefix  = "warning_"
)

// Limits of a warning.
const (
	maxInputs     = 16 // an automation takes 20, some of which are ours
	maxLevels     = 6
	maxGroups     = 8
	maxConditions = 12
	maxResponses  = 24
	maxHold       = 24 * time.Hour
	defaultKeep   = 15 * time.Minute
	defaultMaxAge = 15 * time.Minute
	// MaxPriority keeps the messages of a warning below those that people
	// write themselves, which have 128.
	MaxPriority = 127
)

// Duration is a time.Duration written like "15m".
type Duration time.Duration

// MarshalText writes the duration as text.
func (d Duration) MarshalText() ([]byte, error) { return []byte(d.D().String()), nil }

// UnmarshalText reads text such as "90s", "10m" or "1h".
func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil {
		return fmt.Errorf("%q is not a time like 90s, 10m or 1h", b)
	}
	*d = Duration(v)
	return nil
}

// D returns the time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// Spec is the whole logic of one warning system.
type Spec struct {
	Inputs    []Input    `json:"inputs"`
	Levels    []Level    `json:"levels"` // the least severe first
	Responses []Response `json:"responses,omitempty"`
	// Keep is how long a condition stays as it was when its input is lost.
	Keep     Duration `json:"keep,omitempty"`
	Timezone string   `json:"timezone,omitempty"` // of hour, weekday and month in expressions; default UTC
}

// How the readings of several devices, or of a period, become one.
const (
	FnMax    = "max"
	FnMin    = "min"
	FnAvg    = "avg"
	FnMedian = "median"
	FnSum    = "sum"
	FnChange = "change" // of a period: the newest less the oldest
)

// What a condition counts as while its input has no reading.
const (
	LostKeep = "keep" // as it was, for a while
	LostYes  = "yes"  // as met: rather one warning too many
	LostNo   = "no"
)

// Input is one value the levels look at, from one or many devices.
type Input struct {
	Key     string   `json:"key"` // its name in expressions and messages
	Name    string   `json:"name,omitempty"`
	Unit    string   `json:"unit,omitempty"`
	Part    string   `json:"part"`              // the part of the system that measures it
	Devices []string `json:"devices,omitempty"` // only these of the part
	Stream  string   `json:"stream"`
	// Over and Fn turn the readings of a period into one per device, such as
	// the average of 10 minutes. Without Over the newest one counts.
	Over Duration `json:"over,omitempty"`
	Fn   string   `json:"fn,omitempty"`
	// Combine makes one value of all devices. Texts are kept side by side.
	Combine string   `json:"combine,omitempty"`
	MaxAge  Duration `json:"maxAge,omitempty"`  // an older reading does not count, default 15m
	AtLeast int      `json:"atLeast,omitempty"` // devices that must have one, default 1
	Lost    string   `json:"lost,omitempty"`
	// SkipSuspect leaves out readings that the quality checks doubt. Bad ones
	// never count.
	SkipSuspect bool `json:"skipSuspect,omitempty"`
}

// Severities of a level, as the map shows them.
const (
	Advisory = "advisory"
	Warning  = "warning"
)

// Level is one step of the warning. It starts when any of its groups is met,
// and ends when none is.
type Level struct {
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	Severity   string   `json:"severity"`
	Any        []Group  `json:"any"`
	RaiseAfter Duration `json:"raiseAfter,omitempty"` // how long it must be met before the level starts
	ClearAfter Duration `json:"clearAfter,omitempty"` // how long it must not be met before it ends
}

// Group is met when enough of its conditions are.
type Group struct {
	Need int         `json:"need,omitempty"` // how many; 0 is all of them
	Of   []Condition `json:"of"`
}

// Condition compares an input with a value, or is an expression.
type Condition struct {
	Input string   `json:"input,omitempty"`
	Op    string   `json:"op,omitempty"` // lt, lte, gt, gte, eq, ne, in, contains
	Value any      `json:"value,omitempty"`
	End   *float64 `json:"end,omitempty"` // with lt to gte: once met, it is until the value is past this
	Expr  string   `json:"expr,omitempty"`
}

// Actions of a response.
const (
	ActMessage  = "message"  // on signs
	ActBeacon   = "beacon"   // flash
	ActCamera   = "camera"   // turn to a saved position
	ActSnapshot = "snapshot" // take a picture
	ActCommand  = "command"  // any other command
	ActEmail    = "email"
)

// Response is what some equipment does at some levels.
type Response struct {
	Key     string            `json:"key"`
	Name    string            `json:"name,omitempty"`
	Levels  []string          `json:"levels"` // keys
	Action  string            `json:"action"`
	Part    string            `json:"part,omitempty"`
	Devices []string          `json:"devices,omitempty"` // only these of the part
	Labels  map[string]string `json:"labels,omitempty"`  // only those with these labels too

	Text     string `json:"text,omitempty"` // message, email; may contain {{ expression }}
	Minutes  int    `json:"minutes,omitempty"`
	Priority int    `json:"priority,omitempty"` // message: 1 to 127
	Flash    bool   `json:"flash,omitempty"`    // message: the sign's own beacons too

	Preset    string `json:"preset,omitempty"`    // camera
	EndPreset string `json:"endPreset,omitempty"` // camera: where it turns afterwards

	Command   string         `json:"command,omitempty"`
	Params    map[string]any `json:"params,omitempty"`
	EndParams map[string]any `json:"endParams,omitempty"` // takes the command back

	Emails  []string `json:"emails,omitempty"`
	Subject string   `json:"subject,omitempty"`

	// Repeat is after how long it is done again while the level lasts. A
	// message is sent again a little before its minutes are over.
	Repeat Duration `json:"repeat,omitempty"`
}

// Asks reports whether a person has to agree, unless somebody set it automatic.
// A picture or an email changes nothing on the road.
func (r Response) Asks() bool { return r.Action != ActSnapshot && r.Action != ActEmail }

var (
	keyRe    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	streamRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	uuidRe   = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	fns      = []string{FnMax, FnMin, FnAvg, FnMedian, FnSum}
	clock    = []string{"hour", "weekday", "month"}
	taken    = []string{"ts", "device", "event", "true", "false", "null", "and", "or", "not", "hour", "weekday", "month", "level"}
)

// Warnings say what is wrong in the words of the form.
func bad(format string, args ...any) error { return fmt.Errorf("warning: "+format, args...) }

func between(d Duration, lo, hi time.Duration) bool { return d.D() >= lo && d.D() <= hi }

// Validate checks a warning against the parts of its system and fills
// defaults. In a template there are no devices to name.
func (s *Spec) Validate(parts []string, template bool) error {
	if _, err := time.LoadLocation(s.Timezone); err != nil || s.Timezone == "Local" {
		return bad("%q is not a time zone like America/Halifax", s.Timezone)
	}
	if s.Keep == 0 {
		s.Keep = Duration(defaultKeep)
	}
	if !between(s.Keep, time.Second, maxHold) {
		return bad("a lost reading counts for at most 24h")
	}
	if len(s.Inputs) == 0 || len(s.Inputs) > maxInputs {
		return bad("needs 1 to %d inputs", maxInputs)
	}
	devices := func(what, part string, ids []string) error {
		switch {
		case !slices.Contains(parts, part):
			return bad("%s: there is no part %q", what, part)
		case template && len(ids) > 0:
			return bad("%s: a template names no devices; use a part of its own or a label", what)
		case len(ids) > 100:
			return bad("%s: at most 100 devices", what)
		case slices.ContainsFunc(ids, func(id string) bool { return !uuidRe.MatchString(id) }):
			return bad("%s: devices are given by their ID", what)
		}
		return nil
	}
	var inputs []string
	for i := range s.Inputs {
		in := &s.Inputs[i]
		if !keyRe.MatchString(in.Key) || slices.Contains(taken, in.Key) || strings.HasPrefix(in.Key, streamPrefix) || slices.Contains(inputs, in.Key) {
			return bad("input %d needs a key of its own: a small letter, then small letters, digits or _", i+1)
		}
		inputs = append(inputs, in.Key)
		what := "input " + in.Key
		if err := devices(what, in.Part, in.Devices); err != nil {
			return err
		}
		if in.Combine == "" {
			in.Combine = FnMax
		}
		if in.MaxAge == 0 {
			in.MaxAge = Duration(defaultMaxAge)
		}
		if in.AtLeast == 0 {
			in.AtLeast = 1
		}
		if in.Lost == "" {
			in.Lost = LostKeep
		}
		if in.Over != 0 && in.Fn == "" {
			in.Fn = FnAvg
		}
		switch {
		case !streamRe.MatchString(in.Stream):
			return bad("%s: needs the stream it reads", what)
		case len(in.Name) > 100 || len(in.Unit) > 20:
			return bad("%s: the name is at most 100 characters, the unit 20", what)
		case !slices.Contains(fns, in.Combine):
			return bad("%s: combine is one of %v", what, fns)
		case in.Over != 0 && !between(in.Over, time.Minute, maxHold):
			return bad("%s: over is from 1m to 24h", what)
		case in.Over == 0 && in.Fn != "":
			return bad("%s: fn needs over, the period", what)
		case in.Fn != "" && in.Fn != FnChange && !slices.Contains(fns, in.Fn):
			return bad("%s: fn is one of %v or change", what, fns)
		case !between(in.MaxAge, 10*time.Second, 7*maxHold):
			return bad("%s: maxAge is from 10s to 168h", what)
		case in.AtLeast < 1 || in.AtLeast > 100:
			return bad("%s: atLeast is from 1 to 100", what)
		case !slices.Contains([]string{LostKeep, LostYes, LostNo}, in.Lost):
			return bad("%s: lost is keep, yes or no", what)
		}
	}
	if len(s.Levels) == 0 || len(s.Levels) > maxLevels {
		return bad("needs 1 to %d levels", maxLevels)
	}
	var levels, names []string
	for i := range s.Levels {
		l := &s.Levels[i]
		if !keyRe.MatchString(l.Key) || l.Key == None || slices.Contains(levels, l.Key) {
			return bad("level %d needs a key of its own: a small letter, then small letters, digits or _", i+1)
		}
		levels = append(levels, l.Key)
		l.Name = strings.TrimSpace(l.Name)
		lower := strings.ToLower(l.Name)
		switch {
		case l.Name == "" || len(l.Name) > 60 || lower == None || slices.Contains(names, lower):
			return bad("level %d needs a name of its own, of at most 60 characters", i+1)
		case l.Severity != Advisory && l.Severity != Warning:
			return bad("level %s: severity is advisory or warning", l.Name)
		case !between(l.RaiseAfter, 0, maxHold) || !between(l.ClearAfter, 0, maxHold):
			return bad("level %s: raiseAfter and clearAfter are at most 24h", l.Name)
		case len(l.Any) == 0 || len(l.Any) > maxGroups:
			return bad("level %s: needs 1 to %d groups of conditions", l.Name, maxGroups)
		}
		names = append(names, lower)
		for g, group := range l.Any {
			where := fmt.Sprintf("level %s, group %d", l.Name, g+1)
			if len(group.Of) == 0 || len(group.Of) > maxConditions {
				return bad("%s: needs 1 to %d conditions", where, maxConditions)
			}
			if group.Need < 0 || group.Need > len(group.Of) {
				return bad("%s: cannot need %d of %d conditions", where, group.Need, len(group.Of))
			}
			for n := range group.Of {
				if err := group.Of[n].validate(inputs); err != nil {
					return bad("%s, condition %d: %w", where, n+1, err)
				}
			}
		}
	}
	if len(s.Responses) > maxResponses {
		return bad("at most %d responses", maxResponses)
	}
	var keys []string
	for i := range s.Responses {
		r := &s.Responses[i]
		if !keyRe.MatchString(r.Key) || slices.Contains(keys, r.Key) {
			return bad("response %d needs a key of its own: a small letter, then small letters, digits or _", i+1)
		}
		keys = append(keys, r.Key)
		what := fmt.Sprintf("response %d", i+1)
		if r.Name = strings.TrimSpace(r.Name); r.Name != "" {
			what = "response " + r.Name
		}
		if len(r.Name) > 100 {
			return bad("%s: the name is at most 100 characters", what)
		}
		if len(r.Levels) == 0 {
			return bad("%s: choose at least one level", what)
		}
		for _, l := range r.Levels {
			if !slices.Contains(levels, l) {
				return bad("%s: there is no level %q", what, l)
			}
		}
		if r.Action != ActEmail {
			if err := devices(what, r.Part, r.Devices); err != nil {
				return err
			}
		}
		if err := r.validate(s, append(slices.Clone(inputs), "level")); err != nil {
			return bad("%s: %w", what, err)
		}
	}
	return nil
}

func (c *Condition) validate(inputs []string) error {
	if c.Expr != "" {
		if c.Input != "" || c.Op != "" || c.Value != nil || c.End != nil {
			return errors.New("give an expression or a comparison, not both")
		}
		if len(c.Expr) > 1000 {
			return errors.New("the expression is at most 1000 characters")
		}
		p, err := expr.Parse(c.Expr)
		if err != nil {
			return err
		}
		for _, v := range p.Vars() {
			if !slices.Contains(inputs, v) && !slices.Contains(clock, v) {
				return fmt.Errorf("there is no input %q", v)
			}
		}
		return nil
	}
	if !slices.Contains(inputs, c.Input) {
		return fmt.Errorf("there is no input %q", c.Input)
	}
	n, isNumber := number(c.Value)
	text, isText := c.Value.(string)
	list, isList := c.Value.([]any)
	switch c.Op {
	case "lt", "lte", "gt", "gte":
		if !isNumber {
			return errors.New("needs a number to compare with")
		}
		if c.End != nil {
			if below := c.Op[0] == 'l'; below && *c.End < n || !below && *c.End > n {
				return errors.New("must end on the safe side of where it starts")
			}
		}
		return nil
	case "eq", "ne", "contains":
		if c.Op == "contains" && !isText || !isNumber && (!isText || strings.TrimSpace(text) == "" || len(text) > 200) {
			return errors.New("needs a value to compare with")
		}
	case "in":
		if !isList || len(list) == 0 || len(list) > 50 {
			return errors.New("needs 1 to 50 values, one of which it must be")
		}
		for _, v := range list {
			if _, ok := number(v); ok {
				continue
			}
			if t, ok := v.(string); !ok || strings.TrimSpace(t) == "" || len(t) > 200 {
				return errors.New("its values are numbers or texts")
			}
		}
	default:
		return fmt.Errorf("%q is not a comparison", c.Op)
	}
	if c.End != nil {
		return errors.New("only below and above can end at another value")
	}
	return nil
}

func (r *Response) validate(s *Spec, vars []string) error {
	template := func(name string, v any) error {
		used, err := expr.CheckTemplates(v)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		for _, u := range used {
			if !slices.Contains(vars, u) {
				return fmt.Errorf("%s: there is no input %q", name, u)
			}
		}
		return nil
	}
	if r.Repeat != 0 && !between(r.Repeat, time.Minute, 7*maxHold) {
		return errors.New("repeat is from 1m to 168h")
	}
	// What the action does not use must not look as if it did something.
	extra := Response{Key: r.Key, Name: r.Name, Levels: r.Levels, Action: r.Action, Part: r.Part, Devices: r.Devices, Labels: r.Labels, Repeat: r.Repeat}
	timed := func() error {
		if r.Minutes == 0 {
			r.Minutes = 60
		}
		if r.Minutes < 2 || r.Minutes > 24*60 {
			return errors.New("minutes is from 2 to 1440")
		}
		if r.Repeat == 0 {
			r.Repeat = Duration(time.Duration(r.Minutes-min(5, r.Minutes/2)) * time.Minute)
		}
		if r.Repeat.D() >= time.Duration(r.Minutes)*time.Minute {
			return errors.New("repeat must be shorter than its minutes, or it goes dark in between")
		}
		return nil
	}
	switch r.Action {
	case ActMessage:
		if strings.TrimSpace(r.Text) == "" || len(r.Text) > 1000 {
			return errors.New("needs the text of the message, at most 1000 characters")
		}
		if err := timed(); err != nil {
			return err
		}
		if r.Priority == 0 {
			r.Priority = 80
			for _, l := range s.Levels {
				if slices.Contains(r.Levels, l.Key) && l.Severity == Warning {
					r.Priority = 90
				}
			}
		}
		if r.Priority < 1 || r.Priority > MaxPriority {
			return fmt.Errorf("priority is from 1 to %d; messages that people write have 128", MaxPriority)
		}
		extra.Text, extra.Minutes, extra.Priority, extra.Flash = r.Text, r.Minutes, r.Priority, r.Flash
		if err := template("text", r.Text); err != nil {
			return err
		}
	case ActBeacon:
		if err := timed(); err != nil {
			return err
		}
		extra.Minutes = r.Minutes
	case ActCamera:
		if r.Preset == "" || len(r.Preset) > 100 || len(r.EndPreset) > 100 {
			return errors.New("needs the saved position that the cameras turn to")
		}
		extra.Preset, extra.EndPreset = r.Preset, r.EndPreset
	case ActSnapshot:
	case ActCommand:
		if !streamRe.MatchString(r.Command) {
			return errors.New("needs the name of the command")
		}
		extra.Command, extra.Params, extra.EndParams = r.Command, r.Params, r.EndParams
		if err := template("params", r.Params); err != nil {
			return err
		}
		if err := template("endParams", r.EndParams); err != nil {
			return err
		}
	case ActEmail:
		if len(r.Emails) == 0 || len(r.Emails) > 20 {
			return errors.New("needs 1 to 20 addresses")
		}
		if len(r.Subject) > 200 || len(r.Text) > 5000 {
			return errors.New("the subject is at most 200 characters, the text 5000")
		}
		extra.Emails, extra.Subject, extra.Text = r.Emails, r.Subject, r.Text
		if err := template("text", []any{r.Subject, r.Text}); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%q is not an action", r.Action)
	}
	extra.Repeat = r.Repeat
	*r = extra
	return nil
}

// Number returns the number of a level, 0 if there is none with that key.
func (s *Spec) Number(key string) int {
	return slices.IndexFunc(s.Levels, func(l Level) bool { return l.Key == key }) + 1
}

// LevelName returns the name of a level by its number.
func (s *Spec) LevelName(n int) string {
	if n < 1 || n > len(s.Levels) {
		return None
	}
	return s.Levels[n-1].Name
}

// At returns the numbers of the levels at which a response acts, in order.
func (s *Spec) At(r Response) []int {
	var out []int
	for i, l := range s.Levels {
		if slices.Contains(r.Levels, l.Key) {
			out = append(out, i+1)
		}
	}
	return out
}

// EachDevice calls fn for every list of devices in the spec, to change it.
func (s *Spec) EachDevice(fn func([]string) ([]string, error)) error {
	var err error
	for i := range s.Inputs {
		if s.Inputs[i].Devices, err = fn(s.Inputs[i].Devices); err != nil {
			return err
		}
	}
	for i := range s.Responses {
		if s.Responses[i].Devices, err = fn(s.Responses[i].Devices); err != nil {
			return err
		}
	}
	return nil
}
