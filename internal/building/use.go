package building

import (
	"math"
	"slices"
	"sort"
	"time"
)

const (
	// Hold is how long a reading counts when no other follows.
	Hold = time.Hour
	// near is how close to the temperature kept while closed it may be heated
	// or cooled, °C.
	near = 1.0
	// pause is how long equipment may stand still within one episode, as
	// boilers and compressors come and go.
	pause = 2 * time.Hour
	// least is how long an episode must be, in hours.
	least = 0.25
)

// Sample is a reading.
type Sample struct {
	At time.Time
	V  float64
}

// Use is what a piece of equipment or a meter did in one hour. Off is what
// falls into the time when the building is closed.
type Use struct {
	Hour    time.Time
	Known   float64 // hours with readings
	Ran     float64 // hours
	Off     float64 // of those
	Used    float64 // kWh
	UsedOff float64
}

type hours map[time.Time]*Use

func (h hours) at(t time.Time) *Use {
	t = t.UTC().Truncate(time.Hour)
	u := h[t]
	if u == nil {
		u = &Use{Hour: t}
		h[t] = u
	}
	return u
}

func (h hours) list() []Use {
	out := make([]Use, 0, len(h))
	for _, u := range h {
		out = append(out, *u)
	}
	slices.SortFunc(out, func(a, b Use) int { return a.Hour.Compare(b.Hour) })
	return out
}

// value is the reading that holds at a time, if there is one.
func value(list []Sample, t time.Time) (float64, bool) {
	i := sort.Search(len(list), func(i int) bool { return list[i].At.After(t) }) - 1
	if i < 0 || t.Sub(list[i].At) >= Hold {
		return 0, false
	}
	return list[i].V, true
}

// cuts returns the times between two at which something may change, with both.
func cuts(from, to time.Time, spans []Span, lists ...[]Sample) []time.Time {
	out := []time.Time{from, to}
	add := func(t time.Time) {
		if t.After(from) && t.Before(to) {
			out = append(out, t)
		}
	}
	for t := from.UTC().Truncate(time.Hour); t.Before(to); t = t.Add(time.Hour) {
		add(t)
	}
	for _, s := range spans {
		add(s.Start)
		add(s.End)
	}
	for _, l := range lists {
		for i, x := range l {
			add(x.At)
			if i+1 == len(l) || l[i+1].At.Sub(x.At) > Hold {
				add(x.At.Add(Hold))
			}
		}
	}
	slices.SortFunc(out, time.Time.Compare)
	return slices.CompactFunc(out, time.Time.Equal)
}

// Runs works out what a piece of equipment did between two times. The lists
// are in order and may begin earlier: whether it runs, its power and the
// temperature of the room.
func (s Setup) Runs(x Item, run, power, room []Sample, from, to time.Time) []Use {
	h := hours{}
	used := s.Used(from, to)
	at := cuts(from, to, used, run, power, room)
	for i := 1; i < len(at); i++ {
		t, long := at[i-1], at[i].Sub(at[i-1]).Hours()
		v, ok := value(run, t)
		if !ok {
			continue
		}
		u := h.at(t)
		u.Known += long
		if v <= x.Over {
			continue
		}
		u.Ran += long
		kw := x.Rating
		if x.Power != "" {
			if p, ok := value(power, t); ok && p >= 0 {
				if kw = p; x.Unit == "W" {
					kw /= 1000
				}
			}
		}
		u.Used += kw * long
		if in(used, t) || s.needed(x, room, t) {
			continue
		}
		u.Off += long
		u.UsedOff += kw * long
	}
	return h.list()
}

// needed reports whether equipment that runs while the building is closed
// keeps the room from getting too cold or too warm. Without a reading of the
// room it is given the benefit of the doubt.
func (s Setup) needed(x Item, room []Sample, t time.Time) bool {
	limit := s.HeatTo
	if x.Kind == Cooling {
		limit = s.CoolTo
	}
	if x.Kind != Heating && x.Kind != Cooling || limit == nil {
		return false
	}
	v, ok := value(room, t)
	if !ok {
		return true
	}
	if x.Kind == Heating {
		return v <= *limit+near
	}
	return v >= *limit-near
}

