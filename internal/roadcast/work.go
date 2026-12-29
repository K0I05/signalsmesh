package roadcast

import (
	"math"
	"time"
)

// Work is what a crew does to a piece of road at one moment, averaged over
// its width.
type Work struct {
	At   time.Time
	Plow float64 // share of the width that is ploughed, 0 to 1
	Salt float64 // g/m2 of salt that reach the road and stay on it
}

// Lying is what lies on a road, with the salt that waits on a dry one.
type Lying struct {
	Surface
	Spare float64 `json:"spare,omitempty"` // as Surface.Salt
}

const (
	// saltGrams is how many g/m2 of salt let 1 mm of water freeze 1 °C lower.
	saltGrams = 15.0
	// spareStays is how much of the salt on a dry road traffic leaves there
	// in an hour.
	spareStays = 0.95
)

// Sky is the road's temperature and the weather at one hour.
type Sky struct {
	Road, Air, Dew, Wind float64
	Precip               float64 // mm/h of water, in the hour before
	Snow                 float64 // share of it
}

// Lay follows what lies on a road from an hour on, with nobody salting or
// ploughing but as in works, which are in order. Its temperature is given, so
// that melting and salting do not change it. sky has an entry for each hour
// from from on; the result too, the first being on as given.
func (r Road) Lay(on Lying, from time.Time, sky []Sky, works []Work) []Lying {
	r.Crew = 0
	out := make([]Lying, 1, len(sky))
	out[0] = on
	s := State{On: on.Surface}
	spare := on.Spare
	perHour := int(time.Hour / stepTime)
	for len(works) > 0 && works[0].At.Before(from) {
		works = works[1:]
	}
	for h := 0; h+1 < len(sky); h++ {
		a, b := sky[h], sky[h+1]
		snow := b.Snow
		w := Weather{Precip: b.Precip, Snow: &snow}
		for i := range perHour {
			t := from.Add(time.Duration(h)*time.Hour + time.Duration(i)*stepTime)
			for len(works) > 0 && !works[0].At.After(t) {
				spare += s.work(works[0], a.Road)
				works = works[1:]
			}
			p := (float64(i) + 0.5) / float64(perHour)
			mid := func(x, y float64) float64 { return x + (y-x)*p }
			w.Time, w.Air, w.Dew, w.Wind = t, mid(a.Air, b.Air), mid(a.Dew, b.Dew), mid(a.Wind, b.Wind)
			s.Ground[0] = mid(a.Road, b.Road)
			r.fall(&s, w)
			o := &s.On
			if o.Water+o.Ice+o.Snow+o.Frost > 0 {
				o.Salt += spare
				spare = 0
			}
			r.breathe(&s, w)
			salt := o.Salt
			r.settle(&s)
			r.wearOff(&s, t)
			if o.Water+o.Ice+o.Snow+o.Frost == 0 {
				spare = (spare + salt) * math.Pow(spareStays, r.busy(t)/float64(perHour))
				o.Salt = 0
			}
		}
		out = append(out, Lying{Surface: s.On, Spare: spare})
	}
	return out
}

// breathe lets water leave the road or settle on it, as in step.
func (r Road) breathe(s *State, w Weather) {
	density := 100000 / (287.05 * (w.Air + kelvin))
	humid := func(e float64) float64 { return 0.622 * e / 1000 }
	moves := density * exchange(s.Ground[0], w) * (humid(vapour(s.Ground[0])) - humid(overWater(w.Dew))) * stepS
	if moves > 0 {
		moves = min(moves, s.On.Water+s.On.Frost+s.On.Snow+s.On.Ice)
	}
	s.evaporate(moves, s.Ground[0])
}

// work does it and returns the salt that it brings.
func (s *State) work(w Work, road float64) float64 {
	o := &s.On
	if o.Snow > ploughMin {
		// Slush goes with the snow, and salt with the water.
		gone := min(max(w.Plow, 0), 1) * (o.Snow - ploughMin) / o.Snow
		o.Snow *= 1 - gone
		o.Water *= 1 - gone
		o.Salt *= 1 - gone
	}
	return max(w.Salt, 0) / saltGrams * saltWorks(road)
}

// saltWorks is how much salt still does at a temperature.
func saltWorks(road float64) float64 { return min(max((saltCold+road)/5, 0), 1) }
