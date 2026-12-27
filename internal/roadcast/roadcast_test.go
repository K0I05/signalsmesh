package roadcast

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

func ptr(v float64) *float64 { return &v }

var halifax = Road{Lat: 44.7, Lon: -63.6}

// world is weather that is known at any time, and the road that goes with it
// by the model itself, warmer or colder than the model thinks by a constant
// that stands for what it does not know.
type world struct {
	road    Road
	weather func(t time.Time) Weather
	extra   float64
}

// readings runs the world up to now and returns what a station sees of it,
// and the truth of the next 24 hours, by the hour.
func (w world) readings(now time.Time, start float64) (seen []Reading, truth []State) {
	from := now.Add(-Replay)
	s := w.road.Start(start, from)
	for t := from.Add(-5 * 24 * time.Hour); !t.After(now.Add(Ahead)); t = t.Add(stepTime) {
		x := w.weather(t)
		if !t.Before(from) && !t.After(now) && t.Minute()%10 == 0 {
			c := s.On.Condition()
			seen = append(seen, Reading{Time: t, Air: &x.Air, Dew: &x.Dew, Wind: &x.Wind, Solar: x.Solar, Precip: &x.Precip,
				Road: ptr(s.Temperature()), Condition: c})
		}
		if !t.Before(now) && t.Sub(now)%time.Hour == 0 {
			truth = append(truth, *s)
		}
		w.road.step(s, x, w.extra, nil)
	}
	return seen, truth
}

func (w world) ahead(now time.Time) (out []Weather) {
	for h := range 26 {
		x := w.weather(now.Add(time.Duration(h) * time.Hour))
		x.Precip = w.weather(x.Time.Add(-30 * time.Minute)).Precip
		out = append(out, x)
	}
	return out
}

// day is weather with a usual day's swing. Its sunshine is measured.
func day(mean, swing, dew, cloud, wind float64) func(t time.Time) Weather {
	return func(t time.Time) Weather {
		w := Weather{Time: t, Air: mean + swing*math.Sin(2*math.Pi*(float64(t.Unix()%86400)/86400-0.54)), Wind: wind, Cloud: cloud}
		w.Dew = min(dew, w.Air)
		w.Solar = ptr(ClearSky(halifax.Lat, halifax.Lon, t) * cloudCut(cloud))
		return w
	}
}

func TestSun(t *testing.T) {
	// Noon in Halifax is about 16:15 UTC. In midsummer the sun is 68.7° high there, in midwinter 21.9°.
	for _, c := range []struct {
		at   time.Time
		want float64
	}{
		{time.Date(2026, 6, 21, 16, 16, 0, 0, time.UTC), 68.7},
		{time.Date(2026, 12, 21, 16, 13, 0, 0, time.UTC), 21.9},
	} {
		if got := math.Asin(Elevation(44.7, -63.6, c.at)) * 180 / math.Pi; math.Abs(got-c.want) > 0.3 {
			t.Errorf("%v: sun at %.2f°, want %.1f°", c.at, got, c.want)
		}
	}
	if v := ClearSky(44.7, -63.6, time.Date(2026, 6, 21, 4, 0, 0, 0, time.UTC)); v != 0 {
		t.Errorf("sunshine at midnight: %v", v)
	}
	at := time.Date(2026, 3, 1, 16, 0, 0, 0, time.UTC)
	c, ok := CloudFrom(ClearSky(44.7, -63.6, at)*cloudCut(0.6), 44.7, -63.6, at)
	if !ok || math.Abs(c-0.6) > 0.01 {
		t.Errorf("clouds from sunshine: %v %v", c, ok)
	}
}

func TestHumidity(t *testing.T) {
	if d := DewPoint(20, 50); math.Abs(d-9.27) > 0.1 {
		t.Errorf("dew point %v", d)
	}
	if h := Humidity(5, DewPoint(5, 83)); math.Abs(h-83) > 1e-6 {
		t.Errorf("there and back: %v", h)
	}
}

