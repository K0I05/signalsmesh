package signalperf

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"
)

// Setup says where the detectors are, which the log does not.
type Setup struct {
	Detectors []Detector `json:"detectors"`
}

// SetupKey is the device attribute that holds a Setup.
const SetupKey = "signal_detectors"

// What a detector is for.
const (
	Arrivals = "arrivals"  // well before the stop line: counts vehicles as they come
	StopLine = "stop_line" // at the stop line: on while a vehicle waits there
)

// Detector is one that a measure may use.
type Detector struct {
	Detector int    `json:"detector"`
	Phase    int    `json:"phase"`
	Use      string `json:"use"`
	// Seconds is how long a vehicle that doesn't have to slow down takes
	// from an arrivals detector to the stop line.
	Seconds float64 `json:"seconds,omitempty"`
}

// ParseSetup reads and checks a Setup. Nothing at all is an empty one.
func ParseSetup(b json.RawMessage) (Setup, error) {
	var s Setup
	if len(b) == 0 || string(b) == "null" {
		return s, nil
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return Setup{}, fmt.Errorf(`%s must be like {"detectors": [{"detector": 10, "phase": 2, "use": "arrivals", "seconds": 5}]}`, SetupKey)
	}
	seen := map[[2]int]bool{}
	for _, d := range s.Detectors {
		switch {
		case d.Detector < 1 || d.Detector > 255 || d.Phase < 1 || d.Phase > 255:
			return Setup{}, fmt.Errorf("%s: detectors and phases are numbered 1 to 255", SetupKey)
		case d.Use != Arrivals && d.Use != StopLine:
			return Setup{}, fmt.Errorf("%s: detector %d: use must be %s or %s", SetupKey, d.Detector, Arrivals, StopLine)
		case !(d.Seconds >= 0 && d.Seconds <= 60):
			return Setup{}, fmt.Errorf("%s: detector %d: seconds must be 0 to 60", SetupKey, d.Detector)
		case seen[[2]int{d.Detector, d.Phase}]:
			return Setup{}, fmt.Errorf("%s: detector %d is listed twice for phase %d", SetupKey, d.Detector, d.Phase)
		}
		seen[[2]int{d.Detector, d.Phase}] = true
	}
	return s, nil
}

func (s Setup) of(phase int, use string) []Detector {
	var out []Detector
	for _, d := range s.Detectors {
		if d.Phase == phase && d.Use == use {
			out = append(out, d)
		}
	}
	return out
}

// Green is one green of a phase. Times are in milliseconds since the start
// of the report.
type Green struct {
	Phase   int     `json:"phase"`
	Start   int64   `json:"start"`
	Seconds float64 `json:"seconds"`        // of green
	Split   float64 `json:"split"`          // with its yellow and, if the log has it, red clearance
	Why     string  `json:"why,omitempty"`  // gap_out, max_out, force_off
	Walk    bool    `json:"walk,omitempty"` // people had a walk signal
	Pattern int     `json:"pattern,omitempty"`
	Failed  bool    `json:"failed,omitempty"` // did not clear the queue
}

// Cycle of a phase: from the start of its red to that of the next.
type Cycle struct {
	Red    int64 `json:"red"`
	Green  int64 `json:"green"`
	Yellow int64 `json:"yellow"`
	End    int64 `json:"end"`
}

// Bin counts the arrivals of a quarter of an hour.
type Bin struct {
	Start  int64 `json:"start"`
	Green  int   `json:"green"`
	Yellow int   `json:"yellow"`
	Red    int   `json:"red"`
}

// BinLength is that of a Bin.
const BinLength = 15 * time.Minute

// Phase sums up a phase. The sums are what several can be added up by.
type Phase struct {
	Phase        int     `json:"phase"`
	Greens       int     `json:"greens"`
	GreenSeconds float64 `json:"greenSeconds"`
	GapOuts      int     `json:"gapOuts"`
	MaxOuts      int     `json:"maxOuts"`
	ForceOffs    int     `json:"forceOffs"`

	// Of whole cycles, and only with an arrivals detector.
	Counted      bool    `json:"counted"`
	Cycles       int     `json:"cycles"`
	CycleSeconds float64 `json:"cycleSeconds"`
	CycleGreen   float64 `json:"cycleGreen"`
	Vehicles     int     `json:"vehicles"`
	OnGreen      int     `json:"onGreen"`
	OnYellow     int     `json:"onYellow"`
	OnRed        int     `json:"onRed"`
	DelaySeconds float64 `json:"delaySeconds"`

	// Greens that a stop line detector tells about, and those that left
	// vehicles waiting.
	Checked int `json:"checked"`
	Failed  int `json:"failed"`

	Walks       int     `json:"walks"`     // that somebody asked for
	WalkWait    float64 `json:"walkWait"`  // seconds from the call to the walk signal, in all
	LongestWait float64 `json:"walkWorst"` // the longest of them
}

