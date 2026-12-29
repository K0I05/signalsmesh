// Package winter advises how to keep roads open in winter: when to plough and
// what to spread on a route in the next 24 hours, and what other choices
// would lead to. A supervisor decides; nothing here moves a truck.
//
// What lies on the road follows from the forecast of its stretches and the
// model in roadcast. How much to spread stays within a guide that people can
// change. The one it starts with follows the rates of the US Federal Highway
// Administration's Manual of Practice for an Effective Anti-icing Program
// (FHWA-RD-95-202, public domain), as state road agencies use them.
package winter

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

const (
	// SetupKey is the server attribute of an asset that makes it a route.
	SetupKey = "winter_route"
	// LaneWidth is how wide a lane is, in metres.
	LaneWidth = 3.6
	// MostRoads is how many roads a route may have.
	MostRoads = 50

	brineKg    = 0.27 // of salt in a litre of brine, at 23 %
	brineLeast = -7.0 // °C of the road from which brine may be used alone
	loading    = 0.5  // hours to load a truck again
)

// What a route is kept like.
const (
	Bare   = "bare"   // free of snow and ice
	Wheels = "wheels" // little loose snow, no ice
	Snowy  = "snow"   // snow may lie, up to about 5 cm
)

// Setup is what a route needs.
type Setup struct {
	Enabled bool     `json:"enabled"`
	Roads   []string `json:"roads"`           // assets that are forecast by stretches, in the order of the round
	Lanes   int      `json:"lanes,omitempty"` // of both directions together
	Target  string   `json:"target,omitempty"`
	Trucks  int      `json:"trucks,omitempty"`
	Load    float64  `json:"load,omitempty"`  // t of salt or sand that a truck holds
	Speed   float64  `json:"speed,omitempty"` // km/h while working
	Round   float64  `json:"round,omitempty"` // hours to serve all of it once; 0 works it out
	Salt    bool     `json:"salt"`
	Brine   bool     `json:"brine,omitempty"`
	Sand    bool     `json:"sand,omitempty"`
	Dry     bool     `json:"dry,omitempty"` // the salt is not wetted, so more of it bounces off
}

// ParseSetup reads and checks a setup and fills in what is usual.
func ParseSetup(raw json.RawMessage) (Setup, error) {
	s := Setup{}
	if len(raw) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("%s: %w", SetupKey, err)
	}
	or := func(v *float64, usual, least, most float64, what string) error {
		if *v == 0 {
			*v = usual
		}
		if *v < least || *v > most || math.IsNaN(*v) {
			return fmt.Errorf("%s: %s must be %g to %g", SetupKey, what, least, most)
		}
		return nil
	}
	if s.Lanes == 0 {
		s.Lanes = 2
	}
	if s.Trucks == 0 {
		s.Trucks = 1
	}
	if s.Target == "" {
		s.Target = Bare
	}
	seen := map[string]bool{}
	for _, r := range s.Roads {
		if seen[r] {
			return s, fmt.Errorf("%s: a road is in it twice", SetupKey)
		}
		seen[r] = true
	}
	switch {
	case s.Lanes < 1 || s.Lanes > 12:
		return s, fmt.Errorf("%s: lanes must be 1 to 12", SetupKey)
	case s.Trucks < 1 || s.Trucks > 100:
		return s, fmt.Errorf("%s: trucks must be 1 to 100", SetupKey)
	case len(s.Roads) > MostRoads:
		return s, fmt.Errorf("%s: a route has at most %d roads", SetupKey, MostRoads)
	case s.Enabled && len(s.Roads) == 0:
		return s, fmt.Errorf("%s: choose at least one road", SetupKey)
	case !slices.Contains([]string{Bare, Wheels, Snowy}, s.Target):
		return s, fmt.Errorf("%s: target must be bare, wheels or snow", SetupKey)
	case s.Round < 0 || s.Round > 12:
		return s, fmt.Errorf("%s: round must be up to 12 hours", SetupKey)
	}
	return s, errors.Join(or(&s.Load, 10, 0.1, 50, "load"), or(&s.Speed, 40, 5, 100, "speed"))
}

// RoundHours is how long the trucks need to serve some km of road once.
func (s Setup) RoundHours(km float64) float64 {
	if s.Round > 0 {
		return s.Round
	}
	lanes := km * float64(s.Lanes)
	loads := lanes * 0.05 / s.Load // at 50 kg on a km of lane
	return (lanes/s.Speed + max(0, loads-float64(s.Trucks))*loading) / float64(s.Trucks)
}

// grams is how much of kg on a km of lane stays on the road, in g/m2. Of dry
// salt about a third bounces or blows off.
func (s Setup) grams(kg float64) float64 {
	stays := 0.95
	if s.Dry {
		stays = 0.7
	}
	return kg / LaneWidth * stays
}

