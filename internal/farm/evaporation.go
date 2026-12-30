package farm

import "math"

// Air is the weather of a whole day, measured or expected, as far as it is
// known.
type Air struct {
	Low    *float64 `json:"low,omitempty"` // °C
	High   *float64 `json:"high,omitempty"`
	Dew    *float64 `json:"dew,omitempty"`    // mean dew point, °C
	Wind   *float64 `json:"wind,omitempty"`   // mean at 2 m, m/s
	Sun    *float64 `json:"sun,omitempty"`    // MJ/m2 that came down
	Rain   *float64 `json:"rain,omitempty"`   // mm, snow as water
	Soil   *float64 `json:"soil,omitempty"`   // what the probe said last, % of volume
	Source string   `json:"source,omitempty"` // of a forecast
}

// Reference is the evaporation of a well-watered lawn on a day in mm, ETo
// (FAO-56, equation 6), at a latitude in degrees and a height in metres. day
// is 1 on 1 January. Low and High are needed. What else is missing is taken
// as that paper says: the sun from how far the temperature went, the air as
// damp as dew at the coldest hour, and a wind of 2 m/s.
func Reference(a Air, lat, height float64, day int) (float64, bool) {
	if a.Low == nil || a.High == nil || !sane(*a.Low) || !sane(*a.High) {
		return 0, false
	}
	low, high := min(*a.Low, *a.High), max(*a.Low, *a.High)
	mean := (low + high) / 2
	ra := above(lat, day)
	clear := (0.75 + 2e-5*height) * ra // equation 37
	sun := 0.0
	if a.Sun != nil {
		sun = max(0, min(*a.Sun, clear*1.1)) // a sensor may be a bit off
	} else {
		sun = min(0.16*math.Sqrt(high-low)*ra, clear) // equation 50, inland
	}
	dew := low
	if a.Dew != nil {
		dew = min(*a.Dew, mean)
	}
	wind := 2.0
	if a.Wind != nil {
		wind = max(0, *a.Wind)
	}
	ea := overWater(dew)
	es := (overWater(high) + overWater(low)) / 2
	slope := 4098 * overWater(mean) / math.Pow(mean+237.3, 2)
	gamma := 0.000665 * Pressure(height)
	net := 0.77*sun - outgoing(low, high, ea, sun, clear)
	eto := (0.408*slope*net + gamma*900/(mean+273)*wind*(es-ea)) / (slope + gamma*(1+0.34*wind))
	return max(0, eto), true
}

// above is the sunlight over the air on a day, MJ/m2 (FAO-56, equation 21).
func above(lat float64, day int) float64 {
	phi := lat * math.Pi / 180
	x := 2 * math.Pi * float64(day) / 365
	dr := 1 + 0.033*math.Cos(x)
	delta := 0.409 * math.Sin(x-1.39)
	ws := math.Acos(min(1, max(-1, -math.Tan(phi)*math.Tan(delta))))
	return 24 * 60 / math.Pi * 0.0820 * dr * (ws*math.Sin(phi)*math.Sin(delta) + math.Cos(phi)*math.Cos(delta)*math.Sin(ws))
}

// outgoing is the heat that a field sends to the sky in a day, MJ/m2 (FAO-56,
// equation 39).
func outgoing(low, high, ea, sun, clear float64) float64 {
	k := func(t float64) float64 { return math.Pow(t+273.16, 4) }
	share := 0.75 // in the polar night
	if clear > 0.1 {
		share = min(1, sun/clear)
	}
	return 4.903e-9 * (k(low) + k(high)) / 2 * (0.34 - 0.14*math.Sqrt(ea)) * (1.35*share - 0.35)
}

// AtTwo turns the wind at a height in metres into that at 2 m (FAO-56,
// equation 47).
func AtTwo(wind, height float64) float64 {
	if height == 2 {
		return wind
	}
	return wind * 4.87 / math.Log(67.8*height-5.42)
}