// The heat that goes in must be found again: in the ground and in melted ice.
func TestHeatIsKept(t *testing.T) {
	r := Road{Lat: 45}
	s := r.Start(-5, time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC))
	s.On = Surface{Ice: 2}
	heat := func() (sum float64) {
		for i := range layers {
			sum += r.material(i).capacity * thick[i] * s.Ground[i]
		}
		return sum - fusion*(s.On.Ice)
	}
	before := heat()
	for range 100 {
		r.conduct(s, 300, 0, Weather{}, nil)
		r.phase(s)
	}
	if in, got := 300*100*stepS, heat()-before; math.Abs(got-in) > in*1e-6 {
		t.Errorf("put in %v J, found %v", in, got)
	}
	if s.On.Water == 0 {
		t.Error("nothing melted")
	}
}

func TestRoadThroughTheYear(t *testing.T) {
	// A clear summer day heats a road far above the air, and a clear winter
	// night cools it below.
	summer := world{halifax, day(20, 5, 12, 0, 2), 0}
	_, truth := summer.readings(time.Date(2026, 7, 10, 4, 0, 0, 0, time.UTC), 25)
	high := -99.0
	for _, s := range truth {
		high = max(high, s.Temperature())
	}
	if high < 40 || high > 62 {
		t.Errorf("hottest road on a clear summer day: %.1f °C", high)
	}
	winter := world{halifax, day(-2, 3, -8, 0, 1.5), 0}
	_, truth = winter.readings(time.Date(2026, 1, 10, 22, 0, 0, 0, time.UTC), -2)
	low := 99.0
	for _, s := range truth[:12] {
		low = min(low, s.Temperature())
	}
	if low < -14 || low > -6 {
		t.Errorf("coldest road on a clear winter night with the air down to -5 °C: %.1f °C", low)
	}
}

func TestMakeFindsWhatItMisses(t *testing.T) {
	// The world has 25 W/m2 more than the model knows of. With the right
	// weather the forecast must still come close.
	now := time.Date(2026, 1, 15, 20, 0, 0, 0, time.UTC)
	w := world{halifax, day(1, 4, -3, 0.3, 3), 25}
	seen, truth := w.readings(now, 1)
	f, err := Make(Input{Road: halifax, Now: now, Readings: seen, Weather: w.ahead(now)})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Hours) != 25 || !f.Hours[0].Time.Equal(now) || !f.Hours[24].Time.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("%d hours from %v", len(f.Hours), f.Hours[0].Time)
	}
	if math.Abs(f.Hours[0].Road-truth[0].Temperature()) > 0.06 {
		t.Errorf("starts at %v, the road has %v", f.Hours[0].Road, truth[0].Temperature())
	}
	sum := 0.0
	for i, h := range f.Hours {
		off := h.Road - truth[i].Temperature()
		sum += math.Abs(off)
		if i <= 6 && math.Abs(off) > 1 {
			t.Errorf("hour %d: %.1f °C, was %.1f", i, h.Road, truth[i].Temperature())
		}
		if h.RoadRange[0] > h.Road || h.RoadRange[1] < h.Road || h.GripRange[0] > h.Grip || h.GripRange[1] < h.Grip {
			t.Errorf("hour %d lies outside its range: %+v", i, h)
		}
	}
	if sum /= 25; sum > 1.5 {
		t.Errorf("off by %.2f °C on average", sum)
	}
	if a, b := spread(f.Hours[2]), spread(f.Hours[12]); a >= b {
		t.Errorf("it is as sure of hour 12 (%.1f) as of hour 2 (%.1f)", b, a)
	}

	// The next one builds on this one, and needs only the readings since.
	b, _ := json.Marshal(f.Memory)
	var m Memory
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	later := now.Add(time.Hour)
	seen, truth = w.readings(later, 1)
	for seen[0].Time.Before(m.At) {
		seen = seen[1:]
	}
	short, err := Make(Input{Road: halifax, Now: later, Readings: seen, Weather: w.ahead(later), Before: &m})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 7 {
		if off := short.Hours[i].Road - truth[i].Temperature(); math.Abs(off) > 1 {
			t.Errorf("from memory, hour %d: off by %.1f °C", i, off)
		}
	}
}

func spread(h Hour) float64 { return h.RoadRange[1] - h.RoadRange[0] }

