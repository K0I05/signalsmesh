package farm

import (
	"errors"
	"math"
	"time"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

const (
	// Ahead is how far an outlook looks.
	Ahead = 24
	// Near is how close to a limit it says that frost is possible: about as
	// far as the lowest temperature of a night is off, evening before.
	Near = 2.0
	// stay is by how much it must get better before a level ends, so that it
	// does not come and go from hour to hour.
	stay = 0.4

	fades     = 3.0  // hours after which what the station measures now counts a third
	bestNight = 2.0  // so many nights count as much as no knowledge
	calm      = 1.0  // m/s: the lowest spot is as cold as it gets
	windy     = 4.0  // m/s: the air is mixed, so all spots are alike
	dusk      = 0.09 // sine of the sun's height at which the ground begins to cool
)

// Levels of an outlook.
const (
	None     = iota // no harm expected
	Advisory        // close to the limit
	Warning         // the first damage is expected
	Severe          // heavy damage is expected
)

// LevelNames are how streams call them.
var LevelNames = []string{"none", "advisory", "warning", "severe"}

// Reading is what the station of a field measured.
type Reading struct {
	Time time.Time
	Air  float64
	Dew  *float64
	Wind *float64
}

// Night is how far off the weather forecast was, one night.
type Night struct{ Forecast, Low float64 }

// Input is what an outlook is made from.
type Input struct {
	Now      time.Time // the full hour it is made for
	Lat, Lon float64
	Weather  []roadcast.Weather
	Readings []Reading // of the last hours, the oldest first
	Nights   []Night   // of late, at the station
	Low      float64   // see Setup
	Limits   Limits
	Before   int // the level of the outlook before
}

// Hour is what is expected at the lowest spot of the field.
type Hour struct {
	Time  time.Time `json:"time"`
	Air   float64   `json:"air"`
	Wet   float64   `json:"wet"`
	Dew   float64   `json:"dew"`
	Wind  float64   `json:"wind"`
	Cloud float64   `json:"cloud"` // 0 to 1
}

// Outlook is what the next 24 hours bring.
type Outlook struct {
	Made     time.Time  `json:"made"`
	Hours    []Hour     `json:"hours"`
	Level    int        `json:"level"`
	Low      float64    `json:"low"` // the lowest air
	LowAt    time.Time  `json:"lowAt"`
	Wet      float64    `json:"wet"`                // the lowest wet bulb
	From     *time.Time `json:"from,omitempty"`     // when it first gets under Some
	Until    *time.Time `json:"until,omitempty"`    // when it is last under it
	Under    float64    `json:"under"`              // hours under Some
	Sprinkle *time.Time `json:"sprinkle,omitempty"` // when the wet bulb first gets under Some
	Raw      float64    `json:"raw"`                // the lowest of the weather forecast itself
	Offset   float64    `json:"offset"`             // what the station adds to it now, °C
	Station  float64    `json:"station"`            // the lowest air where the station is
	Learned  float64    `json:"learned"`            // what earlier nights add to it, °C
	Limits   Limits     `json:"limits"`
	Source   string     `json:"source"` // whose weather forecast
	Place    string     `json:"place,omitempty"`

	station, raw []float64 // by hour
}

// ErrNoWeather means that the forecast does not reach far enough.
var ErrNoWeather = errors.New("there is no weather forecast for the next 24 hours")

// Settled is how much colder low spots are than the air of a station, from 0
// to 1: clear sky and no wind at night make it 1.
func Settled(lat, lon float64, t time.Time, wind, cloud float64) float64 {
	if roadcast.Elevation(lat, lon, t) > dusk {
		return 0
	}
	still := min(max((windy-wind)/(windy-calm), 0), 1)
	return still * (1 - min(max(cloud, 0), 1))
}

// Make works out an outlook.
func Make(in Input) (*Outlook, error) {
	first, ok := weatherAt(in.Weather, in.Now)
	if _, end := weatherAt(in.Weather, in.Now.Add(Ahead*time.Hour)); !ok || !end {
		return nil, ErrNoWeather
	}
	out := &Outlook{Made: in.Now, Limits: in.Limits, Low: math.Inf(1), Wet: math.Inf(1), Raw: math.Inf(1), Station: math.Inf(1)}

	// How far the station is from the forecast now, over the last two hours.
	air, dew, n, m := 0.0, 0.0, 0.0, 0.0
	for _, r := range in.Readings {
		ago := in.Now.Sub(r.Time)
		w, ok := weatherAt(in.Weather, r.Time)
		if ago < 0 && r.Time.Sub(in.Now) > 10*time.Minute || ago > 2*time.Hour {
			continue
		}
		if !ok {
			if w = first; ago > time.Hour {
				continue
			}
		}
		air += r.Air - w.Air
		n++
		if r.Dew != nil {
			dew += *r.Dew - w.Dew
			m++
		}
	}
	if n > 0 {
		out.Offset = air / n
	}
	if m > 0 {
		dew /= m
	}
	// What earlier nights were colder or warmer than their forecast. A few
	// say little.
	if len(in.Nights) > 0 {
		for _, x := range in.Nights {
			out.Learned += x.Low - x.Forecast
		}
		out.Learned /= float64(len(in.Nights)) + bestNight
	}

	pressure := Pressure(0)
	for h := range Ahead + 1 {
		t := in.Now.Add(time.Duration(h) * time.Hour)
		w, _ := weatherAt(in.Weather, t)
		out.Raw = min(out.Raw, w.Air)
		out.raw = append(out.raw, w.Air)
		now := math.Exp(-float64(h) / fades)
		if n == 0 {
			now = 0
		}
		still := Settled(in.Lat, in.Lon, t, w.Wind, w.Cloud)
		x := Hour{Time: t, Wind: tenth(w.Wind), Cloud: math.Round(w.Cloud*100) / 100}
		night := out.Learned
		if roadcast.Elevation(in.Lat, in.Lon, t) > dusk {
			night = 0 // only nights were learned from
		}
		a := w.Air + out.Offset*now + night*(1-now)
		d := min(w.Dew+dew*math.Exp(-float64(h)/fades), a)
		out.Station = min(out.Station, a)
		out.station = append(out.station, a)
		a -= in.Low * still
		d = min(d, a)
		wet, ok := WetBulb(a, d, pressure)
		if !ok {
			wet = a
		}
		x.Air, x.Dew, x.Wet = tenth(a), tenth(d), tenth(wet)
		out.Hours = append(out.Hours, x)
	}
	out.Raw, out.Offset, out.Learned, out.Station = tenth(out.Raw), tenth(out.Offset), tenth(out.Learned), tenth(out.Station)
	for i := range out.Hours {
		x := out.Hours[i]
		if x.Air < out.Low {
			out.Low, out.LowAt = x.Air, x.Time
		}
		out.Wet = min(out.Wet, x.Wet)
		if in.Limits.Some == nil {
			continue
		}
		if x.Wet <= *in.Limits.Some && out.Sprinkle == nil {
			t := x.Time
			if i > 0 {
				t = crossing(out.Hours[i-1].Time, out.Hours[i-1].Wet, x.Wet, *in.Limits.Some)
			}
			out.Sprinkle = &t
		}
		if i == 0 {
			if x.Air <= *in.Limits.Some {
				t := x.Time
				out.From, out.Until = &t, &t
			}
			continue
		}
		a, b, some := out.Hours[i-1], x, *in.Limits.Some
		from, until := a.Time, b.Time
		switch {
		case a.Air > some && b.Air > some:
			continue
		case a.Air > some:
			from = crossing(a.Time, a.Air, b.Air, some)
		case b.Air > some:
			until = crossing(a.Time, a.Air, b.Air, some)
		}
		if out.From == nil {
			out.From = &from
		}
		out.Until = &until
		out.Under += until.Sub(from).Hours()
	}
	out.Under = tenth(out.Under)
	out.Level = LevelAt(out.Low, in.Limits, Near, in.Before)
	return out, nil
}

// Lowest returns the lowest that is expected at the station up to a time, and
// what the weather forecast itself has for it.
func (o *Outlook) Lowest(t time.Time) (station, raw float64) {
	station, raw = math.Inf(1), math.Inf(1)
	for i, h := range o.Hours {
		if i < len(o.station) && !h.Time.After(t) {
			station, raw = min(station, o.station[i]), min(raw, o.raw[i])
		}
	}
	return tenth(station), tenth(raw)
}

// LevelAt is the level of a temperature. near is from how far over the limit
// on it is Advisory, and before the level until now, which ends only when it
// is clearly better.
func LevelAt(low float64, l Limits, near float64, before int) int {
	level := func(t float64) int {
		switch {
		case l.Some == nil:
			return None
		case l.Most != nil && t <= *l.Most:
			return Severe
		case t <= *l.Some:
			return Warning
		case t <= *l.Some+near:
			return Advisory
		}
		return None
	}
	return max(level(low), min(before, level(low-stay)))
}

// crossing is when a line from a to b over an hour goes through v.
func crossing(from time.Time, a, b, v float64) time.Time {
	if a == b {
		return from
	}
	share := min(max((v-a)/(b-a), 0), 1)
	return from.Add(time.Duration(share * float64(time.Hour))).Truncate(time.Minute)
}

// weatherAt returns the weather at a time, in between two hours if need be.
func weatherAt(list []roadcast.Weather, t time.Time) (roadcast.Weather, bool) {
	for i, w := range list {
		if w.Time.Equal(t) {
			return w, true
		}
		if w.Time.Before(t) {
			continue
		}
		if i == 0 {
			return w, false
		}
		a := list[i-1]
		k := float64(t.Sub(a.Time)) / float64(w.Time.Sub(a.Time))
		mix := func(x, y float64) float64 { return x + (y-x)*k }
		return roadcast.Weather{Time: t, Air: mix(a.Air, w.Air), Dew: mix(a.Dew, w.Dew), Wind: mix(a.Wind, w.Wind), Cloud: mix(a.Cloud, w.Cloud), Precip: w.Precip}, true
	}
	return roadcast.Weather{}, false
}

// Now is what the station of a field measured last, and what that means for
// its lowest spot.
type Now struct {
	Time     time.Time `json:"time"`
	Air      float64   `json:"air"`
	Wet      *float64  `json:"wet,omitempty"`
	Dew      *float64  `json:"dew,omitempty"`
	Humidity *float64  `json:"humidity,omitempty"`
	Wind     *float64  `json:"wind,omitempty"`
	Low      float64   `json:"low"` // at the lowest spot
	Level    int       `json:"level"`
	Kept     time.Time `json:"kept"` // when its streams were written last
}
