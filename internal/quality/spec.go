// Package quality judges readings as they arrive: whether a value is
// possible, changes as it should, and fits what other sensors say. It only
// decides; the store keeps the marks with the readings.
package quality

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/K0I05/signalsmesh/internal/expr"
)

// LimitsKey is the server attribute with a device's own limits, a Limits by
// stream. What it leaves out stays as the calculation has it.
const LimitsKey = "quality_limits"

// Mark is what the checks made of a reading.
type Mark int16

// Marks. Only bad readings are left out of what the server works out.
const (
	Good    Mark = 0
	Suspect Mark = 1
	Bad     Mark = 2
)

// String is the name that people and the API use.
func (m Mark) String() string {
	switch m {
	case Good:
		return "good"
	case Suspect:
		return "suspect"
	}
	return "bad"
}

// ParseMark reads the name of a mark.
func ParseMark(s string) (Mark, error) {
	for _, m := range []Mark{Good, Suspect, Bad} {
		if s == m.String() {
			return m, nil
		}
	}
	return 0, fmt.Errorf("a mark is good, suspect or bad, not %q", s)
}

// MarshalText writes the mark's name.
func (m Mark) MarshalText() ([]byte, error) { return []byte(m.String()), nil }

// UnmarshalText reads the mark's name.
func (m *Mark) UnmarshalText(b []byte) (err error) {
	*m, err = ParseMark(string(b))
	return err
}

// Duration is a time.Duration written as text, such as "6h" or "90s".
type Duration time.Duration

// D returns the time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// MarshalText writes the duration as text.
func (d Duration) MarshalText() ([]byte, error) {
	s := d.D().String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return []byte(s), nil
}

// UnmarshalText reads text such as "90s", "10m" or "6h".
func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil {
		return fmt.Errorf("invalid duration %q", b)
	}
	*d = Duration(v)
	return nil
}

// Spec is the checks of a kind of device.
type Spec struct {
	// Streams has the limits by stream. One * in a name stands for any
	// letters and digits: pavement*.surface_temperature.
	Streams map[string]Limits `json:"streams"`
	// Agree has what must be true between the readings of one device.
	Agree []Rule `json:"agree,omitempty"`
	// Near says which other devices count as neighbours.
	Near *Near `json:"near,omitempty"`
	// Derived has streams that the device worked out from others of its own.
	// They are bad when all of those are, and suspect when any is not good.
	Derived map[string][]string `json:"derived,omitempty"`
}

// Limits is what a stream's numbers must keep to.
type Limits struct {
	Min *float64 `json:"min,omitempty"` // possible at all; outside is bad
	Max *float64 `json:"max,omitempty"`
	// Usual is a narrower range in some months; outside is suspect.
	Usual []Usual `json:"usual,omitempty"`
	// Jump has the most a value can change within a time, shortest time first.
	Jump  []Step `json:"jump,omitempty"`
	Stuck *Stuck `json:"stuck,omitempty"`
	// Near is how far it may be from the middle value of the neighbours.
	Near *float64 `json:"near,omitempty"`
	// Off leaves the stream unchecked.
	Off bool `json:"off,omitempty"`
}

// Usual is the range of values to expect in some months.
type Usual struct {
	Months []int    `json:"months"` // 1 to 12
	Min    *float64 `json:"min,omitempty"`
	Max    *float64 `json:"max,omitempty"`
}

// Step is a change that is possible within a time.
type Step struct {
	By float64  `json:"by"`
	In Duration `json:"in"`
}

// Stuck says when a value that does not move is a fault.
type Stuck struct {
	For Duration `json:"for"`
	By  float64  `json:"by,omitempty"` // the least change that counts, default any
	// Except has values that may stay as they are, such as a road at 0 °C.
	Except *Band `json:"except,omitempty"`
	// While limits the check to when another stream is above a value: the
	// wind's direction only has to change while the wind blows.
	While *While `json:"while,omitempty"`
}

// Band is a range of values with its ends. An end that is not given is open.
type Band struct {
	Min *float64 `json:"min,omitempty"`
	Max *float64 `json:"max,omitempty"`
}

// While is a stream that must be above a value.
type While struct {
	Stream string  `json:"stream"`
	Above  float64 `json:"above"`
}

// Rule is something that must hold between readings. A * in its streams
// stands for the same text in all of them, and the rule holds for each.
type Rule struct {
	Name string `json:"name"` // what is wrong when it does not hold
	OK   string `json:"ok"`   // an expression
	// Inputs names streams for the expression. Without, a name in it is the
	// stream of that name.
	Inputs map[string]string `json:"inputs,omitempty"`
	Marks  []string          `json:"marks,omitempty"` // the streams at fault, default the inputs
	Mark   *Mark             `json:"mark,omitempty"`  // suspect (default) or bad

	prog *expr.Program
}

