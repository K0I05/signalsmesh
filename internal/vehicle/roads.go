package vehicle

import (
	"cmp"
	"math"
	"slices"
	"time"
)

const (
	near = 30.0 // metres from the middle of the road: lanes, and what the receiver is off
	// askew is how far the heading may be from the direction of the road, in
	// degrees. A crossing road is off by more.
	askew = 40.0
	// PassGap is how long a vehicle may be away from a road, or silent, and
	// still be on the same pass.
	PassGap = 5 * time.Minute
	// A pass has at least this much of a road, or a fifth of a shorter one.
	// Who only crosses it, or turns off, did not pass over it.
	minPass   = 100.0
	joinedBy  = 60.0  // metres between the ends of roads that go on into each other
	cellSize  = 0.005 // degrees, of the grid that roads are found by
	maxCells  = 20000 // for one road
	headingAt = 3.0   // km/h; a slower vehicle's heading means nothing
)

// Road is a stretch of road.
type Road struct {
	ID     string
	Path   [][2]float64 // latitude, longitude
	OneWay bool         // only in the direction of Path
	upTo   []float64    // metres from the start to each corner
}

// Length is how long it is, in metres.
func (r *Road) Length() float64 {
	if r.upTo == nil {
		r.upTo = make([]float64, len(r.Path))
		for i := 1; i < len(r.Path); i++ {
			x, y := flat(r.Path[i-1][0], r.Path[i-1][1], r.Path[i][0], r.Path[i][1])
			r.upTo[i] = r.upTo[i-1] + math.Hypot(x, y)
		}
	}
	return r.upTo[len(r.upTo)-1]
}

type cell [2]int

type piece struct {
	road *Road
	i    int // from corner i to the next one
}

// Net finds roads by place.
type Net struct {
	Roads []*Road
	cells map[cell][]piece
}

func cellOf(lat, lon float64) cell {
	return cell{int(math.Floor(lat / cellSize)), int(math.Floor(lon / cellSize))}
}

// NewNet makes a net of roads. Those without a length are left out.
func NewNet(roads []*Road) *Net {
	n := &Net{cells: map[cell][]piece{}}
	for _, r := range roads {
		if len(r.Path) < 2 || r.Length() < 1 {
			continue
		}
		n.Roads = append(n.Roads, r)
		cells := 0
		for i := range len(r.Path) - 1 {
			a, b := r.Path[i], r.Path[i+1]
			// Room for what is near it, wider in the north where degrees are narrow.
			dLat := near / perDegree
			dLon := dLat / max(0.05, math.Cos(max(math.Abs(a[0]), math.Abs(b[0]))*math.Pi/180))
			lo, hi := cellOf(min(a[0], b[0])-dLat, min(a[1], b[1])-dLon), cellOf(max(a[0], b[0])+dLat, max(a[1], b[1])+dLon)
			for y := lo[0]; y <= hi[0] && cells < maxCells; y++ {
				for x := lo[1]; x <= hi[1] && cells < maxCells; x++ {
					n.cells[cell{y, x}] = append(n.cells[cell{y, x}], piece{r, i})
					cells++
				}
			}
		}
	}
	return n
}

// spot is a place on a road.
type spot struct {
	road *Road
	back bool    // it goes against the direction of the path
	at   float64 // metres from the start of the path
	off  float64 // metres beside it
}

// done is how far along it is in the direction it goes.
func (s spot) done() float64 {
	if s.back {
		return s.road.Length() - s.at
	}
	return s.at
}

