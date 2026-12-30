package building

import "math"

const (
	// Mild is the temperature outside at which a building needs neither heat
	// nor cooling: 18 °C, as Environment Canada counts degree days.
	Mild = 18.0
	// Recent is how many days are compared with those before.
	Recent = 28
	// learned is from how many days on it says what is usual.
	learned = 40
	// Whole is from how many hours with readings on a day counts.
	Whole = 20.0
)

// Energy is what a building used of one fuel, in kWh.
type Energy struct {
	Used float64 `json:"used"`
	Off  float64 `json:"off"` // of that, while it was closed
}

// DayUse is what a building used on a day.
type DayUse struct {
	Day     string             `json:"day"`
	Open    bool               `json:"open"`
	Known   float64            `json:"known"` // hours for which every meter has readings
	Fuels   map[string]Energy  `json:"fuels"`
	Lost    map[string]float64 `json:"lost,omitempty"`    // by equipment that ran while closed, kWh
	Outside *float64           `json:"outside,omitempty"` // °C on average
	Usual   *float64           `json:"usual,omitempty"`   // what is usual on such a day, kWh
}

// Total is what it used of all fuels.
func (d DayUse) Total() (sum float64) {
	for _, e := range d.Fuels {
		sum += e.Used
	}
	return sum
}

func (d DayUse) whole() bool { return d.Known >= Whole && len(d.Fuels) > 0 }

// Baseline is what a building usually uses on a day, by the weather and
// whether it is open, learned from its own days.
type Baseline struct {
	Closed float64 `json:"closed"` // kWh on a mild day when it is closed
	Open   float64 `json:"open"`   // more when it is open
	Heat   float64 `json:"heat"`   // more for each degree below Mild
	Cool   float64 `json:"cool"`   // and above
	Fit    float64 `json:"fit"`    // the share of the differences between days that it explains
	Days   int     `json:"days"`   // it is learned from
	Spread float64 `json:"spread"` // how far off it is on a usual day, kWh
}

func (b Baseline) of(d DayUse) float64 {
	v := b.Closed
	if d.Open {
		v += b.Open
	}
	if d.Outside != nil {
		v += b.Heat*max(0, Mild-*d.Outside) + b.Cool*max(0, *d.Outside-Mild)
	}
	return max(v, 0)
}

// Change is how the last weeks compare with what is usual.
type Change struct {
	Days  int     `json:"days"`
	Used  float64 `json:"used"`  // kWh
	Usual float64 `json:"usual"` // in the same weather
	// Clear is set when that is more than days differ by chance.
	Clear bool `json:"clear"`
}

// Learn works out what is usual from the days before the last weeks, says so
// for each day, and compares. days are in order; the last weeks begin with
// the day recent. Without enough days, or the temperature outside, it says
// nothing.
func Learn(days []DayUse, recent string) (*Baseline, *Change) {
	ok := func(d DayUse) bool { return d.whole() && d.Outside != nil }
	var x [][]float64
	var y []float64
	open, closed, warm := 0, 0, 0
	for _, d := range days {
		if d.Day >= recent || !ok(d) {
			continue
		}
		if d.Open {
			open++
		} else {
			closed++
		}
		if *d.Outside > Mild+2 {
			warm++
		}
	}
	if open+closed < learned {
		return nil, nil
	}
	// What it has not seen it cannot learn.
	splits, cools := open >= 5 && closed >= 5, warm >= 10
	for _, d := range days {
		if d.Day >= recent || !ok(d) {
			continue
		}
		row := []float64{1, max(0, Mild-*d.Outside)}
		if splits {
			v := 0.0
			if d.Open {
				v = 1
			}
			row = append(row, v)
		}
		if cools {
			row = append(row, max(0, *d.Outside-Mild))
		}
		x, y = append(x, row), append(y, d.Total())
	}
	c := squares(x, y)
	if c == nil {
		return nil, nil
	}
	b := &Baseline{Closed: c[0], Heat: c[1], Days: len(y)}
	at := 2
	if splits {
		b.Open, at = c[at], at+1
	}
	if cools {
		b.Cool = c[at]
	}
	mean := 0.0
	for _, v := range y {
		mean += v / float64(len(y))
	}
	var off, all float64
	for i, v := range y {
		e := v
		for j := range c {
			e -= c[j] * x[i][j]
		}
		off, all = off+e*e, all+(v-mean)*(v-mean)
	}
	if all > 0 {
		b.Fit = max(0, round(1-off/all, 3))
	}
	b.Spread = math.Sqrt(off / float64(max(1, len(y)-len(c))))
	ch := &Change{}
	for i := range days {
		d := &days[i]
		if d.Outside == nil {
			continue
		}
		v := round(b.of(*d), 1)
		d.Usual = &v
		if d.Day >= recent && ok(*d) {
			ch.Days, ch.Used, ch.Usual = ch.Days+1, ch.Used+d.Total(), ch.Usual+v
		}
	}
	if ch.Days < 7 {
		return b, nil
	}
	n := float64(ch.Days)
	diff := math.Abs(ch.Used - ch.Usual)
	// Days that follow each other are alike, so it asks for three times what
	// chance alone would give.
	ch.Clear = diff > 0.05*ch.Usual && diff > 3*b.Spread*math.Sqrt(n+n*n/float64(b.Days))
	return b, ch
}