// good tells whether a road is as it should be.
func (s Setup) good(on roadcast.Lying) bool {
	switch s.Target {
	case Wheels:
		return on.Snow <= 2 && on.Ice+on.Frost <= 0.3
	case Snowy:
		return on.Snow <= 5
	}
	return !roadcast.Slippery(on.Condition())
}

// Kinds of weather that a guide tells apart.
const (
	Frost        = "frost" // or a wet road that freezes
	LightSnow    = "light_snow"
	Snow         = "snow"
	Mixed        = "mixed" // sleet, or rain and snow
	FreezingRain = "freezing_rain"
	Ice          = "ice" // that lies on the road, with nothing falling
)

// Kinds lists them.
var Kinds = []string{Frost, LightSnow, Snow, Mixed, FreezingRain, Ice}

// heavySnow is from how much water in an hour snow is more than light.
const heavySnow = 1.3

// Rate is how much salt to spread in a kind of weather, for road temperatures
// above From up to To.
type Rate struct {
	Kind  string  `json:"kind"`
	From  float64 `json:"from"`
	To    float64 `json:"to"`
	Least float64 `json:"least"` // kg on a km of lane
	Most  float64 `json:"most"`
}

// Guide is what an agency spreads. Below the coldest rate of a kind, salt is
// not used.
type Guide struct {
	Rates  []Rate  `json:"rates"`
	Sand   float64 `json:"sand"`   // kg on a km of lane
	Plough float64 `json:"plough"` // from how many cm of fresh snow on
	// Between is how many hours at least lie between two rounds.
	Between int `json:"between"`
}

// Usual is the guide that everybody starts with. The rates are those of the
// FHWA manual: snow, mixed and freezing rain from its tables, and frost with
// the bands that Missouri's guide gives. The rates for ice that
// already lies there, how much sand to use, when to plough and how often are
// our own starting values.
func Usual() Guide {
	return Guide{Sand: 150, Plough: 1, Between: 2, Rates: []Rate{
		{Frost, -2, 1, 7, 18}, {Frost, -7, -2, 18, 37}, {Frost, -12, -7, 37, 56},
		{LightSnow, -7, 1, 28, 55}, {LightSnow, -10, -7, 55, 70},
		{Snow, -1, 1, 28, 55}, {Snow, -4, -1, 42, 55}, {Snow, -10, -4, 55, 70},
		{Mixed, -2, 1, 35, 90}, {Mixed, -10, -2, 70, 110},
		{FreezingRain, -7, 1, 21, 70}, {FreezingRain, -10, -7, 70, 110},
		{Ice, -2, 1, 55, 110}, {Ice, -10, -2, 70, 140},
	}}
}

// Check tells what is wrong with a guide.
func (g Guide) Check() error {
	if len(g.Rates) > 100 {
		return errors.New("a guide has at most 100 rates")
	}
	if g.Sand < 0 || g.Sand > 1000 || g.Plough < 0.1 || g.Plough > 30 {
		return errors.New("sand must be 0 to 1000 kg on a km of lane, and ploughing begin between 0.1 and 30 cm")
	}
	if g.Between < 1 || g.Between > 12 {
		return errors.New("there must be 1 to 12 hours between two rounds")
	}
	for i, r := range g.Rates {
		switch {
		case !slices.Contains(Kinds, r.Kind):
			return fmt.Errorf("%q is no kind of weather", r.Kind)
		case !(r.From < r.To) || r.From < -40 || r.To > 10:
			return errors.New("each rate needs a temperature from which it holds and a higher one up to which, between -40 and 10 °C")
		case r.Least < 0 || r.Most < r.Least || r.Most > 500:
			return errors.New("each rate needs a least and a most amount, up to 500 kg on a km of lane")
		}
		for _, o := range g.Rates[:i] {
			if o.Kind == r.Kind && o.From < r.To && r.From < o.To {
				return fmt.Errorf("two rates for %s overlap at %g °C", r.Kind, max(o.From, r.From))
			}
		}
	}
	return nil
}

// rate returns the one for a kind at a road temperature.
func (g Guide) rate(kind string, road float64) (Rate, bool) {
	var warmest *Rate
	for i, r := range g.Rates {
		if r.Kind != kind {
			continue
		}
		if road > r.From && road <= r.To {
			return r, r.Most > 0
		}
		if warmest == nil || r.To > warmest.To {
			warmest = &g.Rates[i]
		}
	}
	if warmest != nil && road > warmest.To {
		return *warmest, warmest.Most > 0
	}
	return Rate{}, false
}
