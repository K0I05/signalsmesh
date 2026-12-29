package edge

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"
)

// Measure is how the number in a register becomes a measurement. Points of
// PLCs, Modbus, DNP3, OPC UA and BACnet all take it.
type Measure struct {
	// Signal turns the count of an analog input into units, instead of scale
	// and offset.
	Signal *Signal `json:"signal"`
	// Cutoff makes smaller values 0: a flow meter never quite rests.
	Cutoff float64 `json:"cutoff"`
	// Lookup looks the value up, between the two nearest lines: the volume in
	// a tank for a level, for example. Below and above it, the ends count.
	Lookup [][2]float64 `json:"lookup"`
	// Total adds the value up over time, in a stream of its own.
	Total *Total `json:"total"`
}

// Signal is an analog signal such as 4-20 mA.
type Signal struct {
	Type string `json:"type"` // 4-20mA (default), 1-5V, 2-10V, 0-20mA, 0-10V or 0-5V
	// Raw is what the register holds at both ends of the signal. Without it,
	// the register holds the signal itself, in mA or V.
	Raw []float64 `json:"raw"`
	// Range is what those ends mean, in the units of the stream.
	Range []float64 `json:"range"`
	// Root takes the square root first, for a flow measured by the pressure
	// drop, if the transmitter does not.
	Root bool `json:"root"`
	// FaultBelow and FaultAbove are the mA or V from which on the signal is a
	// fault and no measurement.
	FaultBelow *float64 `json:"faultBelow"`
	FaultAbove *float64 `json:"faultAbove"`
}

// Total adds up a flow or a power.
type Total struct {
	Stream string `json:"stream"`
	Per    string `json:"per"` // of the rate: s, min or h
}

// The ends of the signals. Those that don't start at 0 show a broken wire.
var signalEnds = map[string][2]float64{"4-20mA": {4, 20}, "1-5V": {1, 5}, "2-10V": {2, 10}, "0-20mA": {0, 20}, "0-10V": {0, 10}, "0-5V": {0, 5}}

var totalSeconds = map[string]float64{"s": 1, "min": 60, "h": 3600}

// What the stream with .fault says.
const (
	signalFine = 0.0
	signalLow  = 1.0
	signalHigh = 2.0
)

func faultStream(stream string) string { return stream + ".fault" }

func finite(vs ...float64) bool {
	return !slices.ContainsFunc(vs, func(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) })
}

// check checks the settings of a point and fills in what was left out. scaled
// says whether the point has a scale or offset too.
func (m *Measure) check(stream string, streams map[string]bool, scaled, writable bool) error {
	if writable && (m.Signal != nil || m.Cutoff != 0 || m.Lookup != nil || m.Total != nil) {
		return errors.New("signal, cutoff, lookup and total are for points that are only read")
	}
	if m.Cutoff < 0 {
		return errors.New("cutoff can't be negative")
	}
	if m.Lookup != nil && len(m.Lookup) < 2 {
		return errors.New("lookup needs at least 2 lines")
	}
	for i, l := range m.Lookup {
		if i > 0 && l[0] <= m.Lookup[i-1][0] {
			return errors.New("the first numbers of lookup must rise from line to line")
		}
	}
	if s := m.Signal; s != nil {
		if scaled {
			return errors.New("give signal, or scale and offset, not both")
		}
		if err := s.check(); err != nil {
			return err
		}
		if s.FaultBelow != nil || s.FaultAbove != nil {
			if !uniqueStream(streams, faultStream(stream)) {
				return fmt.Errorf("the stream %s is needed for faults of the signal", faultStream(stream))
			}
		}
	}
	if t := m.Total; t != nil {
		if totalSeconds[t.Per] == 0 {
			return errors.New("total needs per: s, min or h, as in the unit of the rate")
		}
		if !uniqueStream(streams, t.Stream) {
			return errors.New("total needs a unique, valid stream name")
		}
	}
	return nil
}

func (s *Signal) check() error {
	if s.Type == "" {
		s.Type = "4-20mA"
	}
	ends, ok := signalEnds[s.Type]
	if !ok {
		return fmt.Errorf("unknown signal %q: use 4-20mA, 1-5V, 2-10V, 0-20mA, 0-10V or 0-5V", s.Type)
	}
	if s.Raw == nil {
		s.Raw = []float64{ends[0], ends[1]}
	}
	if len(s.Raw) != 2 || s.Raw[0] == s.Raw[1] {
		return errors.New("raw needs the two numbers in the register at the ends of the signal, such as [0, 27648]")
	}
	if len(s.Range) != 2 || s.Range[0] == s.Range[1] {
		return errors.New("range needs the two values at the ends of the signal, such as [0, 10]")
	}
	if ends[0] > 0 {
		// NAMUR NE 43: 3.6 mA and less, or 21 mA and more, say that the
		// transmitter failed. The same share of the span for volts.
		at := func(mA float64) *float64 {
			v := ends[0] + (mA-4)/16*(ends[1]-ends[0])
			return &v
		}
		if s.FaultBelow == nil {
			s.FaultBelow = at(3.6)
		}
		if s.FaultAbove == nil {
			s.FaultAbove = at(21)
		}
	}
	if s.FaultBelow != nil && *s.FaultBelow > ends[0] || s.FaultAbove != nil && *s.FaultAbove < ends[1] {
		return errors.New("faultBelow and faultAbove must be outside the signal")
	}
	return nil
}