// Near says which devices of the same calculation are neighbours.
type Near struct {
	Km      float64  `json:"km"`
	Height  float64  `json:"height,omitempty"`  // most difference in m, where both heights are known
	AtLeast int      `json:"atLeast,omitempty"` // fewer do not decide, default 2
	Within  Duration `json:"within,omitempty"`  // how old their readings may be, default 90m
}

const (
	maxStreams = 200
	maxRules   = 50
	maxKm      = 500
)

var (
	pattern = regexp.MustCompile(`^[A-Za-z0-9_.\-]*\*?[A-Za-z0-9_.\-]*$`)
	varName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
)

func checkPattern(s string) error {
	if s == "" || s == "*" || len(s) > 64 || !pattern.MatchString(s) {
		return fmt.Errorf("%q is not a stream name: use letters, digits, _ . - and at most one *", s)
	}
	return nil
}

func finite(vals ...*float64) bool {
	return !slices.ContainsFunc(vals, func(v *float64) bool { return v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0)) })
}

func order(lo, hi *float64) error {
	if !finite(lo, hi) {
		return errors.New("limits must be numbers")
	}
	if lo != nil && hi != nil && *lo > *hi {
		return errors.New("min is above max")
	}
	return nil
}

// Validate checks limits.
func (l Limits) Validate() error {
	if err := order(l.Min, l.Max); err != nil {
		return err
	}
	for _, u := range l.Usual {
		if len(u.Months) == 0 || slices.ContainsFunc(u.Months, func(m int) bool { return m < 1 || m > 12 }) {
			return errors.New("usual needs months from 1 to 12")
		}
		if err := order(u.Min, u.Max); err != nil {
			return fmt.Errorf("usual: %w", err)
		}
	}
	for i, s := range l.Jump {
		if s.By <= 0 || s.In <= 0 || !finite(&s.By) {
			return errors.New("jump needs by and in above 0")
		}
		if i > 0 && (s.In <= l.Jump[i-1].In || s.By < l.Jump[i-1].By) {
			return errors.New("jump goes from the shortest time and smallest change to the longest and largest")
		}
	}
	if s := l.Stuck; s != nil {
		if s.For.D() < time.Minute || s.For.D() > 31*24*time.Hour {
			return errors.New("stuck.for must be between 1m and 744h")
		}
		if s.By < 0 || !finite(&s.By) {
			return errors.New("stuck.by cannot be below 0")
		}
		if s.Except != nil {
			if err := order(s.Except.Min, s.Except.Max); err != nil {
				return fmt.Errorf("stuck.except: %w", err)
			}
			if s.Except.Min == nil && s.Except.Max == nil {
				return errors.New("stuck.except needs min or max")
			}
		}
		if s.While != nil {
			if err := checkPattern(s.While.Stream); err != nil || strings.Contains(s.While.Stream, "*") {
				return errors.New("stuck.while needs the name of a stream")
			}
		}
	}
	if l.Near != nil && (*l.Near <= 0 || !finite(l.Near)) {
		return errors.New("near must be above 0")
	}
	return nil
}

