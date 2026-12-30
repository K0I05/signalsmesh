package farm

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

func near(t *testing.T, what string, got, want, by float64) {
	t.Helper()
	if math.Abs(got-want) > by || math.IsNaN(got) {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

func p(v float64) *float64 { return &v }

func TestDegrees(t *testing.T) {
	deg := func(method string, low, high, base float64, limit *float64) float64 {
		v, err := Degrees(method, low, high, base, limit)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	// Corn with 86 and 50 °F: a day of 45 to 90 °F counts 18 °F.
	near(t, "limited", deg(Limited, (45-32)/1.8, (90-32)/1.8, 10, p(30)), 10, 1e-9)
	near(t, "limited, hot night", deg(Limited, 31, 35, 10, p(30)), 20, 1e-9)
	near(t, "limited, cold day", deg(Limited, 1, 8, 10, p(30)), 0, 1e-9)
	near(t, "sine over the base", deg(Sine, 12, 20, 10, nil), 6, 1e-9)
	near(t, "sine under it", deg(Sine, 1, 9, 10, nil), 0, 0)
	near(t, "sine around it", deg(Sine, 0, 20, 10, nil), 10/math.Pi, 1e-9)
	near(t, "sine with a cap", deg(Sine, 20, 40, 10, p(30)), 20-10/math.Pi, 1e-9)
	if _, err := Degrees("best", 1, 2, 3, nil); err == nil {
		t.Error("an unknown method")
	}
}

func TestSum(t *testing.T) {
	s, err := ParseSetup(json.RawMessage(`{"enabled": true, "since": "2026-05-01", "base": 5}`))
	if err != nil {
		t.Fatal(err)
	}
	day := func(name string, low, high float64, hours int) Day {
		return Day{Day: name, Low: &low, High: &high, Hours: hours}
	}
	days := []Day{day("2026-04-30", 10, 20, 24), day("2026-05-02", 5, 15, 24), day("2026-05-03", 5, 15, 6), {Day: "2026-05-04"}, day("2026-05-06", 7, 13, 9)}
	// 1 and 5 May are not there, 3 has too little and 4 nothing.
	if n := Sum(days, s, "2026-05-06"); n != 4 {
		t.Error("missing", n)
	}
	if days[0].Total != nil || *days[1].Total != 5 || !days[2].Missing || *days[4].Total != 10 {
		t.Errorf("%+v", days)
	}
	if NightOf(time.Date(2026, 5, 31, 12, 0, 0, 0, time.UTC)) != "2026-06-01" || NightOf(time.Date(2026, 5, 31, 11, 59, 0, 0, time.UTC)) != "2026-05-31" {
		t.Error("nights")
	}
	list := []Day{{Day: "2026-05-01", Said: p(1), Raw: p(3), Night: p(0)}, {Day: "2026-05-02", Said: p(-1), Raw: p(1), Night: p(0)}, {Day: "2026-05-03", Said: p(9), Raw: p(9), Night: p(0)}}
	if g := ScoreOf(list, "2026-05-03"); g == nil || *g != (Score{Nights: 2, Off: 1, Raw: 2}) {
		t.Error(g)
	}
}

func TestCrops(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range Crops {
		if seen[c.ID] || c.ID == Other || c.Source == "" || c.URL == "" {
			t.Error(c.ID)
		}
		seen[c.ID] = true
		stages := map[string]bool{}
		for _, s := range c.Stages {
			if stages[s.ID] || s.Some != nil && s.Most != nil && *s.Most >= *s.Some || s.Some == nil && s.Most != nil {
				t.Error(c.ID, s.ID)
			}
			stages[s.ID] = true
		}
		if len(c.Stages) == 0 {
			continue // only its water is known
		}
		if _, err := ParseSetup(json.RawMessage(`{"enabled": true, "crop": "` + c.ID + `", "stage": "` + c.Stages[1].ID + `"}`)); err != nil {
			t.Error(err)
		}
	}
	apple, _ := CropOf("apple")
	bloom, _ := apple.Stage("full-bloom")
	if *bloom.Some != -2.2 || *bloom.Most != -3.9 {
		t.Error(*bloom.Some, *bloom.Most)
	}
}

func TestSetup(t *testing.T) {
	for _, bad := range []string{`[]`, `{"crop": "rice"}`, `{"crop": "apple", "stage": "bloom"}`, `{"tz": "Halifax"}`, `{"since": "May"}`, `{"some": -2, "most": -1}`,
		`{"low": 20}`, `{"method": "best"}`, `{"base": 90}`, `{"weather": "airport"}`} {
		if _, err := ParseSetup(json.RawMessage(bad)); err == nil {
			t.Error(bad)
		}
	}
	s, err := ParseSetup(json.RawMessage(`{"crop": "corn", "stage": "sown"}`))
	if err != nil || s.Method != Limited || *s.Base != 10 || *s.Cap != 30 || s.Limits().Some != nil {
		t.Errorf("%+v, %v", s, err)
	}
	s, _ = ParseSetup(json.RawMessage(`{"crop": "apple", "stage": "full-bloom", "some": -1}`))
	if l := s.Limits(); *l.Some != -1 || l.Most != nil {
		t.Errorf("%+v", l)
	}
	square := [][2]float64{{45, -64}, {45, -63.99}, {45.01, -63.99}, {45.01, -64}}
	lat, lon := Middle(square)
	near(t, "hectares", Hectares(square), 87.4, 0.1) // 1112 m by 786 m
	near(t, "lat", lat, 45.005, 1e-6)
	near(t, "lon", lon, -63.995, 1e-6)
	for _, bad := range []string{`"north"`, `[[1, 2], [3, 4]]`, `[[1, 2], [3, 4], [95, 3]]`} {
		if _, err := ParseArea(json.RawMessage(bad)); err == nil {
			t.Error(bad)
		}
	}
}

// clear is a night in May in Nova Scotia: 9 °C at eight in the evening, and
// 1 °C at sunrise.
func clear(from time.Time) (list []roadcast.Weather) {
	for h := range 31 {
		at := from.Add(time.Duration(h) * time.Hour)
		air := 9 - 0.8*float64(h)
		if h > 10 {
			air = 1 + 1.5*float64(h-10)
		}
		list = append(list, roadcast.Weather{Time: at, Air: air, Dew: -3, Wind: 1})
	}
	return list
}

func TestOutlook(t *testing.T) {
	evening := time.Date(2026, 5, 20, 23, 0, 0, 0, time.UTC)
	in := Input{Now: evening, Lat: 45.1, Lon: -64.5, Weather: clear(evening), Limits: Limits{Some: p(-2.2), Most: p(-3.9)}}
	o, err := Make(in)
	if err != nil {
		t.Fatal(err)
	}
	if o.Low != 1 || o.Raw != 1 || o.Level != None || len(o.Hours) != Ahead+1 || !o.LowAt.Equal(evening.Add(10*time.Hour)) || o.From != nil {
		t.Errorf("%+v", o)
	}
	if o.Wet >= o.Low || o.Wet < -3 {
		t.Error("wet bulb", o.Wet)
	}

	// Low ground, and nights that were 2 °C colder than their forecast.
	in.Low = 2
	in.Nights = []Night{{3, 1}, {5, 3}, {4, 2}, {2, 0}, {1, -1}, {2, 0}}
	o, _ = Make(in)
	near(t, "learned", o.Learned, -1.5, 0.01)
	near(t, "station", o.Station, -0.4, 0.15)
	near(t, "low", o.Low, -2.4, 0.15)
	if o.Level != Warning || o.From == nil || !o.Until.After(*o.From) || o.Under <= 0 || o.Sprinkle == nil || !o.Sprinkle.Before(*o.From) {
		t.Errorf("%+v", o)
	}
	if said, raw := o.Lowest(evening.Add(5 * time.Hour)); raw != 5 || said >= 5 || said < 3 {
		t.Error(said, raw)
	}

	// What the station measures now counts for some hours.
	in.Nights, in.Low = nil, 0
	in.Readings = []Reading{{Time: evening.Add(-30 * time.Minute), Air: 6}, {Time: evening, Air: 6}}
	o, _ = Make(in)
	near(t, "offset", o.Offset, -3, 0.01)
	near(t, "first hour", o.Hours[0].Air, 6, 0.01)
	near(t, "the end of the night", o.Hours[10].Air, 0.9, 0.05)

	// Wind and clouds keep low ground as warm as the rest.
	in.Readings, in.Low = nil, 3
	for i := range in.Weather {
		in.Weather[i].Wind, in.Weather[i].Cloud = 5, 1
	}
	if o, _ = Make(in); o.Low != 1 {
		t.Error(o.Low)
	}
	in.Weather = in.Weather[:20]
	if _, err := Make(in); err == nil {
		t.Error("a forecast that is too short")
	}
}

func TestLevel(t *testing.T) {
	l := Limits{Some: p(-2), Most: p(-4)}
	for _, x := range []struct {
		low          float64
		before, want int
	}{{1, 0, None}, {0, 0, Advisory}, {-2, 0, Warning}, {-4, 0, Severe}, {-1.8, Warning, Warning}, {-1.5, Warning, Advisory}, {0.3, Severe, Advisory}, {0.5, Severe, None}} {
		if got := LevelAt(x.low, l, Near, x.before); got != x.want {
			t.Errorf("%+v: %d", x, got)
		}
	}
	if LevelAt(-20, Limits{}, Near, Severe) != None {
		t.Error("a crop that needs no watch")
	}
}
