package quality

import (
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/expr"
)

// Names of the checks, as they are kept with a reading. A rule under agree
// has the name that people gave it.
const (
	CheckRange    = "range"
	CheckUsual    = "usual"
	CheckJump     = "jump"
	CheckStuck    = "stuck"
	CheckNear     = "neighbours"
	CheckOperator = "operator"
	CheckDerived  = "derived"
	CheckInput    = "input" // the server worked it out from a suspect reading
)

// Checks are the names that rules cannot have.
var Checks = []string{CheckRange, CheckUsual, CheckJump, CheckStuck, CheckNear, CheckOperator, CheckDerived, CheckInput}

// Streams that the checks write themselves.
const (
	OwnPrefix     = "quality."
	StreamBad     = OwnPrefix + "bad"          // how many streams are bad now
	StreamSuspect = OwnPrefix + "suspect"      // and how many suspect
	StreamPercent = OwnPrefix + "good_percent" // of the checked readings of one report
)

// Own reports whether a stream is a result of the checks.
func Own(stream string) bool { return strings.HasPrefix(stream, OwnPrefix) }

const (
	mostNeighbours = 8
	// accepted is how many readings in a row at a new level make it the
	// true one after a jump.
	accepted = 3
	// stuckReadings is how many readings it takes at least to call a value
	// stuck.
	stuckReadings = 6
	// together is how old a reading may be to be compared with a new one of
	// another sensor.
	together = 15 * time.Minute
	ahead    = 5 * time.Minute // a clock may run ahead by this
)

// State is what is remembered of a stream between readings.
type State struct {
	Ref   *float64   `json:"r,omitempty"`  // the last value that made no jump
	RefAt *time.Time `json:"rt,omitempty"` // and when
	New   *float64   `json:"c,omitempty"`  // the level it seems to have jumped to
	NewN  int        `json:"cn,omitempty"` // readings there in a row
	// Same is a value the readings have stayed at since SameAt, SameN times.
	Same   *float64   `json:"s,omitempty"`
	SameAt *time.Time `json:"st,omitempty"`
	SameN  int        `json:"sn,omitempty"`
	Since  *time.Time `json:"m,omitempty"` // when the present mark began
}

// Last is the newest reading of a stream.
type Last struct {
	TS     time.Time
	Value  any
	Mark   *Mark // nil: not checked
	Checks []string
	State  State
}

// Result is what the checks made of one reading.
type Result struct {
	Mark   Mark
	Checks []string // that it failed
	State  State
	Late   bool // older than the newest one; State is not to be kept
}

// Fail notes that a check failed.
func (r *Result) Fail(m Mark, check string) {
	r.Mark = max(r.Mark, m)
	if !slices.Contains(r.Checks, check) {
		r.Checks = append(r.Checks, check)
	}
}

// Hold is what an operator decided about a stream.
type Hold struct {
	Stream string
	Mark   Mark // Good: trust it. Bad: out of use
	Until  *time.Time
}

// Profile is the checks of one device.
type Profile struct {
	Spec    *Spec
	Changes Changes
	Holds   []Hold
	// Neighbours returns recent readings of a stream nearby.
	Neighbours func(stream string, at time.Time) []float64

	mu     sync.Mutex
	limits map[string]streamLimits
}

type streamLimits struct {
	limits *Limits // nil: not checked
	off    bool    // because people switched it off
}

// LimitsOf returns the limits that count for a stream of this device, nil
// when it is not checked.
func (p *Profile) LimitsOf(stream string) *Limits { return p.limitsOf(stream).limits }

// off tells whether people switched a stream's checks off.
func (p *Profile) off(stream string) bool { return p.limitsOf(stream).off }

func (p *Profile) limitsOf(stream string) streamLimits {
	p.mu.Lock()
	defer p.mu.Unlock()
	if x, ok := p.limits[stream]; ok {
		return x
	}
	if p.limits == nil {
		p.limits = map[string]streamLimits{}
	}
	var x streamLimits
	if !Own(stream) {
		l, ok := p.Spec.limitsOf(stream)
		if raw, own := p.Changes[stream]; own {
			if c, err := change(l, raw); err == nil {
				l, ok = c, true
			}
		}
		if x.off = ok && l.Off; ok && !l.Off {
			x.limits = &l
		}
	}
	p.limits[stream] = x
	return x
}