// Compile checks the spec, fills in defaults and gets it ready to use.
func (s *Spec) Compile() error {
	if len(s.Streams) == 0 || len(s.Streams) > maxStreams {
		return fmt.Errorf("give limits for 1 to %d streams", maxStreams)
	}
	for name, l := range s.Streams {
		if err := checkPattern(name); err != nil {
			return err
		}
		if Own(name) {
			return fmt.Errorf("%s is a result of the checks themselves", name)
		}
		if err := l.Validate(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if l.Near != nil && s.Near == nil {
			return fmt.Errorf("%s: near needs the calculation's near, which says how far away neighbours may be", name)
		}
	}
	if n := s.Near; n != nil {
		if n.Km <= 0 || n.Km > maxKm || n.Height < 0 || !finite(&n.Km, &n.Height) {
			return fmt.Errorf("near.km must be above 0 and at most %d, and near.height not below 0", maxKm)
		}
		if n.AtLeast == 0 {
			n.AtLeast = 2
		}
		if n.AtLeast < 1 || n.AtLeast > mostNeighbours {
			return fmt.Errorf("near.atLeast must be between 1 and %d", mostNeighbours)
		}
		if n.Within == 0 {
			n.Within = Duration(90 * time.Minute)
		}
		if n.Within < 0 || n.Within.D() > 24*time.Hour {
			return errors.New("near.within must be at most 24h")
		}
	}
	if len(s.Agree) > maxRules {
		return fmt.Errorf("at most %d agree rules", maxRules)
	}
	names := map[string]bool{}
	for i := range s.Agree {
		r := &s.Agree[i]
		if r.Name == "" || strings.ContainsFunc(r.Name, unicode.IsControl) || len([]rune(r.Name)) > 100 || names[r.Name] || slices.Contains(Checks, r.Name) {
			return fmt.Errorf("agree rule %d needs a name of its own, at most 100 characters", i+1)
		}
		names[r.Name] = true
		if err := r.compile(); err != nil {
			return fmt.Errorf("agree rule %q: %w", r.Name, err)
		}
	}
	for name, from := range s.Derived {
		if err := checkPattern(name); err != nil || strings.Contains(name, "*") {
			return fmt.Errorf("derived: %q is not a stream name", name)
		}
		if len(from) == 0 {
			return fmt.Errorf("derived %s: name the streams it comes from", name)
		}
		for _, f := range from {
			if err := checkPattern(f); err != nil {
				return fmt.Errorf("derived %s: %w", name, err)
			}
		}
	}
	return nil
}

func (r *Rule) compile() error {
	var err error
	if r.prog, err = expr.Parse(r.OK); err != nil {
		return err
	}
	in := map[string]string{}
	for k, v := range r.Inputs {
		if !varName.MatchString(k) {
			return fmt.Errorf("bad variable name %q", k)
		}
		if err := checkPattern(v); err != nil {
			return err
		}
		in[k] = v
	}
	for _, v := range r.prog.Vars() {
		if _, ok := in[v]; !ok {
			in[v] = v
		}
	}
	if len(in) == 0 {
		return errors.New("it uses no stream")
	}
	r.Inputs = in
	for _, m := range r.Marks {
		if err := checkPattern(m); err != nil {
			return err
		}
	}
	if r.Mark == nil {
		m := Suspect
		r.Mark = &m
	}
	if *r.Mark == Good {
		return errors.New("mark must be suspect or bad")
	}
	return nil
}

// Decode reads and compiles a spec.
func Decode(b []byte) (*Spec, error) {
	s := &Spec{}
	if err := json.Unmarshal(b, s); err != nil {
		return nil, fmt.Errorf("invalid checks: %w", err)
	}
	return s, s.Compile()
}

// bind matches a name against a pattern and returns what * stands for.
func bind(pat, name string) (string, bool) {
	before, after, star := strings.Cut(pat, "*")
	if !star {
		return "", pat == name
	}
	if len(name) <= len(before)+len(after) || !strings.HasPrefix(name, before) || !strings.HasSuffix(name, after) {
		return "", false
	}
	mid := name[len(before) : len(name)-len(after)]
	return mid, !strings.ContainsAny(mid, ".-")
}

func fill(pat, with string) string { return strings.Replace(pat, "*", with, 1) }

// limitsOf returns the limits of a stream: those with its own name, or else
// of the longest pattern that fits.
func (s *Spec) limitsOf(stream string) (Limits, bool) {
	if l, ok := s.Streams[stream]; ok {
		return l, true
	}
	best := ""
	for p := range s.Streams {
		if _, ok := bind(p, stream); ok && (len(p) > len(best) || len(p) == len(best) && p < best) {
			best = p
		}
	}
	l, ok := s.Streams[best]
	return l, ok
}

// Changes is a device's own limits by stream, as people set them.
type Changes map[string]json.RawMessage

// ParseChanges reads the attribute with a device's own limits.
func ParseChanges(b []byte) (Changes, error) {
	var c Changes
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, errors.New(LimitsKey + ` must be like {"temperature": {"min": -45, "max": 45}}`)
	}
	for name, raw := range c {
		if err := checkPattern(name); err != nil || strings.Contains(name, "*") {
			return nil, fmt.Errorf("%q is not a stream name", name)
		}
		if _, err := change(Limits{}, raw); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return c, nil
}

// Fits reports whether a device's own limits make sense with the others.
func (s *Spec) Fits(c Changes) error {
	for name, raw := range c {
		l, _ := s.limitsOf(name)
		x, err := change(l, raw)
		if err == nil && x.Near != nil && s.Near == nil {
			err = errors.New("these checks do not compare neighbours")
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// change replaces the parts of limits that raw has; null takes one away.
func change(l Limits, raw json.RawMessage) (Limits, error) {
	b, err := json.Marshal(l) // so that nothing is shared with the original
	if err != nil {
		return l, err
	}
	base, set := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	if err := json.Unmarshal(b, &base); err != nil {
		return l, err
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		return l, errors.New("limits are an object")
	}
	for k, v := range set {
		if !slices.Contains([]string{"min", "max", "usual", "jump", "stuck", "near", "off"}, k) {
			return l, fmt.Errorf("there is no limit called %q", k)
		}
		base[k] = v
	}
	if b, err = json.Marshal(base); err != nil {
		return l, err
	}
	var out Limits
	if err := json.Unmarshal(b, &out); err != nil {
		return l, err
	}
	return out, out.Validate()
}