func TestWetRoadFreezes(t *testing.T) {
	// Rain until now, then it clears and cools: the wet road freezes at night.
	now := time.Date(2026, 1, 15, 21, 0, 0, 0, time.UTC)
	w := world{halifax, func(t time.Time) Weather {
		x := Weather{Time: t, Air: 3, Dew: 2, Wind: 3, Cloud: 1, Precip: 1}
		if h := t.Sub(now).Hours(); h > 0 {
			x = Weather{Time: t, Air: max(3-h, -6), Dew: max(1-h, -8), Wind: 2, Cloud: max(1-h/2, 0.1)}
		}
		x.Solar = ptr(ClearSky(halifax.Lat, halifax.Lon, t) * cloudCut(x.Cloud))
		return x
	}, 0}
	seen, _ := w.readings(now, 3)
	f, err := Make(Input{Road: halifax, Now: now, Readings: seen, Weather: w.ahead(now)})
	if err != nil {
		t.Fatal(err)
	}
	if f.Hours[0].Condition != Wet || f.Hours[0].Ice > 0.1 {
		t.Errorf("now: %+v", f.Hours[0])
	}
	icy := 0
	for i, h := range f.Hours {
		if icy == 0 && h.Condition == Ice {
			icy = i
		}
	}
	if icy < 1 || icy > 8 {
		t.Fatalf("ice after %d hours", icy)
	}
	h := f.Hours[icy+1]
	if h.Ice < 0.5 || h.Grip > 0.4 || h.Reason != "freezes" {
		t.Errorf("when icy: %+v", h)
	}

	// The same with enough salt stays wet for longer.
	for i := range seen {
		seen[i].FreezesAt = ptr(-9)
	}
	salted, err := Make(Input{Road: halifax, Now: now, Readings: seen, Weather: w.ahead(now)})
	if err != nil {
		t.Fatal(err)
	}
	if h := salted.Hours[icy+1]; Slippery(h.Condition) {
		t.Errorf("salted road: %+v", h)
	}
}

func TestSnowAndFrost(t *testing.T) {
	now := time.Date(2026, 1, 15, 21, 0, 0, 0, time.UTC)
	snow := world{halifax, func(t time.Time) Weather {
		x := Weather{Time: t, Air: -4, Dew: -5, Wind: 3, Cloud: 1, Solar: ptr(0)}
		if h := t.Sub(now).Hours(); h > 5 && h < 9 {
			x.Precip = 1.5
		}
		return x
	}, 0}
	seen, _ := snow.readings(now, -3)
	f, err := Make(Input{Road: halifax, Now: now, Readings: seen, Weather: snow.ahead(now)})
	if err != nil {
		t.Fatal(err)
	}
	if h := f.Hours[4]; h.Condition != Dry || h.Grip != bestGrip {
		t.Errorf("before the snow: %+v", h)
	}
	if h := f.Hours[8]; h.Condition != Snow || h.Grip > 0.45 || h.Reason != "snow" || h.Ice < 0.9 {
		t.Errorf("in the snow: %+v", h)
	}

	// A clear calm night with moist air: the road gets colder than the dew
	// point and frost settles.
	frost := world{halifax, day(-1, 2, -1.8, 0, 1.5), 0}
	seen, _ = frost.readings(now, -2)
	f, err = Make(Input{Road: halifax, Now: now, Readings: seen, Weather: frost.ahead(now)})
	if err != nil {
		t.Fatal(err)
	}
	if h := f.Hours[9]; !Slippery(h.Condition) || h.Road > h.Dew {
		t.Errorf("no frost: %+v", h)
	}
}

func TestMeasuredGrip(t *testing.T) {
	now := time.Date(2026, 1, 15, 21, 0, 0, 0, time.UTC)
	w := world{halifax, func(t time.Time) Weather {
		return Weather{Time: t, Air: -8, Dew: -10, Wind: 3, Cloud: 0.8, Solar: ptr(0)}
	}, 0}
	seen, _ := w.readings(now, -8)
	for i := range seen {
		seen[i].Condition, seen[i].Depth = Ice, ptr(0.3)
	}
	est, err := Make(Input{Road: halifax, Now: now, Readings: seen, Weather: w.ahead(now)})
	if err != nil {
		t.Fatal(err)
	}
	seen[len(seen)-1].Grip = ptr(0.45) // sanded, which only the sensor knows
	got, err := Make(Input{Road: halifax, Now: now, Readings: seen, Weather: w.ahead(now)})
	if err != nil {
		t.Fatal(err)
	}
	if est.Measured || !got.Measured {
		t.Error("says the wrong thing about where the grip comes from")
	}
	if h := got.Hours[0]; h.Grip != 0.45 || h.GripRange != [2]float64{0.45, 0.45} {
		t.Errorf("starts at %v %v", h.Grip, h.GripRange)
	}
	if a, b := got.Hours[1].Grip-est.Hours[1].Grip, got.Hours[10].Grip-est.Hours[10].Grip; a < 0.08 || b > 0.03 {
		t.Errorf("the measured grip counts %v after 1 hour, %v after 10", a, b)
	}
}

