package farm

import (
	"math"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

// Example 37 of FAO-56: tomatoes that get no water for ten days.
func TestStress(t *testing.T) {
	short, ks, used := 55.0, 0.0, 0.0
	for day := range 10 {
		short, ks, used, _ = step(short, 0, 0, 6, 64, 160)
		if day < 2 && (ks != 1 || used != 6) {
			t.Errorf("day %d: %g", day+1, ks)
		}
	}
	near(t, "held back on day 10", ks, 0.62, 0.005)
	near(t, "used on day 10", used, 3.7, 0.05)
	near(t, "short after day 10", short, 104.5, 0.1)
}

// Example 38: beans on sandy soil, watered on days 1 and 10, with rain on
// day 6. The paper rounds each line to whole mm.
func TestBalance(t *testing.T) {
	short := 23.0
	for i, d := range []struct{ rain, water, use, limit, drained, end float64 }{
		{0, 40, 5.5, 23, 17, 5}, {0, 0, 6.1, 24, 0, 12}, {0, 0, 4.0, 24, 0, 16}, {0, 0, 2.9, 25, 0, 18}, {0, 0, 2.5, 25, 0, 21},
		{6, 0, 2.7, 26, 0, 18}, {0, 0, 4.7, 26, 0, 22}, {0, 0, 2.8, 26, 0, 25}, {0, 0, 2.2, 27, 0, 27}, {0, 27, 6.3, 27, 0, 6},
	} {
		end, ks, used, drained := step(short, d.rain, d.water, d.use, d.limit, d.limit/0.6)
		near(t, "short in the evening", end, d.end, 1)
		near(t, "drained", drained, d.drained, 0.01)
		if ks != 1 || used != d.use {
			t.Errorf("day %d: held back by %g, used %g", i+1, ks, used)
		}
		short = end
	}
	// Water that is missing cannot be more than what the roots reach.
	if end, _, _, _ := step(39, 0, 0, 50, 5, 40); end > 40 {
		t.Error(end)
	}
}

// Example 36: what the soil holds for the roots of two crops.
func TestAllowed(t *testing.T) {
	near(t, "maize", allowed(0.55, 5)*204, 112, 0.5)
	near(t, "onion", allowed(0.30, 5)*36, 11, 0.5)
	near(t, "in a hot week", allowed(0.55, 10), 0.35, 0.001)
	near(t, "never less than", allowed(0.2, 14), 0.1, 0)
}

func TestCropUse(t *testing.T) {
	c := needs["potato"]
	for _, x := range []struct {
		day      int
		kc, root float64
		over     bool
	}{{0, 0.5, 0.2, false}, {24, 0.5, 0.2873, false}, {40, 0.5 + 0.65/2, 0.3454, false}, {55, 1.15, 0.4, false}, {99, 1.15, 0.4, false}, {115, 0.95, 0.4, false}, {130, 0.75, 0.4, true}} {
		kc, root, over := c.at(x.day)
		near(t, "kc", kc, x.kc, 0.001)
		near(t, "root", root, x.root, 0.001)
		if over != x.over {
			t.Errorf("day %d: over %v", x.day, over)
		}
	}
	if _, root, _ := needs["apple"].at(0); root != 1 {
		t.Error("the roots of a tree are there from the start:", root)
	}
	for _, c := range Crops {
		if n := c.Water; n == nil || n.Root < 0.2 || n.Share < 0.2 || n.Share > 0.6 || n.Days[0] < 1 {
			t.Errorf("%s: %+v", c.ID, n)
		}
	}
}

// season makes days with the same weather and no rain, some of them to come.
func season(from string, n int, today string) (out []Day) {
	t, _ := time.Parse(time.DateOnly, from)
	for i := range n {
		d := Day{Day: t.AddDate(0, 0, i).Format(time.DateOnly)}
		a := Air{Low: p(12), High: p(25), Dew: p(11), Wind: p(2), Sun: p(23), Rain: p(0)}
		if d.Day <= today {
			d.Low, d.High, d.Hours, d.Seen = p(12), p(25), 24, &Air{Dew: a.Dew, Wind: a.Wind, Sun: a.Sun, Rain: p(0)}
		}
		d.Ahead = &a
		out = append(out, d)
	}
	return out
}

func potato(t *testing.T, more func(*Water)) Water {
	t.Helper()
	w := Water{Enabled: true, Start: "2026-05-10", Full: "2026-07-10", Soil: "sandy-loam", Rate: 6, Use: 80, WindAt: 2}
	if more != nil {
		more(&w)
	}
	c, _ := CropOf("potato")
	if err := w.check(c, true); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestAdvice(t *testing.T) {
	w := potato(t, nil)
	const today = "2026-07-12"
	advise := func(w Water, days []Day) (*Advice, []WaterDay) {
		t.Helper()
		list, missing := w.Count(days, "potato", 45, today, true)
		dry, _ := w.Count(days, "potato", 45, today, false)
		if missing != 0 || len(list) != len(dry) || len(list) == 0 {
			t.Fatal(missing, len(list), len(dry))
		}
		return w.Advise(list, dry, today), list
	}
	days := season("2026-07-10", 9, today)
	a, list := advise(w, days)
	// Some 5 mm a day of the 52 that the roots reach, of which a third may go.
	if len(list) != 9 || !list[8].Ahead || list[2].Ahead || list[0].From != FromStation || list[8].From != FromForecast || list[0].Used < 4 || list[0].Used > 7 || math.Abs(list[0].Holds-52) > 0.01 {
		t.Fatalf("%+v", list)
	}
	if a.Need != Tonight || a.On != today || a.Net < 13 || a.Net > 20 || a.Give <= a.Net || a.Minutes < 150 || a.Minutes > 260 || a.Until != "2026-07-18" {
		t.Fatalf("%+v %+v", a, list)
	}
	near(t, "minutes", a.Minutes, a.Give*10, 1)

	// Rain that comes tomorrow puts it off, and what if it does not is said.
	days[3].Ahead = &Air{Low: p(12), High: p(18), Dew: p(11), Wind: p(2), Sun: p(5), Rain: p(25), Source: "global"}
	if a, _ := advise(w, days); a.Need != Soon || a.On <= "2026-07-13" || a.Dry == "" || a.Dry > a.On || a.Rain != 25 {
		t.Errorf("%+v", a)
	}
	days = season("2026-07-10", 9, today)
	// Water that was given counts, less what is lost.
	days[2].Water = p(25)
	if a, l := advise(w, days); a.Need != Soon || l[2].Short >= 10 {
		t.Errorf("%+v %+v", a, l[2])
	}
	// A longest time for the valve.
	short := w
	short.Most = 60
	days = season("2026-07-10", 9, today)
	if a, _ := advise(short, days); !a.Capped || a.Minutes != 60 || a.Give != 6 {
		t.Errorf("%+v", a)
	}
	// Forgotten for days, the crop suffers.
	w.Short = 20
	if a, l := advise(w, days); a.Need != Overdue || l[1].Ks >= 1 {
		t.Errorf("%+v", a)
	}
	// Late in the year there is nothing more to water.
	w.Start = "2026-02-01"
	if a, _ := advise(w, days); a.Need != NoSeason {
		t.Errorf("%+v", a)
	}
}

func TestCountGaps(t *testing.T) {
	w := potato(t, nil)
	days := season("2026-07-10", 6, "2026-07-13")
	days = append(days[:1], days[2:]...) // nothing about the 11th
	days[1].Seen.Rain, days[1].Ahead.Rain, days[1].Hand = p(3), p(9), p(12)
	list, missing := w.Count(days, "potato", 45, "2026-07-13", true)
	if missing != 1 || list[1].From != FromGuess || list[1].ETo != list[0].ETo || list[2].Rain != 12 || !list[2].ByHand {
		t.Errorf("%d %+v", missing, list)
	}
	days[1].Hand, days[1].Seen.Rain = nil, nil
	if list, _ := w.Count(days, "potato", 45, "2026-07-13", true); list[2].Rain != 9 || !list[2].NoGauge {
		t.Errorf("%+v", list[2])
	}
	if list, _ := w.Count(nil, "potato", 45, "2026-07-01", true); list != nil {
		t.Error("the count has not begun", list)
	}
	// With a probe there is something to compare it with.
	days[0].Seen.Soil = p(18)
	if list, _ := w.Count(days, "potato", 45, "2026-07-13", true); !list[0].Probe || math.Abs(list[0].Soil-20) > 0.01 {
		t.Errorf("%+v", list[0])
	}
}

func TestAirOf(t *testing.T) {
	zone, _ := time.LoadLocation("America/Halifax")
	from := time.Date(2026, 7, 10, 0, 0, 0, 0, zone)
	var hours []roadcast.Weather
	for at := from.Add(-2 * time.Hour); !at.After(from.Add(50 * time.Hour)); at = at.Add(time.Hour) {
		h := at.In(zone).Hour()
		x := roadcast.Weather{Time: at.UTC(), Air: 15 - 5*math.Cos(2*math.Pi*float64(h-3)/24), Dew: 9, Wind: 4, Cloud: 0.5}
		if at.After(from) && !at.After(from.Add(6*time.Hour)) {
			x.Precip = 2
		}
		hours = append(hours, x)
	}
	days, rest := AirOf(hours, zone, 45, "own", from.AddDate(0, 0, 5))
	if rest != nil {
		t.Error(rest)
	}
	a, ok := days["2026-07-10"]
	if len(days) != 2 || !ok || *a.Low != 10 || *a.High != 20 || *a.Rain != 12 || *a.Dew != 9 || *a.Wind != 3 || *a.Sun < 18 || *a.Sun > 22 || a.Source != "own" {
		t.Fatalf("%+v", days)
	}
	// Every three hours will do.
	var few []roadcast.Weather
	for i := 0; i < len(hours); i += 3 {
		few = append(few, hours[i])
	}
	if all, _ := AirOf(few, zone, 45, "own", from); all["2026-07-10"].Low == nil || math.Abs(*all["2026-07-10"].Low-10) > 0.6 || math.Abs(*all["2026-07-10"].High-20) > 0.6 {
		t.Errorf("%+v", all)
	}
	// What is left of today counts too, without the sun that has shone.
	if all, rest := AirOf(hours[10:], zone, 45, "own", from.Add(9*time.Hour)); len(all) != 1 || rest == nil || rest.Sun != nil || *rest.High != 20 {
		t.Errorf("%+v %+v", all, rest)
	}
	if all, _ := AirOf(nil, zone, 45, "own", from); len(all) != 0 {
		t.Error(all)
	}
}

func TestWaterSetup(t *testing.T) {
	good := func(s string) Setup {
		t.Helper()
		x, err := ParseSetup([]byte(s))
		if err != nil {
			t.Fatal(s, err)
		}
		return x
	}
	x := good(`{"enabled": true, "crop": "potato", "water": {"enabled": true, "start": "2026-05-10", "soil": "sandy-loam", "valve": "x", "rate": 5}}`)
	if x.Water.Param != "seconds" || x.Water.Use != 75 || x.Water.Most != usualWater || x.Water.First() != "2026-05-10" {
		t.Errorf("%+v", x.Water)
	}
	good(`{"crop": "other", "water": {"enabled": true, "start": "2026-05-10", "kc": [0.3, 1, 0.5], "root": 0.5, "share": 0.4, "days": [20, 30, 40, 20]}}`)
	good(`{"crop": "potato", "water": {"enabled": false}}`)
	for _, s := range []string{`{"enabled": true}`, `{"enabled": true, "start": "2026-05-10", "soil": "moon"}`, `{"enabled": true, "start": "2026-05-10", "valve": "x"}`,
		`{"enabled": true, "start": "2026-05-10", "most": 2000}`, `{"enabled": true, "start": "2026-05-10", "meter": "x"}`, `{"enabled": true, "start": "2026-05-10", "days": [1, 1, 1, 1]}`} {
		if _, err := ParseSetup([]byte(`{"crop": "potato", "water": ` + s + `}`)); err == nil {
			t.Error("passes:", s)
		}
	}
	if _, err := ParseSetup([]byte(`{"crop": "other", "water": {"enabled": true, "start": "2026-05-10"}}`)); err == nil {
		t.Error("an unknown crop needs values of its own")
	}
}