// Counts works out what a meter counted between two times.
func (s Setup) Counts(m Meter, list []Sample, from, to time.Time) []Use {
	h := hours{}
	used := s.Used(from, to)
	f, _ := fuel(m.Fuel)
	add := func(a, b time.Time, kw float64) {
		if a.Before(from) {
			a = from
		}
		if b.After(to) {
			b = to
		}
		if !b.After(a) {
			return
		}
		at := cuts(a, b, used)
		for i := 1; i < len(at); i++ {
			long := at[i].Sub(at[i-1]).Hours()
			u := h.at(at[i-1])
			u.Known += long
			u.Used += kw * long
			if !in(used, at[i-1]) {
				u.UsedOff += kw * long
			}
		}
	}
	if m.Now {
		kw := 1.0
		if m.Unit == "W" {
			kw = 0.001
		}
		for i, x := range list {
			end := x.At.Add(Hold)
			if i+1 < len(list) && list[i+1].At.Before(end) {
				end = list[i+1].At
			}
			add(x.At, end, max(x.V, 0)*kw)
		}
		return h.list()
	}
	unit, _ := f.unit(m.Unit)
	for i := 1; i < len(list); i++ {
		a, b := list[i-1], list[i]
		if b.V < a.V || !b.At.After(a.At) {
			continue // the counter began again
		}
		add(a.At, b.At, (b.V-a.V)*unit.KWh/b.At.Sub(a.At).Hours())
	}
	return h.list()
}

// Episode is a time in which equipment ran although the building was closed.
type Episode struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Hours float64   `json:"hours"` // that it ran
	KWh   float64   `json:"kwh"`
}

// Episodes puts hours in which equipment ran while closed together. used are
// the times when it may run, which end an episode.
func Episodes(list []Use, used []Span) []Episode {
	var out []Episode
	for _, u := range list {
		if u.Off < 1.0/120 {
			continue
		}
		long := time.Duration(u.Off * float64(time.Hour))
		end := u.Hour.Add(time.Hour)
		n := len(out)
		open := n > 0 && slices.ContainsFunc(used, func(s Span) bool {
			return s.Start.Before(end) && s.End.After(out[n-1].End) && s.End.Before(end.Add(time.Second))
		})
		if n == 0 || u.Hour.Sub(out[n-1].End) > pause || open {
			out = append(out, Episode{Start: end.Add(-long).Round(time.Minute), End: end, Hours: u.Off, KWh: u.UsedOff})
			n++
		} else {
			out[n-1].End = end
			out[n-1].Hours += u.Off
			out[n-1].KWh += u.UsedOff
		}
		if u.Off < 0.995 { // its end is within the hour
			if t := u.Hour.Add(long).Round(time.Minute); t.After(out[n-1].Start) {
				out[n-1].End = t
			}
		}
	}
	return slices.DeleteFunc(out, func(e Episode) bool { return e.Hours < least })
}

// Cell is what equipment does in one hour of the week, as a share of it.
type Cell struct {
	Ran float64 `json:"ran"`
	Off float64 `json:"off"`
}

// Week returns the usual week of a piece of equipment, Monday first. An hour
// without readings is nil.
func (s Setup) Week(list []Use) [7][24]*Cell {
	var sum [7][24]Use
	zone := s.Zone()
	for _, u := range list {
		t := u.Hour.In(zone)
		x := &sum[weekday(t)-1][t.Hour()]
		x.Known += u.Known
		x.Ran += u.Ran
		x.Off += u.Off
	}
	var out [7][24]*Cell
	for d := range sum {
		for h, x := range sum[d] {
			if x.Known > 0.1 {
				out[d][h] = &Cell{round(x.Ran/x.Known, 2), round(x.Off/x.Known, 2)}
			}
		}
	}
	return out
}

func round(v float64, places int) float64 {
	p := math.Pow10(places)
	return math.Round(v*p) / p
}

// Findings about when equipment runs.
const (
	Always   = "always"   // it hardly ever stops
	Closed   = "closed"   // on days when the building is closed every week
	OnFree   = "holidays" // on holidays and exceptions
	TooEarly = "early"
	TooLate  = "late"
)

// Finding is what looks wrong in the schedule of a piece of equipment.
type Finding struct {
	Kind  string  `json:"kind"`
	Days  []int   `json:"days,omitempty"` // of the week, 1 is Monday
	From  string  `json:"from,omitempty"` // time of day at which it usually starts
	To    string  `json:"to,omitempty"`   // and stops
	Times int     `json:"times"`          // on so many days
	Of    int     `json:"of"`             // of so many
	Hours float64 `json:"hours"`          // a week, too much
	KWh   float64 `json:"kwh"`            // a week
}