func TestGrip(t *testing.T) {
	for _, c := range []struct {
		on       Surface
		at       float64
		cond     string
		low, top float64
	}{
		{Surface{}, 5, Dry, 0.82, 0.82},
		{Surface{Water: 0.1}, 5, Moist, 0.75, 0.82},
		{Surface{Water: 1}, 5, Wet, 0.6, 0.75},
		{Surface{Ice: 0.5}, -1, Ice, 0.1, 0.25},
		{Surface{Ice: 0.5}, -12, Ice, 0.2, 0.32},
		{Surface{Snow: 2}, -5, Snow, 0.3, 0.42},
		{Surface{Snow: 2, Water: 1}, 0, Slush, 0.25, 0.4},
		{Surface{Frost: 0.05}, -3, Frost, 0.45, 0.65},
	} {
		if got := c.on.Condition(); got != c.cond {
			t.Errorf("%+v is %s, want %s", c.on, got, c.cond)
		}
		if got := c.on.Grip(c.at); got < c.low || got > c.top {
			t.Errorf("%+v at %v °C: grip %.2f, want %v to %v", c.on, c.at, got, c.low, c.top)
		}
	}
	last := 1.0
	for mm := 0.0; mm < 3; mm += 0.05 {
		g := Surface{Ice: mm}.Grip(-2)
		if g > last {
			t.Fatalf("more ice, more grip at %v mm", mm)
		}
		last = g
	}
}

func TestStationAlone(t *testing.T) {
	now := time.Date(2026, 1, 15, 20, 0, 0, 0, time.UTC)
	w := world{halifax, day(1, 4, -3, 0.3, 3), 0}
	seen, truth := w.readings(now, 1)
	f, err := Make(Input{Road: halifax, Now: now, Readings: seen})
	if err != nil {
		t.Fatal(err)
	}
	// The weather repeats itself here, so this must do well too, but it does not know that.
	for i, h := range f.Hours {
		if off := h.Road - truth[i].Temperature(); math.Abs(off) > 2 {
			t.Errorf("hour %d off by %.1f °C", i, off)
		}
	}
	told, err := Make(Input{Road: halifax, Now: now, Readings: seen, Weather: w.ahead(now)})
	if err != nil {
		t.Fatal(err)
	}
	if spread(f.Hours[12]) <= spread(told.Hours[12]) {
		t.Error("the station alone is as sure as with a weather forecast")
	}
}

func TestNoForecast(t *testing.T) {
	now := time.Date(2026, 1, 15, 20, 0, 0, 0, time.UTC)
	w := world{halifax, day(1, 4, -3, 0.3, 3), 0}
	seen, _ := w.readings(now, 1)
	if _, err := Make(Input{Road: halifax, Now: now.Add(3 * time.Hour), Readings: seen}); err != ErrNoRoad {
		t.Errorf("old readings: %v", err)
	}
	if _, err := Make(Input{Road: halifax, Now: now, Readings: seen, Weather: w.ahead(now)[:10]}); err != ErrNoWeather {
		t.Errorf("short weather: %v", err)
	}
	seen[len(seen)-1].Air = nil
	for i := range seen {
		seen[i].Dew = nil
	}
	if _, err := Make(Input{Road: halifax, Now: now, Readings: seen}); err != ErrNoAir {
		t.Errorf("no humidity: %v", err)
	}
}

func BenchmarkMake(b *testing.B) {
	now := time.Date(2026, 1, 15, 20, 0, 0, 0, time.UTC)
	w := world{halifax, day(1, 4, -3, 0.3, 3), 0}
	seen, _ := w.readings(now, 1)
	ahead := w.ahead(now)
	for b.Loop() {
		if _, err := Make(Input{Road: halifax, Now: now, Readings: seen, Weather: ahead}); err != nil {
			b.Fatal(err)
		}
	}
}