// Add adds up two periods of a phase.
func (p *Phase) Add(q Phase) {
	p.Greens += q.Greens
	p.GreenSeconds += q.GreenSeconds
	p.GapOuts += q.GapOuts
	p.MaxOuts += q.MaxOuts
	p.ForceOffs += q.ForceOffs
	p.Counted = p.Counted || q.Counted
	p.Cycles += q.Cycles
	p.CycleSeconds += q.CycleSeconds
	p.CycleGreen += q.CycleGreen
	p.Vehicles += q.Vehicles
	p.OnGreen += q.OnGreen
	p.OnYellow += q.OnYellow
	p.OnRed += q.OnRed
	p.DelaySeconds += q.DelaySeconds
	p.Checked += q.Checked
	p.Failed += q.Failed
	p.Walks += q.Walks
	p.WalkWait += q.WalkWait
	p.LongestWait = max(p.LongestWait, q.LongestWait)
}

// Streams are the measures as values of a device, for a period of its own.
// Those that nothing is known about are left out.
func (p Phase) Streams() map[string]any {
	out := map[string]any{}
	name := fmt.Sprintf("phase%d.", p.Phase)
	if known := p.GapOuts + p.MaxOuts + p.ForceOffs; known > 0 {
		out[name+"at_limit"] = percent(p.MaxOuts+p.ForceOffs, known)
	}
	if p.Checked > 0 {
		out[name+"split_failures"] = float64(p.Failed)
	}
	if p.Counted && p.Cycles > 0 {
		out[name+"arrivals"] = float64(p.Vehicles)
		if p.Vehicles > 0 {
			out[name+"arrivals_on_green"] = percent(p.OnGreen, p.Vehicles)
			out[name+"arrival_delay"] = round1(p.DelaySeconds / float64(p.Vehicles))
		}
	}
	if p.Walks > 0 {
		out[name+"walk_wait"] = round1(p.WalkWait / float64(p.Walks))
	}
	return out
}

func percent(part, whole int) float64 { return round1(100 * float64(part) / float64(whole)) }

func round1(x float64) float64 { return math.Round(x*10) / 10 }

// Report is what a log says about a period.
type Report struct {
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
	Recorded float64   `json:"recorded"` // seconds of the period that the log covers
	Phases   []Phase   `json:"phases"`
	Greens   []Green   `json:"greens"`
	Preempts int       `json:"preempts"`

	// Of the phase that was asked for.
	Phase    int     `json:"phase,omitempty"`
	Cycles   []Cycle `json:"cycles,omitempty"`
	Arrivals []int64 `json:"arrivals,omitempty"` // when each would reach the stop line
	Bins     []Bin   `json:"bins,omitempty"`
}

// Lead is how much of the log before and after a period Analyze needs, for
// cycles that began before it or end after it.
const Lead = 15 * time.Minute

// A green fails when the stop line detector was busy for this share of both
// the green and the first seconds of the red after it: vehicles were still
// waiting. These are the usual limits of the measure.
const (
	busy       = 0.8
	redChecked = 5 * time.Second
)

type green struct {
	start, yellow, red, clear time.Time // red is the end of yellow, clear that of the red clearance
	run                       int       // of the log, between two interruptions
	why                       string
	walk                      bool
	pattern                   int
}

type span struct{ on, off time.Time }

type run struct{ from, to time.Time }

// log is what the events say, sorted out.
type log struct {
	runs     []run // of the log; nothing goes from one to the next
	greens   map[int][]green
	on       map[int][]span      // by detector
	starts   map[int][]time.Time // vehicles by detector
	walks    map[int][]span      // from the call to the walk signal
	preempts []time.Time
}

