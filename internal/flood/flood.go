package flood

import (
	"math"
	"slices"
	"time"
)

// How bad it is.
const (
	Normal = iota
	High   // water is high, or rises fast
	AtRisk // it reaches the road soon
	OnRoad
)

// LevelNames are for people.
var LevelNames = []string{"Normal", "High water", "Road at risk", "Water on the road"}

const (
	// Look is how much of the past State needs.
	Look = 40 * time.Minute
	// Quiet is after how long without a reading nothing is known of now.
	Quiet = 20 * time.Minute
	// calm is how long it must have been better before a level ends, so that
	// waves do not make it come and go.
	calm = 10 * time.Minute
	// near is so close below the road that it counts as at risk anyhow, m.
	near = 0.05
	// slow is a rise that may be only noise, m/h.
	slow = 0.05
	// far is from how far ahead on nobody can say when it gets there.
	far = 6 * time.Hour
)

// Reading is a height of the water in metres, or rain in mm.
type Reading struct {
	Time  time.Time
	Value float64
}

// State is how a place is doing.
type State struct {
	Time   time.Time  `json:"time"` // of the last reading
	Height float64    `json:"height"`
	Below  float64    `json:"below"` // m until the road, negative once over it
	Rise   float64    `json:"rise"`  // m/h
	Until  *time.Time `json:"until,omitempty"`
	Level  int        `json:"level"`
	Since  time.Time  `json:"since"`            // of this level
	Better *time.Time `json:"better,omitempty"` // since when it is less than the level
}

// slope is the middle of the slopes between all pairs of readings, in m/h. A
// few wrong readings do not change it much.
func slope(list []Reading, least time.Duration) (float64, bool) {
	if len(list) < 4 || list[len(list)-1].Time.Sub(list[0].Time) < least {
		return 0, false
	}
	if n := 60; len(list) > n { // evenly thinned
		thin := make([]Reading, n)
		for i := range thin {
			thin[i] = list[i*(len(list)-1)/(n-1)]
		}
		list = thin
	}
	var all []float64
	for i, a := range list {
		for _, b := range list[i+1:] {
			if h := b.Time.Sub(a.Time).Hours(); h > 0 {
				all = append(all, (b.Value-a.Value)/h)
			}
		}
	}
	if len(all) == 0 {
		return 0, false
	}
	slices.Sort(all)
	return all[len(all)/2], true
}

func after(list []Reading, t time.Time) []Reading {
	i, _ := slices.BinarySearchFunc(list, t, func(r Reading, t time.Time) int { return r.Time.Compare(t) })
	return list[i:]
}

func round(v float64, digits int) float64 {
	p := math.Pow10(digits)
	return math.Round(v*p)/p + 0 // no -0
}

// Judge works out the state from the heights of the last while, the oldest
// first. before is the state so far, or nil. Without a new reading it is
// before: silence is no reason to say that the water went down.
func Judge(list []Reading, s Setup, before *State) *State {
	if len(list) == 0 || before != nil && !list[len(list)-1].Time.After(before.Time) {
		return before
	}
	last := list[len(list)-1].Time
	// The middle of three, as a wave or a leaf below the sensor is no flood.
	newest := after(list[max(0, len(list)-3):], last.Add(-Quiet))
	values := make([]float64, len(newest))
	for i, r := range newest {
		values[i] = r.Value
	}
	slices.Sort(values)
	x := State{Time: last, Height: round(values[len(values)/2], 3), Since: last}
	x.Below = round(s.Road-x.Height, 3)
	x.Rise, _ = slope(after(list, last.Add(-30*time.Minute)), 10*time.Minute)
	if quick, ok := slope(after(list, last.Add(-15*time.Minute)), 5*time.Minute); ok && quick > x.Rise {
		x.Rise = quick // it began to rise just now
	}
	x.Rise = round(x.Rise, 2)
	left := far
	if x.Below > 0 && x.Rise > slow {
		if d := time.Duration(x.Below / x.Rise * float64(time.Hour)); d < far {
			at := last.Add(d).Round(time.Minute)
			left, x.Until = d, &at
		}
	}
	lead := time.Duration(s.Lead) * time.Minute
	switch {
	case x.Below <= 0:
		x.Level = OnRoad
	case left <= lead || x.Below <= near:
		x.Level = AtRisk
	case x.Height >= *s.Watch || left <= 2*lead:
		x.Level = High
	}
	if before != nil && x.Level <= before.Level {
		if x.Level == before.Level {
			x.Since = before.Since
			return &x
		}
		x.Better = before.Better
		if x.Better == nil {
			x.Better = &last
		}
		if last.Sub(*x.Better) < calm {
			x.Level, x.Since = before.Level, before.Since
		} else {
			x.Better = nil
		}
	}
	return &x
}

// Fell is the rain in mm of the time from one time until another. Readings
// begin before that, the oldest first.
func Fell(list []Reading, counts string, from, to time.Time) float64 {
	sum := 0.0
	for i, r := range list {
		if !r.Time.After(from) || r.Time.After(to) || r.Value < 0 {
			continue
		}
		switch counts {
		case Amount:
			sum += r.Value
		case Counter:
			if i > 0 {
				if d := r.Value - list[i-1].Value; d >= 0 {
					sum += d
				} else {
					sum += r.Value // it started again
				}
			}
		default:
			if i > 0 {
				begin := list[i-1].Time
				if begin.Before(from) {
					begin = from
				}
				sum += r.Value * min(r.Time.Sub(begin), time.Hour).Hours()
			}
		}
	}
	return round(sum, 1)
}
