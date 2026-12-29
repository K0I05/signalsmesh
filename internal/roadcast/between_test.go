package roadcast

import (
	"errors"
	"math"
	"testing"
	"time"
)

// clear has a damp evening and then a clear, cold night.
func clearNight(now time.Time) []Weather {
	var out []Weather
	for h := -2; h <= 26; h++ {
		sun, sky := 0.0, 230.0
		air := 3 - 0.8*math.Min(float64(max(h, 0)), 10)
		out = append(out, Weather{Time: now.Add(time.Duration(h) * time.Hour), Air: air, Dew: air - 1, Wind: 2, Solar: &sun, Longwave: &sky})
	}
	return out
}

func station(now time.Time, km, below, road float64) Around {
	a := Around{Km: km, Below: below}
	for h := range 25 {
		a.Hours = append(a.Hours, Hour{Time: now.Add(time.Duration(h) * time.Hour), Road: road, RoadRange: [2]float64{road - 1, road + 1}})
	}
	return a
}

func TestStretch(t *testing.T) {
	now := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	in := Stretch{Road: Road{Lat: 45, Lon: -64, Traffic: 1}, Now: now, Weather: clearNight(now)}
	mk := func(in Stretch) *StretchForecast {
		t.Helper()
		f, err := MakeStretch(in)
		if err != nil || len(f.Hours) != 25 {
			t.Fatal(err)
		}
		return f
	}
	alone := mk(in)
	if alone.Trust != 0 || alone.Km != -1 {
		t.Error(alone.Trust, alone.Km)
	}

	// Between two stations it is as warm as they are, more like the nearer one.
	in.Stations = []Around{station(now, 5, 0, -1), station(now, 20, 0, 3)}
	f := mk(in)
	if f.Km != 5 || f.Trust < 0.98 {
		t.Error(f.Km, f.Trust)
	}
	if r := f.Hours[3].Road; r < -0.6 || r > 0.4 {
		t.Error("the road has", r)
	}
	// It is less sure than at a station, and still less far away from one.
	near := f.Hours[3].RoadRange[1] - f.Hours[3].RoadRange[0]
	in.Stations = []Around{station(now, 80, 0, -1)}
	far := mk(in)
	if wide := far.Hours[3].RoadRange[1] - far.Hours[3].RoadRange[0]; near <= 2 || wide <= near {
		t.Error("ranges", near, wide)
	}
	if far.Trust > 0.7 || far.Trust < 0.5 {
		t.Error(far.Trust)
	}
	in.Stations = []Around{station(now, 200, 0, -1)}
	if f := mk(in); f.Trust != 0 || f.Hours[5].Road != alone.Hours[5].Road {
		t.Error("a station 200 km away counts")
	}

	// 200 m above the station it is 1.2 °C colder.
	in.Stations = []Around{station(now, 1, 0, 0)}
	low := mk(in)
	in.Stations = []Around{station(now, 1, 200, 0)}
	if d := low.Hours[6].Road - mk(in).Hours[6].Road; math.Abs(d-1.2) > 0.15 {
		t.Error("higher up it is", d, "colder")
	}

	// In a cold night a bridge gets colder than the road beside it.
	in.Stations = []Around{station(now, 1, 0, 1)}
	road := mk(in)
	in.Road.Bridge = true
	bridge := mk(in)
	if d := road.Hours[8].Road - bridge.Hours[8].Road; d < 0.3 || d > 6 {
		t.Error("the bridge is", d, "colder")
	}
	if bridge.Memory.Local == nil || road.Memory.Local != nil {
		t.Error("memory")
	}

	// The next hour goes on from there; what lies on the road stays.
	in.Road.Bridge = false
	in.Stations = []Around{station(now.Add(time.Hour), 1, 0, -3)}
	m := road.Memory
	m.On.Ice = 0.5
	in.Now, in.Before = now.Add(time.Hour), &m
	if f := mk(in); !Slippery(f.Hours[0].Condition) || !f.Memory.At.Equal(in.Now) || f.Hours[1].Ice < 0.9 {
		t.Error(f.Hours[0], f.Hours[1])
	}
	if m.On.Ice != 0.5 || !m.At.Equal(now) {
		t.Error("the memory given was changed")
	}

	in.Weather = in.Weather[:10]
	if _, err := MakeStretch(in); !errors.Is(err, ErrNoWeather) {
		t.Error(err)
	}
}

func TestSaltMeltsAtHeldTemperature(t *testing.T) {
	r, cold := Road{Lat: 47, Lon: -66}, -2.0
	for _, salt := range []float64{0, 4} {
		s := r.Start(cold, time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC))
		s.Ground[0], s.On = cold, Surface{Snow: 1, Salt: salt}
		r.settle(s)
		if melts := s.On.Water > 0; melts != (salt > 0) {
			t.Errorf("salt %v: %+v", salt, s.On)
		}
	}
}