// value turns what the register holds into units, or says what is wrong.
func (s *Signal) value(raw float64) (float64, float64) {
	ends := signalEnds[s.Type]
	f := (raw - s.Raw[0]) / (s.Raw[1] - s.Raw[0])
	at := ends[0] + f*(ends[1]-ends[0]) // in mA or V
	const hair = 1e-9                   // so that exactly 3.6 mA is a fault in spite of rounding
	if s.FaultBelow != nil && at <= *s.FaultBelow+hair {
		return 0, signalLow
	}
	if s.FaultAbove != nil && at >= *s.FaultAbove-hair {
		return 0, signalHigh
	}
	if s.Root {
		f = math.Sqrt(max(f, 0))
	}
	return s.Range[0] + f*(s.Range[1]-s.Range[0]), signalFine
}

// put notes what a register holds as a measurement. With a signal that is a
// fault there is none, only the fault.
func (m *Measure) put(values map[string]any, stream string, raw any, scale, offset float64) {
	v, ok := raw.(float64)
	if !ok {
		values[stream] = raw
		return
	}
	if m.Signal == nil {
		v = v*scale + offset
	} else {
		var fault float64
		v, fault = m.Signal.value(v)
		if m.Signal.FaultBelow != nil || m.Signal.FaultAbove != nil {
			values[faultStream(stream)] = fault
		}
		if fault != signalFine {
			return
		}
	}
	if math.Abs(v) < m.Cutoff {
		v = 0
	}
	if m.Lookup != nil {
		v = lookUp(m.Lookup, v)
	}
	values[stream] = v
}

func lookUp(table [][2]float64, x float64) float64 {
	i := sort.Search(len(table), func(i int) bool { return table[i][0] >= x })
	if i == 0 {
		return table[0][1]
	}
	if i == len(table) {
		return table[i-1][1]
	}
	a, b := table[i-1], table[i]
	return a[1] + (x-a[0])/(b[0]-a[0])*(b[1]-a[1])
}

// ---- totals ----

// totaller is a Source some of whose values are added up.
type totaller interface{ totals() map[string]*Total }

// counter adds up one value. It is kept on disk, so that a restart of the
// edge node goes on from there.
type counter struct {
	Sum  float64   `json:"sum"`
	Rate float64   `json:"rate"`
	At   time.Time `json:"at"`
}

// counters are the totals of one source.
type counters struct {
	path string
	each map[string]*counter // by the stream of the total
}

func totalsPath(dir, source string) string {
	return filepath.Join(dir, "totals", filepath.Base(QueueDir(dir, source))+".json")
}

func openCounters(dir, source string) (*counters, error) {
	c := &counters{path: totalsPath(dir, source), each: map[string]*counter{}}
	b, err := os.ReadFile(c.path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &c.each)
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the totals of %s, and starting again from 0 would be wrong: %w", source, err)
	}
	return c, nil
}

// add counts a reading. Between two readings the rate is taken to change
// evenly. A time without readings of more than longest is left out, because
// nobody knows what flowed then.
func (c *counters) add(at time.Time, values map[string]any, totals map[string]*Total, longest time.Duration) error {
	changed := false
	for from, t := range totals {
		rate, ok := values[from].(float64)
		if !ok || !finite(rate) {
			continue
		}
		n := c.each[t.Stream]
		if n == nil {
			n = &counter{}
			c.each[t.Stream] = n
		}
		if gap := at.Sub(n.At); !n.At.IsZero() && gap > 0 && gap <= longest {
			n.Sum += (n.Rate + rate) / 2 * gap.Seconds() / totalSeconds[t.Per]
		}
		n.Rate, n.At = rate, at
		values[t.Stream] = n.Sum
		changed = true
	}
	if !changed {
		return nil
	}
	b, err := json.Marshal(c.each)
	if err != nil {
		return err
	}
	return saveFile(c.path, b)
}

// totalsOf collects the totals of a source's points, by the stream of the
// rate.
func totalsOf[P any](points []P, get func(*P) (string, *Total)) map[string]*Total {
	out := map[string]*Total{}
	for i := range points {
		if stream, t := get(&points[i]); t != nil {
			out[stream] = t
		}
	}
	return out
}
