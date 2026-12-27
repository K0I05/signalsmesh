package roadcast

import (
	"math"
	"time"
)

// Care is what a station has seen of the salting and ploughing of its road:
// for how many hours the road was colder than -1 °C with something on it that
// stayed liquid, and for how many it was frozen. Clean water would freeze.
type Care struct {
	At   time.Time `json:"at"`
	Open float64   `json:"open"`
	Icy  float64   `json:"icy"`
}

const (
	careFades = 14 * 24 * time.Hour // older hours count for less
	careFirst = 12.0                // hours that the first guess counts for
	careGuess = 0.8                 // most stations stand beside main roads
	// carePower lets a crew count for little where ice is seen now and then.
	// Tuned, as in model.go.
	carePower = 4
)

// Learn adds readings, oldest first, that are newer than those it knows.
func (c Care) Learn(past []Reading) Care {
	for _, r := range past {
		if !r.Time.After(c.At) {
			continue
		}
		passed := r.Time.Sub(c.At)
		keep := math.Exp(-passed.Hours() / careFades.Hours())
		c.At, c.Open, c.Icy = r.Time, c.Open*keep, c.Icy*keep
		if r.Road == nil || *r.Road > -1 {
			continue
		}
		hours := min(passed, time.Hour).Hours()
		switch {
		case Slippery(r.Condition):
			c.Icy += hours
		case r.Condition == Moist || r.Condition == Wet:
			c.Open += hours
		}
	}
	return c
}

// Crew is how well the road is looked after, for Road.Crew.
func (c Care) Crew() float64 {
	return math.Pow((c.Open+careFirst*careGuess)/(c.Open+c.Icy+careFirst), carePower)
}