// Checks reports whether any check looks at one of the values.
func (p *Profile) Checks(values map[string]any, now time.Time) bool {
	for stream := range values {
		if p.LimitsOf(stream) != nil || p.hold(stream, now) != nil {
			return true
		}
		if _, ok := p.Spec.Derived[stream]; ok {
			return true
		}
		for i := range p.Spec.Agree {
			for _, pat := range append(slices.Clone(p.Spec.Agree[i].Marks), slices.Collect(maps.Values(p.Spec.Agree[i].Inputs))...) {
				if _, ok := bind(pat, stream); ok {
					return true
				}
			}
		}
	}
	return false
}

func (p *Profile) hold(stream string, now time.Time) *Hold {
	for i, h := range p.Holds {
		if h.Stream == stream && (h.Until == nil || now.Before(*h.Until)) {
			return &p.Holds[i]
		}
	}
	return nil
}

// Number returns a reading as a number.
func Number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func same(a, b any) bool {
	x, ok := Number(a)
	y, too := Number(b)
	if ok || too {
		return ok && too && x == y
	}
	s, ok := a.(string)
	t, too := b.(string)
	return ok && too && s == t
}

func outside(v float64, lo, hi *float64) bool {
	return lo != nil && v < *lo || hi != nil && v > *hi
}

// Check judges the readings that one device took at ts. last has its newest
// readings and is brought up to date, so that calls for one report after the
// other build on each other. Streams without any check are left out.
func (p *Profile) Check(now, ts time.Time, values map[string]any, last map[string]Last) map[string]Result {
	out := map[string]Result{}
	fail := func(stream string, m Mark, check string) {
		r := out[stream]
		r.Fail(m, check)
		out[stream] = r
	}
	var checked []string
	for stream := range values {
		if p.LimitsOf(stream) != nil || p.hold(stream, now) != nil {
			checked = append(checked, stream)
		}
	}
	slices.Sort(checked)
	for _, stream := range checked {
		r := Result{}
		was, known := last[stream]
		if known && was.TS.After(now.Add(ahead)) {
			was, known = Last{}, false // its clock ran ahead
		}
		r.State = was.State
		// The same reading sent twice must not count as two.
		r.Late = known && !ts.After(was.TS)
		out[stream] = r
		if known && ts.Equal(was.TS) && was.Mark != nil && !slices.Contains(was.Checks, CheckInput) && same(was.Value, values[stream]) {
			// Sent again: what was found then still counts.
			r.Mark, r.Checks = *was.Mark, slices.Clone(was.Checks)
			out[stream] = r
			continue
		}
		l := p.LimitsOf(stream)
		v, num := Number(values[stream])
		if l == nil || !num {
			continue
		}
		if outside(v, l.Min, l.Max) {
			fail(stream, Bad, CheckRange)
			continue // it says nothing about the sensor's level
		}
		for _, u := range l.Usual {
			if slices.Contains(u.Months, int(ts.Month())) && outside(v, u.Min, u.Max) {
				fail(stream, Suspect, CheckUsual)
			}
		}
		if !r.Late {
			st := r.State
			if jumped(&st, l.Jump, v, ts) {
				fail(stream, Suspect, CheckJump)
			}
			if stuck(&st, l.Stuck, v, ts, was.TS, values, last) {
				fail(stream, Suspect, CheckStuck)
			}
			x := out[stream]
			x.State = st
			out[stream] = x
			if l.Near != nil && p.Neighbours != nil && p.Spec.Near != nil {
				if far(v, *l.Near, p.Neighbours(stream, ts), p.Spec.Near.AtLeast) {
					fail(stream, Suspect, CheckNear)
				}
			}
		}
	}
	p.agree(ts, values, last, out, fail)
	for _, stream := range checked {
		if h := p.hold(stream, now); h != nil {
			r := out[stream]
			switch {
			case h.Mark == Bad:
				r.Fail(Bad, CheckOperator)
			case !slices.Contains(r.Checks, CheckRange): // an impossible value stays bad
				r.Mark = Good
			}
			out[stream] = r
		}
	}
	p.derive(ts, values, last, out)
	for stream, r := range out {
		if r.Late {
			continue
		}
		if was, ok := last[stream]; !ok || was.Mark == nil || *was.Mark != r.Mark || r.State.Since == nil {
			at := ts
			r.State.Since = &at
			out[stream] = r
		}
		m := r.Mark
		last[stream] = Last{TS: ts, Value: values[stream], Mark: &m, Checks: r.Checks, State: r.State}
	}
	for stream, v := range values { // what rules may want to look at later
		if _, done := out[stream]; !done {
			if was, ok := last[stream]; !ok || ts.After(was.TS) {
				last[stream] = Last{TS: ts, Value: v}
			}
		}
	}
	return out
}