// spots returns the roads at a place that go the way of heading, the nearest
// first, each once per direction at most.
func (n *Net) spots(lat, lon, heading float64) []spot {
	best := map[*Road]spot{}
	for _, p := range n.cells[cellOf(lat, lon)] {
		a, b := p.road.Path[p.i], p.road.Path[p.i+1]
		ax, ay := flat(lat, lon, a[0], a[1])
		bx, by := flat(lat, lon, b[0], b[1])
		dx, dy := bx-ax, by-ay
		l := math.Hypot(dx, dy)
		if l == 0 {
			continue
		}
		t := max(0, min(1, -(ax*dx+ay*dy)/(l*l)))
		off := math.Hypot(ax+t*dx, ay+t*dy)
		if off > near {
			continue
		}
		way := math.Atan2(dx, dy) * 180 / math.Pi
		s := spot{road: p.road, at: p.road.upTo[p.i] + t*(p.road.upTo[p.i+1]-p.road.upTo[p.i]), off: off}
		if turn := between(way, heading); turn > askew {
			if p.road.OneWay || turn < 180-askew {
				continue
			}
			s.back = true
		}
		if old, ok := best[p.road]; !ok || off < old.off {
			best[p.road] = s
		}
	}
	out := make([]spot, 0, len(best))
	for _, s := range best {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b spot) int { return cmp.Or(cmp.Compare(a.off, b.off), cmp.Compare(a.road.ID, b.road.ID)) })
	return out
}

// between is the angle between two directions, 0 to 180 degrees.
func between(a, b float64) float64 {
	d := math.Mod(math.Abs(a-b), 360)
	return min(d, 360-d)
}

// Range is a part of a road, in metres from the start of its path.
type Range [2]float64

// Pass is one drive over a road, or over a part of it.
type Pass struct {
	Road    string    `json:"road"`
	Back    bool      `json:"back"` // against the direction of the path
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Metres  float64   `json:"metres"`
	Plowed  []Range   `json:"plowed"`
	Treated []Range   `json:"treated"`
	Kg      *float64  `json:"kg,omitempty"` // nil: the spreader does not say how much
	Litres  *float64  `json:"litres,omitempty"`
	// Material is what was spread on most of it.
	Material string `json:"material,omitempty"`

	road      *Road
	materials map[string]float64 // metres
}

// Passes returns the passes over roads of the net.
func (n *Net) Passes(fixes []Fix) []Pass {
	open := map[*Road]*Pass{}
	var all []*Pass
	// cover adds a part of a road, driven between two fixes.
	cover := func(from spot, to float64, start, end time.Time, w Work) {
		p := open[from.road]
		if p == nil || p.Back != from.back || start.Sub(p.End) > PassGap {
			p = &Pass{Road: from.road.ID, Back: from.back, Start: start, road: from.road, materials: map[string]float64{}}
			open[from.road] = p
			all = append(all, p)
		}
		p.End = end
		m := math.Abs(to - from.at)
		p.Metres += m
		part := Range{min(from.at, to), max(from.at, to)}
		if w.Plow {
			p.Plowed = join(append(p.Plowed, part))
		}
		if w.Spread {
			p.Treated = join(append(p.Treated, part))
			p.materials[w.Material] += m
			sum := func(to **float64, rate *float64) {
				if rate != nil && *rate >= 0 {
					if *to == nil {
						*to = new(float64)
					}
					**to += m / 1000 * *rate
				}
			}
			sum(&p.Kg, w.Rate)
			sum(&p.Litres, w.Liquid)
		}
	}
	var here spot // where the fix before was, road nil if on none
	for i, f := range fixes {
		var was spot
		var step float64
		if i > 0 {
			if f.Time.Sub(fixes[i-1].Time) <= PassGap {
				was = here
			}
			step = metres(fixes[i-1], f)
		}
		here = spot{}
		if heading, ok := way(fixes, i); ok {
			found := n.spots(f.Lat, f.Lon, heading)
			// Beside another road, it goes on where it was.
			if j := slices.IndexFunc(found, func(s spot) bool { return s.road == was.road && s.back == was.back }); j >= 0 {
				here = found[j]
			} else if len(found) > 0 {
				here = found[0]
			}
		} else if was.road != nil && step < near {
			here = was // it stands on it
		}
		if here.road == nil || was.road == nil {
			continue
		}
		start, w := fixes[i-1].Time, fixes[i-1].Work
		fits := func(m float64) bool { return m > 0 && m <= 1.5*step+near }
		if here.road == was.road && here.back == was.back {
			if fits(here.done() - was.done()) {
				cover(was, here.at, start, f.Time, w)
			} else if here.done() < was.done() {
				here = was // the receiver was a little off
			}
			continue
		}
		// From one road into the next: the rest of the one and the first of the
		// other are between two fixes.
		rest, first := was.road.Length()-was.done(), here.done()
		if here.road != was.road && fits(rest+first) && leads(was, here) {
			mid := start.Add(time.Duration(float64(f.Time.Sub(start)) * rest / (rest + first)))
			endOf, startOf := was.road.Length(), 0.0
			if was.back {
				endOf = 0
			}
			if here.back {
				startOf = here.road.Length()
			}
			cover(was, endOf, start, mid, w)
			cover(spot{road: here.road, back: here.back, at: startOf}, here.at, mid, f.Time, w)
		}
	}
	out := []Pass{}
	for _, p := range all {
		if p.Metres < min(minPass, p.road.Length()/5) {
			continue
		}
		most := 0.0
		for name, m := range p.materials {
			if m > most || m == most && name < p.Material {
				most, p.Material = m, name
			}
		}
		p.Metres = math.Round(p.Metres)
		for _, v := range []*float64{p.Kg, p.Litres} {
			if v != nil {
				*v = tidy(*v)
			}
		}
		out = append(out, *p)
	}
	return out
}

