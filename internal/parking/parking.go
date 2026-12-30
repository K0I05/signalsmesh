package parking

import (
	"math"
	"slices"
	"time"
)

// How full it is.
const (
	Room = iota
	Almost
	Full
)

// LevelNames are for people.
var LevelNames = []string{"Free spaces", "Almost full", "Full"}

const (
	// Quiet is after how long without a reading nothing is known of a sensor.
	// Many only send once a day while nothing changes.
	Quiet = 26 * time.Hour
	// calm is how long it must have been better before a level ends, as one
	// car makes a difference.
	calm = 3 * time.Minute
)

// Reading is a count, or 1 or 0 for a space that is taken or not.
type Reading struct {
	Time  time.Time
	Value float64
}

// Change is a moment when another number of spaces is taken or known.
type Change struct {
	Time         time.Time
	Taken, Known float64
	Came         int // cars
}

// OfSpaces makes changes of the readings of each sensor.
func OfSpaces(all [][]Reading) []Change {
	var out []Change
	for _, list := range all {
		for i, r := range list {
			end := r.Time.Add(Quiet)
			next := i+1 < len(list) && !list[i+1].Time.After(end)
			if next {
				end = list[i+1].Time
			}
			was := i > 0 && !r.Time.After(list[i-1].Time.Add(Quiet))
			c := Change{Time: r.Time, Taken: r.Value, Known: 1}
			if was && list[i-1].Value < r.Value {
				c.Came = 1
			}
			out = append(out, c, Change{Time: end, Taken: -r.Value, Known: -1})
		}
	}
	return order(out)
}

// OfCount makes changes of the readings of something that counts all spaces.
func OfCount(list []Reading, s Setup) []Change {
	var out []Change
	for i, r := range list {
		end := r.Time.Add(Quiet)
		if i+1 < len(list) && list[i+1].Time.Before(end) {
			end = list[i+1].Time
		}
		v := r.Value
		if s.Counts == Free {
			v = float64(s.Spaces) - v
		}
		v = min(max(v, 0), float64(s.Spaces))
		out = append(out, Change{Time: r.Time, Taken: v, Known: float64(s.Spaces)}, Change{Time: end, Taken: -v, Known: -float64(s.Spaces)})
	}
	return order(out)
}

// OfGates makes changes of counters, from how many cars there were at a time.
// Readings hold one more from before that time, if there is one. It also returns
// how many are there in the end.
func OfGates(all [][]Reading, gates []Gate, s Setup, from time.Time, taken float64) ([]Change, float64) {
	type pass struct {
		time time.Time
		by   float64
	}
	var list []pass
	for i, readings := range all {
		for j, r := range readings {
			if j == 0 || !r.Time.After(from) {
				continue
			}
			by := r.Value - readings[j-1].Value
			if by < 0 {
				by = r.Value // it started again
			}
			if gates[i].Out {
				by = -by
			}
			if by != 0 {
				list = append(list, pass{r.Time, by})
			}
		}
	}
	// Of those at one moment, who leaves goes first.
	slices.SortFunc(list, func(a, b pass) int {
		if c := a.time.Compare(b.time); c != 0 {
			return c
		}
		return int(math.Copysign(1, a.by-b.by))
	})
	// Counters miss cars. What cannot be is left out, so that errors do not add up.
	out := []Change{{Time: from, Taken: taken, Known: float64(s.Spaces)}}
	for i := 0; i < len(list); {
		sum, came, at := 0.0, 0.0, list[i].time
		for ; i < len(list) && list[i].time.Equal(at); i++ {
			sum += list[i].by
			came += max(0, list[i].by)
		}
		next := min(max(taken+sum, 0), float64(s.Spaces))
		out = append(out, Change{Time: at, Taken: next - taken, Came: int(came)})
		taken = next
	}
	return out, taken
}

func order(list []Change) []Change {
	slices.SortStableFunc(list, func(a, b Change) int { return a.Time.Compare(b.Time) })
	return list
}

// Hour is how full it was in an hour.
type Hour struct {
	Hour  time.Time `json:"hour"`
	Used  float64   `json:"used"`  // % taken, on average
	Full  int       `json:"full"`  // minutes
	Known int       `json:"known"` // minutes
	Came  int       `json:"came"`  // cars
}