// jumped takes a value in and tells whether it is too far from the last one
// for the time between them.
func jumped(st *State, steps []Step, v float64, ts time.Time) bool {
	accept := func() bool {
		at := ts
		st.Ref, st.RefAt, st.New, st.NewN = &v, &at, nil, 0
		return false
	}
	if len(steps) == 0 {
		st.Ref, st.RefAt, st.New, st.NewN = nil, nil, nil, 0
		return false
	}
	if st.Ref == nil || st.RefAt == nil {
		return accept()
	}
	if math.Abs(v-*st.Ref) <= possible(steps, ts.Sub(*st.RefAt)) {
		return accept()
	}
	// It may be true after all: then the next ones are like it.
	if st.New != nil && math.Abs(v-*st.New) <= steps[0].By {
		st.NewN++
	} else {
		st.NewN = 1
	}
	st.New = &v
	if st.NewN >= accepted {
		return accept()
	}
	return true
}

// possible is the most change within d.
func possible(steps []Step, d time.Duration) float64 {
	for _, s := range steps {
		if d <= s.In.D() {
			return s.By
		}
	}
	s := steps[len(steps)-1]
	return s.By * d.Hours() / s.In.D().Hours()
}

// stuck takes a value in and tells whether it has not moved for too long.
func stuck(st *State, l *Stuck, v float64, ts, before time.Time, values map[string]any, last map[string]Last) bool {
	forget := func() bool { st.Same, st.SameAt, st.SameN = nil, nil, 0; return false }
	if l == nil {
		return forget()
	}
	if l.Except != nil && !outside(v, l.Except.Min, l.Except.Max) {
		return forget()
	}
	if w := l.While; w != nil {
		x, ok := values[w.Stream]
		if !ok {
			if p, has := last[w.Stream]; has && ts.Sub(p.TS) <= together {
				x = p.Value
			}
		}
		if n, ok := Number(x); !ok || n <= w.Above {
			return forget()
		}
	}
	moved := st.Same == nil || st.SameAt == nil
	if !moved {
		d := math.Abs(v - *st.Same)
		moved = d > 0 && d >= l.By-1e-9
	}
	// After a long silence nobody knows what it did meanwhile.
	if moved || ts.Sub(before) > l.For.D()/2 {
		at := ts
		st.Same, st.SameAt, st.SameN = &v, &at, 1
		return false
	}
	st.SameN++
	return st.SameN >= stuckReadings && ts.Sub(*st.SameAt) >= l.For.D()
}

// far tells whether v is away from the neighbours, who must agree among
// themselves to be believed.
func far(v, by float64, others []float64, atLeast int) bool {
	if len(others) < atLeast {
		return false
	}
	others = slices.Clone(others)
	slices.Sort(others)
	n := len(others)
	if others[n-1]-others[0] > by {
		return false
	}
	middle := others[n/2]
	if n%2 == 0 {
		middle = (middle + others[n/2-1]) / 2
	}
	return math.Abs(v-middle) > by
}