// leads reports whether one road goes on into another.
func leads(a, b spot) bool {
	end, start := a.road.Path[len(a.road.Path)-1], b.road.Path[0]
	if a.back {
		end = a.road.Path[0]
	}
	if b.back {
		start = b.road.Path[len(b.road.Path)-1]
	}
	x, y := flat(end[0], end[1], start[0], start[1])
	return math.Hypot(x, y) <= joinedBy
}

// way is where the vehicle goes at fix i, if it moves.
func way(fixes []Fix, i int) (float64, bool) {
	f := fixes[i]
	if f.Heading != nil && (f.Speed == nil || *f.Speed > headingAt) {
		return *f.Heading, true
	}
	if f.Speed != nil && *f.Speed <= headingAt {
		return 0, false
	}
	// From where it came, or for the first one where it goes.
	a, b := max(0, i-1), i
	if i == 0 && len(fixes) > 1 {
		b = 1
	}
	x, y := flat(fixes[a].Lat, fixes[a].Lon, fixes[b].Lat, fixes[b].Lon)
	if math.Hypot(x, y) < 10 || fixes[b].Time.Sub(fixes[a].Time) > PassGap {
		return 0, false
	}
	return math.Atan2(x, y) * 180 / math.Pi, true
}

// join sorts ranges and joins those that touch.
func join(rs []Range) []Range {
	slices.SortFunc(rs, func(a, b Range) int { return cmp.Compare(a[0], b[0]) })
	out := rs[:0]
	for _, r := range rs {
		if n := len(out); n > 0 && r[0] <= out[n-1][1]+1 {
			out[n-1][1] = max(out[n-1][1], r[1])
			continue
		}
		out = append(out, r)
	}
	return out
}

func total(rs []Range) float64 {
	m := 0.0
	for _, r := range rs {
		m += r[1] - r[0]
	}
	return m
}

// WholeFrom is how much of a road makes all of it. Fixes seldom fall on its
// ends.
const WholeFrom = 0.8

// Since returns since when all of a road, in one direction, has been done:
// the time by which passes, the newest first, make up the whole. It is zero
// if they do not, and share is how much they make up.
func Since(length float64, passes []Pass, part func(Pass) []Range) (at time.Time, share float64) {
	var all []Range
	for _, p := range passes {
		rs := part(p)
		if len(rs) == 0 {
			continue
		}
		all = join(append(all, rs...))
		if share = min(1, total(all)/length); share >= WholeFrom {
			return p.End, share
		}
	}
	return time.Time{}, share
}