// Hours works out the hours from one time to another. Those of which nothing
// is known are left out.
func Hours(list []Change, s Setup, from, to time.Time) []Hour {
	var out []Hour
	taken, known := 0.0, 0.0
	i := 0
	for ; i < len(list) && !list[i].Time.After(from); i++ {
		taken += list[i].Taken
		known += list[i].Known
	}
	for at := from; at.Before(to); {
		hour := at.Truncate(time.Hour)
		end := hour.Add(time.Hour)
		if end.After(to) {
			end = to
		}
		h := Hour{Hour: hour}
		var used, full, there float64
		step := func(until time.Time) {
			if m := until.Sub(at).Minutes(); m > 0 && known > 0.5 {
				share := min(1, max(0, taken/known))
				used += m * share
				there += m
				if share*100 >= s.Full {
					full += m
				}
			}
			at = until
		}
		for ; i < len(list) && list[i].Time.Before(end); i++ {
			step(list[i].Time)
			taken += list[i].Taken
			known += list[i].Known
			h.Came += list[i].Came
		}
		step(end)
		if h.Known = int(math.Round(there)); h.Known > 0 {
			h.Used, h.Full = math.Round(used/there*1000)/10, min(h.Known, int(math.Round(full)))
			out = append(out, h)
		}
	}
	return out
}

// Space is what is known of one space.
type Space struct {
	Taken bool      `json:"taken"`
	Since time.Time `json:"since"` // when it became so, or the first that is known
	Seen  time.Time `json:"seen"`
}

// Follow goes on with a space by its readings, the oldest first.
func (p *Space) Follow(list []Reading) {
	for _, r := range list {
		if !p.Seen.IsZero() && !r.Time.After(p.Seen) {
			continue
		}
		if taken := r.Value > 0; p.Seen.IsZero() || taken != p.Taken || r.Time.Sub(p.Seen) > Quiet {
			p.Taken, p.Since = taken, r.Time
		}
		p.Seen = r.Time
	}
}

// State is how a place is doing.
type State struct {
	Time   time.Time       `json:"time"`
	Taken  int             `json:"taken"`
	Known  int             `json:"known"` // spaces of which something is known
	Free   int             `json:"free"`
	Used   float64         `json:"used"` // % taken
	Level  int             `json:"level"`
	Since  time.Time       `json:"since"`            // of this level
	Better *time.Time      `json:"better,omitempty"` // since when it is less than the level
	Silent int             `json:"silent,omitempty"` // sensors
	Over   int             `json:"over,omitempty"`   // cars that stay too long
	Kinds  map[string]Kind `json:"kinds,omitempty"`
	Wrote  time.Time       `json:"wrote,omitzero"` // streams
}

// Kind is a kind of space, such as accessible ones.
type Kind struct {
	Free  int `json:"free"`
	Known int `json:"known"`
}

// Judge says how full it is, or nil if nothing is known.
func Judge(taken, known float64, s Setup, now time.Time, old *State) *State {
	if known < 1 {
		return nil
	}
	taken = min(max(taken, 0), known)
	x := &State{Time: now, Taken: int(math.Round(taken)), Known: int(math.Round(known)), Used: math.Round(taken/known*1000) / 10, Since: now}
	x.Free = x.Known - x.Taken
	switch {
	case x.Used >= s.Full || x.Free == 0:
		x.Level = Full
	case x.Used >= s.Almost:
		x.Level = Almost
	}
	if old == nil {
		return x
	}
	x.Wrote = old.Wrote
	switch {
	case x.Level == old.Level:
		x.Since = old.Since
	case x.Level < old.Level:
		since := now
		if old.Better != nil {
			since = *old.Better
		}
		if now.Sub(since) < calm {
			x.Level, x.Since, x.Better = old.Level, old.Since, &since
		}
	}
	return x
}

// Overdue says since when a car stays longer than it may, if it does.
func (s Setup) Overdue(p Space, now time.Time) (time.Time, bool) {
	start, ok := s.limited(now)
	if !ok || !p.Taken || now.Sub(p.Seen) > Quiet {
		return time.Time{}, false
	}
	if p.Since.After(start) {
		start = p.Since
	}
	end := start.Add(time.Duration(s.Limit) * time.Minute)
	return end, now.After(end)
}