// squares finds the factors with the least squares of errors, or nil.
func squares(x [][]float64, y []float64) []float64 {
	n := len(x[0])
	m := make([][]float64, n)
	for i := range m {
		m[i] = make([]float64, n+1)
		for k := range x {
			for j := range n {
				m[i][j] += x[k][i] * x[k][j]
			}
			m[i][n] += x[k][i] * y[k]
		}
	}
	for i := range n {
		best := i
		for r := i + 1; r < n; r++ {
			if math.Abs(m[r][i]) > math.Abs(m[best][i]) {
				best = r
			}
		}
		m[i], m[best] = m[best], m[i]
		if math.Abs(m[i][i]) < 1e-9 {
			return nil
		}
		for r := range n {
			if r == i {
				continue
			}
			f := m[r][i] / m[i][i]
			for c := i; c <= n; c++ {
				m[r][c] -= f * m[i][c]
			}
		}
	}
	out := make([]float64, n)
	for i := range out {
		out[i] = m[i][n] / m[i][i]
	}
	return out
}

// Sum is what a building used over some days.
type Sum struct {
	Days    int      `json:"days"` // with readings of all meters
	Used    float64  `json:"used"` // kWh
	Off     float64  `json:"off"`  // of that while closed
	Lost    float64  `json:"lost"` // by equipment that ran while closed
	Cost    *float64 `json:"cost,omitempty"`
	OffCost *float64 `json:"offCost,omitempty"`
	LostFor *float64 `json:"lostCost,omitempty"`
	Carbon  *float64 `json:"carbon,omitempty"`  // kg CO₂e
	PerArea *float64 `json:"perArea,omitempty"` // kWh/m² a day
}

// Sum adds up days from one to another, both included. A cost or carbon that
// is not known for a fuel in use is not known for the building.
func (s Setup) Sum(days []DayUse, from, to string) Sum {
	var out Sum
	var cost, off, lost, carbon float64
	known, lostKnown, clean := true, true, true
	for _, d := range days {
		if d.Day < from || d.Day > to {
			continue
		}
		for id, v := range d.Lost {
			out.Lost += v
			if r := s.Rate(id); r.Cost != nil {
				lost += v * *r.Cost
			} else {
				lostKnown = false
			}
		}
		if !d.whole() {
			continue
		}
		out.Days++
		for id, e := range d.Fuels {
			out.Used, out.Off = out.Used+e.Used, out.Off+e.Off
			r := s.Rate(id)
			if r.Cost != nil {
				cost, off = cost+e.Used**r.Cost, off+e.Off**r.Cost
			} else if e.Used > 0 {
				known = false
			}
			if r.Carbon != nil {
				carbon += e.Used * *r.Carbon
			} else if e.Used > 0 {
				clean = false
			}
		}
	}
	if out.Lost > 0 && lostKnown {
		out.LostFor = &lost
	}
	if out.Days == 0 {
		return out
	}
	if known {
		out.Cost, out.OffCost = &cost, &off
	}
	if clean {
		out.Carbon = &carbon
	}
	if s.Area > 0 {
		v := out.Used / s.Area / float64(out.Days)
		out.PerArea = &v
	}
	return out
}