// agree looks at the rules between readings.
func (p *Profile) agree(ts time.Time, values map[string]any, last map[string]Last, out map[string]Result, fail func(string, Mark, string)) {
	read := func(stream string) (any, bool) {
		if p.off(stream) {
			return nil, false
		}
		if v, ok := values[stream]; ok {
			return v, out[stream].Mark != Bad
		}
		l, ok := last[stream]
		if !ok || l.TS.After(ts) || ts.Sub(l.TS) > together || l.Mark != nil && *l.Mark == Bad {
			return nil, false
		}
		return l.Value, true
	}
	for i := range p.Spec.Agree {
		r := &p.Spec.Agree[i]
		for _, with := range r.bindings(values) {
			env := map[string]any{}
			whole := true
			for name, pat := range r.Inputs {
				v, ok := read(fill(pat, with))
				if !ok {
					whole = false
					break
				}
				if b, is := v.(bool); is { // as they are when read back
					v, _ = Number(b)
				}
				env[name] = v
			}
			if !whole {
				continue
			}
			// An expression that these values do not suit decides nothing.
			if ok, err := r.prog.Eval(env); err != nil || expr.Truthy(ok) || ok == nil {
				continue
			}
			marks := r.Marks
			if len(marks) == 0 {
				for _, pat := range r.Inputs {
					marks = append(marks, pat)
				}
			}
			for _, pat := range marks {
				stream := fill(pat, with)
				if _, has := values[stream]; has && !Own(stream) && !p.off(stream) {
					if _, known := out[stream]; !known {
						l := last[stream]
						out[stream] = Result{State: l.State, Late: !l.TS.IsZero() && !ts.After(l.TS)}
					}
					fail(stream, *r.Mark, r.Name)
				}
			}
		}
	}
	// Streams that only a rule looks at are checked too, and good when it
	// holds.
	for i := range p.Spec.Agree {
		r := &p.Spec.Agree[i]
		for _, with := range r.bindings(values) {
			for _, pat := range r.Marks {
				stream := fill(pat, with)
				if _, has := values[stream]; !has || p.off(stream) {
					continue
				}
				if _, known := out[stream]; !known {
					l := last[stream]
					out[stream] = Result{State: l.State, Late: !l.TS.IsZero() && !ts.After(l.TS)}
				}
			}
		}
	}
}

// bindings returns what the * of a rule stands for in a report. A rule
// without one has a single, empty binding, if the report has any of its
// streams.
func (r *Rule) bindings(values map[string]any) []string {
	var out []string
	for stream := range values {
		for _, pat := range r.Inputs {
			if with, ok := bind(pat, stream); ok && !slices.Contains(out, with) && (with != "" || !r.starred()) {
				out = append(out, with)
			}
		}
	}
	slices.Sort(out)
	return out
}

func (r *Rule) starred() bool {
	for _, pat := range r.Inputs {
		if strings.Contains(pat, "*") {
			return true
		}
	}
	return false
}

// derive marks what the device itself worked out from marked readings.
func (p *Profile) derive(ts time.Time, values map[string]any, last map[string]Last, out map[string]Result) {
	for stream, from := range p.Spec.Derived {
		if _, has := values[stream]; !has {
			continue
		}
		n, bad, doubt := 0, 0, 0
		for s := range values {
			if !slices.ContainsFunc(from, func(pat string) bool { _, ok := bind(pat, s); return ok }) {
				continue
			}
			n++
			switch out[s].Mark {
			case Bad:
				bad++
			case Suspect:
				doubt++
			}
		}
		r, known := out[stream]
		if !known {
			l := last[stream]
			r = Result{State: l.State, Late: !l.TS.IsZero() && !ts.After(l.TS)}
		}
		switch {
		case n > 0 && bad == n:
			r.Fail(Bad, CheckDerived)
		case bad+doubt > 0:
			r.Fail(Suspect, CheckDerived)
		}
		out[stream] = r
	}
}

// Summary is the checks' own streams for a report, nil when none of its
// readings was checked or it came late. last must be up to date.
func (p *Profile) Summary(ts time.Time, results map[string]Result, last map[string]Last) map[string]any {
	n, good := 0, 0
	for stream, r := range results {
		if _, derived := p.Spec.Derived[stream]; derived || r.Late {
			continue
		}
		n++
		if r.Mark == Good {
			good++
		}
	}
	if n == 0 {
		return nil
	}
	bad, doubt := 0, 0
	for stream, l := range last {
		if _, derived := p.Spec.Derived[stream]; derived || l.Mark == nil || p.off(stream) || slices.Equal(l.Checks, []string{CheckInput}) {
			continue
		}
		switch *l.Mark {
		case Bad:
			bad++
		case Suspect:
			doubt++
		}
	}
	return map[string]any{
		StreamBad: float64(bad), StreamSuspect: float64(doubt),
		StreamPercent: math.Round(1000*float64(good)/float64(n)) / 10,
	}
}

// Encode writes a state for storing.
func (s State) Encode() string {
	b, _ := json.Marshal(s)
	return string(b)
}