func read(events []Event) *log {
	l := &log{greens: map[int][]green{}, on: map[int][]span{}, starts: map[int][]time.Time{}, walks: map[int][]span{}}
	open := map[int]*green{}        // by phase, from green until the next one
	why := map[int]string{}         // the last reason given in this green
	occupied := map[int]time.Time{} // since when
	called := map[int]time.Time{}
	preempted := map[int]bool{}
	pattern, flashing, part := 0, false, 0
	keep := func(p int) {
		if g := open[p]; g != nil && !g.red.IsZero() {
			l.greens[p] = append(l.greens[p], *g)
		}
		delete(open, p)
		delete(why, p)
	}
	// stop ends all that goes on, because what follows doesn't connect.
	stop := func() {
		for p := range open {
			keep(p)
		}
		part++
		clear(called)
	}
	var last time.Time
	for _, e := range events {
		if e.Code == Interrupted || last.IsZero() || e.Time.Sub(last) > Silence {
			stop()
			for d, since := range occupied {
				l.on[d] = append(l.on[d], span{since, last})
			}
			clear(occupied)
			clear(preempted)
			flashing, pattern = false, 0
			l.runs = append(l.runs, run{e.Time, e.Time})
		}
		last = e.Time
		l.runs[len(l.runs)-1].to = last
		p, g := e.Param, open[e.Param]
		switch e.Code {
		case GreenBegins:
			if g != nil && g.yellow.IsZero() || flashing {
				break // said twice
			}
			keep(p)
			open[p] = &green{start: e.Time, run: part, pattern: pattern}
		case GapOut, MaxOut, ForceOff:
			why[p] = map[int]string{GapOut: "gap_out", MaxOut: "max_out", ForceOff: "force_off"}[e.Code]
		case GreenEnds, YellowBegins:
			if g != nil && g.yellow.IsZero() {
				g.yellow, g.why = e.Time, why[p]
			}
		case YellowEnds, RedClearBegins:
			if g != nil && !g.yellow.IsZero() && g.red.IsZero() {
				g.red = e.Time
			}
		case RedClearEnds:
			if g != nil && !g.red.IsZero() && g.clear.IsZero() {
				g.clear = e.Time
			}
		case WalkBegins:
			if g != nil && g.yellow.IsZero() {
				g.walk = true
			}
			if since, ok := called[p]; ok {
				l.walks[p] = append(l.walks[p], span{since, e.Time})
				delete(called, p)
			}
		case PedCall:
			if _, ok := called[p]; !ok {
				called[p] = e.Time
			}
		case DetectorOn:
			if _, ok := occupied[p]; !ok {
				occupied[p] = e.Time
				l.starts[p] = append(l.starts[p], e.Time)
			}
		case DetectorOff:
			if since, ok := occupied[p]; ok {
				l.on[p] = append(l.on[p], span{since, e.Time})
				delete(occupied, p)
			}
		case PreemptCallOn:
			if !preempted[p] {
				l.preempts = append(l.preempts, e.Time)
			}
			preempted[p] = true
		case PreemptCallOff:
			delete(preempted, p)
		case PatternChange:
			pattern = p
		case FlashChange:
			if on := p != flashNone; on != flashing {
				if flashing = on; on {
					stop() // the lights tell nothing until it ends
				}
			}
		}
	}
	for p := range open {
		keep(p)
	}
	for d, since := range occupied {
		l.on[d] = append(l.on[d], span{since, last})
	}
	return l
}

// share is how much of the time between from and to a detector was on.
func share(on []span, from, to time.Time) float64 {
	if !to.After(from) {
		return 0
	}
	i := sort.Search(len(on), func(i int) bool { return on[i].off.After(from) })
	var sum time.Duration
	for ; i < len(on) && on[i].on.Before(to); i++ {
		a, b := on[i].on, on[i].off
		if a.Before(from) {
			a = from
		}
		if b.After(to) {
			b = to
		}
		sum += b.Sub(a)
	}
	return float64(sum) / float64(to.Sub(from))
}

// covered tells whether the log runs without a hole between two times.
func (l *log) covered(from, to time.Time) bool {
	return slices.ContainsFunc(l.runs, func(r run) bool { return !from.Before(r.from) && !to.After(r.to) })
}

// failed tells whether vehicles were left waiting after a green, and
// whether that is known. One lane is enough.
func (l *log) failed(g green, lanes []Detector) (failed, known bool) {
	if len(lanes) == 0 || !l.covered(g.start, g.red.Add(redChecked)) {
		return false, false
	}
	for _, d := range lanes {
		on := l.on[d.Detector]
		if share(on, g.start, g.yellow) >= busy && share(on, g.red, g.red.Add(redChecked)) >= busy {
			return true, true
		}
	}
	return false, true
}

