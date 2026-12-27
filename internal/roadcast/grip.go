package roadcast

import "math"

// What lies on the road, in words.
const (
	Dry   = "dry"
	Moist = "moist"
	Wet   = "wet"
	Slush = "slush"
	Snow  = "snow"
	Frost = "frost"
	Ice   = "ice"
)

// Conditions lists them, for whoever wants all.
var Conditions = []string{Dry, Moist, Wet, Slush, Snow, Frost, Ice}

// Condition names what matters most of what lies on the road.
func (s Surface) Condition() string {
	switch {
	case s.Snow >= 0.2 && s.Water > 0.3*s.Snow:
		return Slush
	case s.Snow >= 0.2:
		return Snow
	case s.Ice >= 0.05:
		return Ice
	case s.Frost+s.Snow >= 0.015:
		return Frost
	case s.Water >= 0.3:
		return Wet
	case s.Water >= 0.03:
		return Moist
	}
	return Dry
}

// Slippery reports whether a condition is a frozen one.
func Slippery(condition string) bool {
	switch condition {
	case Slush, Snow, Frost, Ice:
		return true
	}
	return false
}

const (
	bestGrip  = 0.82
	worstGrip = 0.10
)

// Grip estimates the grip that is left, from 0.82 on a dry road down to 0.10.
//
// Those bounds, and grip as a function of the depth of ice, snow and water
// with a small part for the temperature, are how the Finnish Meteorological
// Institute does it (Juga, Nurmi and Hippi, SIRWEC 2010). Its coefficients
// are not in the open papers, so the curves here are our own. They pass
// through what the literature gives: about 0.35 on snow, 0.1 to 0.25 on ice,
// and 0.6 to 0.75 on a wet road.
func (s Surface) Grip(temperature float64) float64 {
	lose := func(most, mm, scale float64) float64 { return 1 - most*(1-math.Exp(-mm/scale)) }
	// Ice near its melting point has a film of water; cold ice grips better.
	cold := min(max(-temperature, 0), 15) / 15
	g := bestGrip * lose(0.27, s.Water, 0.8)
	g = min(g, bestGrip*lose(0.82-0.12*cold, s.Ice, 0.12))
	g = min(g, bestGrip*lose(0.58-0.05*cold, s.Snow, 0.35))
	g = min(g, bestGrip*lose(0.55-0.05*cold, s.Frost, 0.06))
	if frozen := s.Ice + s.Snow + s.Frost; frozen > 0.05 && s.Water > 0.05 && temperature > -2 {
		g *= 0.9 // wet on top
	}
	return min(max(g, worstGrip), bestGrip)
}