// Findings compares some whole days of a piece of equipment with the hours of
// the building. Of what it did only once it says nothing.
func (s Setup) Findings(list []Use) []Finding {
	zone := s.Zone()
	type day struct {
		Day
		list         []Use
		known, ran   float64
		first, until int // minutes of the day at which it began to run and stopped
	}
	var days []*day
	for _, u := range list {
		t := u.Hour.In(zone)
		y, m, d := t.Date()
		date := t.Format(time.DateOnly)
		if n := len(days); n == 0 || days[n-1].Day.Day != date {
			days = append(days, &day{Day: s.On(time.Date(y, m, d, 0, 0, 0, 0, zone)), first: -1})
		}
		x := days[len(days)-1]
		x.list = append(x.list, u)
		x.known += u.Known
		x.ran += u.Ran
		if u.Ran > 1.0/60 {
			if x.first < 0 {
				x.first = t.Hour()*60 + int(math.Round((1-u.Ran)*60))
			}
			x.until = t.Hour()*60 + int(math.Round(u.Ran*60))
		}
	}
	days = slices.DeleteFunc(days, func(d *day) bool { return d.known < 12 })
	if len(days) == 0 {
		return []Finding{}
	}
	perWeek := 7 / float64(len(days))
	type bucket struct {
		of, times, from, to []int // weekdays, and times of day
		hours, kwh          float64
	}
	by := map[string]*bucket{Always: {}, Closed: {}, OnFree: {}, TooEarly: {}, TooLate: {}}
	put := func(kind string, d *day, hours, kwh float64) {
		b := by[kind]
		t, _ := time.Parse(time.DateOnly, d.Day.Day)
		w := weekday(t)
		b.of = append(b.of, w)
		if hours < 0.5 {
			return
		}
		b.times = append(b.times, w)
		b.from, b.to = append(b.from, d.first), append(b.to, d.until)
		b.hours, b.kwh = b.hours+hours, b.kwh+kwh
	}
	never := 0
	for _, d := range days {
		if d.ran >= 0.98*d.known {
			never++
		}
		var all, early, late [2]float64
		for _, u := range d.list {
			x := &late
			if len(d.Open) > 0 && u.Hour.Before(d.Open[0].Start) {
				x = &early
			}
			for _, x := range []*[2]float64{x, &all} {
				x[0] += u.Off
				x[1] += u.UsedOff
			}
		}
		put(Always, d, all[0], all[1])
		switch {
		case len(d.Open) == 0 && d.Usual:
			put(Closed, d, all[0], all[1])
		case len(d.Open) == 0:
			put(OnFree, d, all[0], all[1])
		default:
			put(TooEarly, d, early[0], early[1])
			put(TooLate, d, late[0], late[1])
		}
	}
	kinds := []string{Closed, OnFree, TooEarly, TooLate}
	if never*10 >= len(days)*8 {
		kinds = []string{Always}
	}
	out := []Finding{}
	for _, k := range kinds {
		b := by[k]
		if len(b.times) < 2 && k != OnFree || len(b.times) == 0 {
			continue
		}
		f := Finding{Kind: k, Hours: round(b.hours*perWeek, 1), KWh: round(b.kwh*perWeek, 1)}
		if k != OnFree && k != Always {
			// Only the days of the week on which it is usual.
			for w := 1; w <= 7; w++ {
				of, times := count(b.of, w), count(b.times, w)
				if times > 0 && times*2 >= of {
					f.Days, f.Times, f.Of = append(f.Days, w), f.Times+times, f.Of+of
				}
			}
			if len(f.Days) == 0 {
				continue
			}
		} else {
			f.Times, f.Of = len(b.times), len(b.of)
		}
		if k == Closed || k == OnFree || k == TooEarly {
			f.From = timeOf(b.from)
		}
		if k == Closed || k == OnFree || k == TooLate {
			f.To = timeOf(b.to)
		}
		out = append(out, f)
	}
	return out
}

// Since returns the day from which on equipment has been running while the
// building is closed, again and again with no more than a week and a day in
// between. all is set when that goes back to the first readings. Without such
// days it is empty.
func (s Setup) Since(list []Use) (day string, all bool) {
	const gap = 8 * 24 * time.Hour
	zone := s.Zone()
	by := map[string]float64{}
	var first, last time.Time
	for _, u := range slices.Backward(list) {
		if u.Off > 0 {
			d := u.Hour.In(zone).Format(time.DateOnly)
			if by[d] += u.Off; by[d] >= 0.5 && d != day {
				if !last.IsZero() && last.Sub(u.Hour) > gap {
					break
				}
				day, last = d, u.Hour
			}
		}
	}
	for _, u := range list {
		if u.Known > 0 {
			first = u.Hour
			break
		}
	}
	return day, day != "" && last.Sub(first) <= gap
}

func count(list []int, v int) (n int) {
	for _, x := range list {
		if x == v {
			n++
		}
	}
	return n
}

// timeOf is the middle one of some times of day, to five minutes.
func timeOf(minutes []int) string {
	slices.Sort(minutes)
	m := (minutes[len(minutes)/2] + 2) / 5 * 5
	if m >= 24*60 {
		return "24:00"
	}
	return time.Date(2000, 1, 1, 0, m, 0, 0, time.UTC).Format("15:04")
}
