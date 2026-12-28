package vehicle

import (
	"math"
	"time"
)

const (
	// StopAfter is how long a vehicle stands still before its trip is over.
	// Lights and railway crossings take less.
	StopAfter = 5 * time.Minute
	// SilentAfter is how long it may send nothing during a trip.
	SilentAfter = 15 * time.Minute
	// Driving is from which speed on a vehicle moves, in km/h. Receivers
	// report less than that while it stands.
	Driving = 5.0
	minTrip = 100 // metres
)

// Trip is a drive from one stop to the next.
type Trip struct {
	Start    time.Time  `json:"start"`
	End      time.Time  `json:"end"`
	From     [2]float64 `json:"from"` // latitude, longitude
	To       [2]float64 `json:"to"`
	Km       float64    `json:"km"`
	TopSpeed float64    `json:"topSpeed"`
	Done
	// Ongoing: it did not stop yet, as far as the readings go.
	Ongoing bool `json:"ongoing,omitempty"`
}

// Done is how much was plowed and spread.
type Done struct {
	PlowedKm  float64 `json:"plowedKm"`
	TreatedKm float64 `json:"treatedKm"`
	Kg        float64 `json:"kg"`
	Litres    float64 `json:"litres"`
}

func (d *Done) add(m float64, w Work) {
	km := m / 1000
	if w.Plow {
		d.PlowedKm += km
	}
	if w.Spread {
		d.TreatedKm += km
		if w.Rate != nil && *w.Rate > 0 {
			d.Kg += km * *w.Rate
		}
		if w.Liquid != nil && *w.Liquid > 0 {
			d.Litres += km * *w.Liquid
		}
	}
}

func (d Done) rounded() Done {
	return Done{tidy(d.PlowedKm), tidy(d.TreatedKm), tidy(d.Kg), tidy(d.Litres)}
}

func tidy(v float64) float64 { return math.Round(v*1000) / 1000 }

// speed is how fast it goes at fix i, in km/h.
func speed(fixes []Fix, i int) float64 {
	if s := fixes[i].Speed; s != nil {
		return *s
	}
	if i == 0 {
		return 0
	}
	return metres(fixes[i-1], fixes[i]) / fixes[i].Time.Sub(fixes[i-1].Time).Seconds() * 3.6
}

// Trips divides fixes into trips.
func Trips(fixes []Fix) []Trip {
	out := []Trip{}
	var t *Trip
	still := -1 // since which fix it stands
	m := 0.0
	end := func(i int, ongoing bool) {
		t.End, t.To, t.Ongoing = fixes[i].Time, [2]float64{fixes[i].Lat, fixes[i].Lon}, ongoing
		if m >= minTrip {
			t.Km, t.TopSpeed, t.Done = tidy(m/1000), math.Round(t.TopSpeed), t.Done.rounded()
			out = append(out, *t)
		}
		t = nil
	}
	for i, f := range fixes {
		v := speed(fixes, i)
		if t != nil && f.Time.Sub(fixes[i-1].Time) > SilentAfter {
			if still < 0 {
				still = i - 1
			}
			end(still, false)
		}
		if v >= Driving {
			if t == nil {
				t, m = &Trip{Start: f.Time, From: [2]float64{f.Lat, f.Lon}}, 0
				// It set off at the fix before, if that is not long ago.
				if i > 0 && f.Time.Sub(fixes[i-1].Time) <= StopAfter {
					t.Start, t.From = fixes[i-1].Time, [2]float64{fixes[i-1].Lat, fixes[i-1].Lon}
				}
			}
			still = -1
			t.TopSpeed = max(t.TopSpeed, v)
		} else if t != nil {
			if still < 0 {
				still = i
			}
			if f.Time.Sub(fixes[still].Time) >= StopAfter {
				end(still, false)
			}
		}
		// While it stands, the position wanders a little.
		if t != nil && i > 0 && !f.Time.Equal(t.Start) && (still < 0 || still == i) {
			d := metres(fixes[i-1], f)
			m += d
			t.Done.add(d, fixes[i-1].Work)
		}
	}
	if t != nil {
		end(len(fixes)-1, true)
	}
	return out
}

// Step is a point of a track, with what was done from there on.
type Step struct {
	Time   time.Time `json:"t"`
	Lat    float64   `json:"lat"`
	Lon    float64   `json:"lon"`
	Speed  *float64  `json:"speed,omitempty"`
	Plow   bool      `json:"plow,omitempty"`
	Spread bool      `json:"spread,omitempty"`
	// Gap: nothing is known between this one and the one before.
	Gap bool `json:"gap,omitempty"`
}

// Track is where the vehicle went, in at most about limit steps. It keeps
// every change of what it did.
func Track(fixes []Fix, limit int) []Step {
	every := max(1, (len(fixes)+limit-1)/limit)
	out := []Step{}
	for i, f := range fixes {
		s := Step{Time: f.Time, Lat: f.Lat, Lon: f.Lon, Speed: f.Speed, Plow: f.Plow, Spread: f.Spread}
		s.Gap = i > 0 && f.Time.Sub(fixes[i-1].Time) > SilentAfter
		n := len(out)
		if i%every == 0 || i == len(fixes)-1 || s.Gap || s.Plow != out[n-1].Plow || s.Spread != out[n-1].Spread {
			out = append(out, s)
		}
	}
	return out
}