// Analyze works out the measures of a period, with the cycles and arrivals
// of one phase, or 0 for none. Events must be in order and should begin and
// end Lead outside the period.
func Analyze(events []Event, from, to time.Time, setup Setup, detail int) Report {
	l := read(events)
	r := Report{From: from, To: to, Phases: []Phase{}, Greens: []Green{}}
	ms := func(t time.Time) int64 { return t.Sub(from).Milliseconds() }
	in := func(t time.Time) bool { return !t.Before(from) && t.Before(to) }
	for _, x := range l.runs {
		a, b := x.from, x.to
		if a.Before(from) {
			a = from
		}
		if b.After(to) {
			b = to
		}
		if b.After(a) {
			r.Recorded += b.Sub(a).Seconds()
		}
	}
	for _, t := range l.preempts {
		if in(t) {
			r.Preempts++
		}
	}
	phases := []int{}
	for p := range l.greens {
		phases = append(phases, p)
	}
	slices.Sort(phases)
	for _, p := range phases {
		sum := Phase{Phase: p}
		lanes := setup.of(p, StopLine)
		for _, g := range l.greens[p] {
			if !in(g.start) {
				continue
			}
			end := g.red
			if !g.clear.IsZero() {
				end = g.clear
			}
			failed, known := l.failed(g, lanes)
			x := Green{Phase: p, Start: ms(g.start), Seconds: round1(g.yellow.Sub(g.start).Seconds()), Split: round1(end.Sub(g.start).Seconds()),
				Why: g.why, Walk: g.walk, Pattern: g.pattern, Failed: failed}
			r.Greens = append(r.Greens, x)
			sum.Greens++
			sum.GreenSeconds += x.Seconds
			switch g.why {
			case "gap_out":
				sum.GapOuts++
			case "max_out":
				sum.MaxOuts++
			case "force_off":
				sum.ForceOffs++
			}
			if known {
				sum.Checked++
			}
			if failed {
				sum.Failed++
			}
		}
		for _, w := range l.walks[p] {
			if in(w.off) {
				wait := w.off.Sub(w.on).Seconds()
				sum.Walks++
				sum.WalkWait += wait
				sum.LongestWait = max(sum.LongestWait, round1(wait))
			}
		}
		cycles := l.arrive(p, setup.of(p, Arrivals), &sum, in)
		if p == detail {
			r.detail(p, cycles, sum.Counted, ms)
		}
		if sum.Greens > 0 || sum.Cycles > 0 {
			sum.GreenSeconds, sum.WalkWait, sum.DelaySeconds = round1(sum.GreenSeconds), round1(sum.WalkWait), round1(sum.DelaySeconds)
			sum.CycleSeconds, sum.CycleGreen = round1(sum.CycleSeconds), round1(sum.CycleGreen)
			r.Phases = append(r.Phases, sum)
		}
	}
	sort.SliceStable(r.Greens, func(i, j int) bool { return r.Greens[i].Start < r.Greens[j].Start })
	return r
}

// served is a cycle with the vehicles that came in it.
type served struct {
	red, green, yellow, end time.Time
	arrivals                []time.Time
}

// arrive puts the arrivals of a phase into its cycles. A cycle belongs to
// the period that its green begins in.
func (l *log) arrive(p int, upstream []Detector, sum *Phase, in func(time.Time) bool) []served {
	var out []served
	greens := l.greens[p]
	for i := 1; i < len(greens); i++ {
		if a, b := greens[i-1], greens[i]; a.run == b.run && in(b.start) {
			out = append(out, served{red: a.red, green: b.start, yellow: b.yellow, end: b.red})
			sum.Cycles++
			sum.CycleSeconds += b.red.Sub(a.red).Seconds()
			sum.CycleGreen += b.yellow.Sub(b.start).Seconds()
		}
	}
	sum.Counted = len(upstream) > 0
	for _, d := range upstream {
		way := time.Duration(d.Seconds * float64(time.Second))
		for _, t := range l.starts[d.Detector] {
			t = t.Add(way)
			i := sort.Search(len(out), func(i int) bool { return out[i].end.After(t) })
			if i == len(out) || t.Before(out[i].red) {
				continue
			}
			c := &out[i]
			c.arrivals = append(c.arrivals, t)
			sum.Vehicles++
			switch {
			case t.Before(c.green):
				sum.OnRed++
				sum.DelaySeconds += c.green.Sub(t).Seconds()
			case t.Before(c.yellow):
				sum.OnGreen++
			default:
				sum.OnYellow++
			}
		}
	}
	return out
}

func (r *Report) detail(p int, cycles []served, counted bool, ms func(time.Time) int64) {
	r.Phase = p
	bins := map[int64]*Bin{}
	for _, c := range cycles {
		r.Cycles = append(r.Cycles, Cycle{ms(c.red), ms(c.green), ms(c.yellow), ms(c.end)})
		slices.SortFunc(c.arrivals, time.Time.Compare)
		for _, t := range c.arrivals {
			at := ms(t)
			r.Arrivals = append(r.Arrivals, at)
			start := t.Truncate(BinLength)
			b := bins[ms(start)]
			if b == nil {
				b = &Bin{Start: ms(start)}
				bins[b.Start] = b
			}
			switch {
			case t.Before(c.green):
				b.Red++
			case t.Before(c.yellow):
				b.Green++
			default:
				b.Yellow++
			}
		}
	}
	if !counted {
		return
	}
	for _, b := range bins {
		r.Bins = append(r.Bins, *b)
	}
	slices.SortFunc(r.Bins, func(a, b Bin) int { return int(a.Start - b.Start) })
}
