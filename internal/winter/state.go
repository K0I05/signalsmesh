package winter

import (
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/vehicle"
)

const (
	// Keeps is how many hours a state can be carried on.
	Keeps = 3
	// someKg is what a pass spread on a km when the spreader does not say.
	someKg = 40.0
)

// Kept is what lies on a piece, and the weather of the hours after.
type Kept struct {
	RoadID string         `json:"road"`
	From   float64        `json:"from"`
	To     float64        `json:"to"`
	On     roadcast.Lying `json:"on"`
	Sky    []roadcast.Sky `json:"sky"` // Keeps+1 of them
}

// State is what lies on a route at an hour, by what was recorded.
type State struct {
	At     time.Time `json:"at"`
	Pieces []Kept    `json:"pieces"`
}

// Remember returns the state that a plan began with.
func (in Input) Remember() *State {
	s := &State{At: in.At}
	for _, x := range in.Pieces {
		s.Pieces = append(s.Pieces, Kept{x.RoadID, x.From, x.To, x.On, x.Sky[:Keeps+1]})
	}
	return s
}

// CarryOn sets what lies on each piece from an earlier state and what was done
// since. Pieces that it does not know stay as they are. It returns whether it
// knew any.
func (in Input) CarryOn(s *State, works [][]roadcast.Work) bool {
	if s == nil || s.At.After(in.At) || in.At.Sub(s.At) > Keeps*time.Hour {
		return false
	}
	hours, known := int(in.At.Sub(s.At)/time.Hour), false
	for i, x := range in.Pieces {
		k := slices.IndexFunc(s.Pieces, func(k Kept) bool { return k.RoadID == x.RoadID && k.From == x.From && k.To == x.To })
		if k < 0 || len(s.Pieces[k].Sky) <= hours {
			continue
		}
		known = true
		in.Pieces[i].On = x.Road.Lay(s.Pieces[k].On, s.At, s.Pieces[k].Sky[:hours+1], works[i])[hours]
	}
	return known
}

// Works returns what passes of vehicles and recorded rounds did to each
// piece, the oldest first. A pass serves one lane.
func (in Input) Works(passes []vehicle.Pass, rounds []Act) [][]roadcast.Work {
	out := make([][]roadcast.Work, len(in.Pieces))
	lanes := float64(in.Setup.Lanes)
	for i, x := range in.Pieces {
		mid := (x.From + x.To) / 2
		has := func(rs []vehicle.Range) bool {
			return slices.ContainsFunc(rs, func(r vehicle.Range) bool { return mid >= r[0] && mid <= r[1] })
		}
		for _, p := range passes {
			if p.Road != x.RoadID {
				continue
			}
			w := roadcast.Work{At: p.Start.Add(p.End.Sub(p.Start) / 2)}
			if has(p.Plowed) {
				w.Plow = 1 / lanes
			}
			if has(p.Treated) && p.Material != "sand" {
				w.Salt = in.Setup.grams(saltPerKm(p)) / lanes
			}
			if w.Plow > 0 || w.Salt > 0 {
				out[i] = append(out[i], w)
			}
		}
	}
	p := in.start()
	for _, a := range rounds {
		p.schedule(out, a, p.within(a))
	}
	for i := range out {
		slices.SortStableFunc(out[i], func(a, b roadcast.Work) int { return a.At.Compare(b.At) })
	}
	return out
}

// saltPerKm is how much salt a pass spread on a km where it did.
func saltPerKm(p vehicle.Pass) float64 {
	m := 0.0
	for _, r := range p.Treated {
		m += r[1] - r[0]
	}
	if p.Kg == nil && p.Litres == nil || m < 1 {
		return someKg
	}
	kg := 0.0
	if p.Kg != nil {
		kg += *p.Kg
	}
	if p.Litres != nil {
		kg += *p.Litres * brineKg
	}
	return kg / m * 1000
}
