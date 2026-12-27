package roadcast

import (
	"testing"
	"time"
)

func TestCare(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seen := func(from time.Time, hours int, road float64, condition string) (out []Reading) {
		for i := range hours * 6 {
			out = append(out, Reading{Time: from.Add(time.Duration(i) * 10 * time.Minute), Road: ptr(road), Condition: condition})
		}
		return out
	}
	first := Care{}.Crew()
	if first <= 0 || first >= 1 {
		t.Errorf("knowing nothing: %.2f", first)
	}
	wet := Care{}.Learn(seen(from, 72, -4, Wet))
	icy := Care{}.Learn(seen(from, 72, -4, Ice))
	if wet.Crew() < 0.8 || icy.Crew() > 0.2 {
		t.Errorf("wet at -4 °C %.2f, icy %.2f", wet.Crew(), icy.Crew())
	}
	if wet.Learn(seen(from, 72, -4, Wet)) != wet {
		t.Error("the same readings count twice")
	}
	for _, x := range [][]Reading{seen(from, 72, 2, Wet), seen(from, 72, -4, Dry), seen(from, 72, -4, "")} {
		if c := (Care{}).Learn(x).Crew(); c != first {
			t.Errorf("%q at %.0f °C says nothing about the crew, but: %.2f", x[0].Condition, *x[0].Road, c)
		}
	}
	// A road that is no longer looked after.
	if c := wet.Learn(seen(from.AddDate(0, 0, 40), 48, -4, Snow)).Crew(); c > 0.4 {
		t.Errorf("after two days of snow: %.2f", c)
	}
	// One reading after a long gap is not weeks of it.
	if c := wet.Learn(seen(from.AddDate(0, 0, 5), 1, -4, Snow)[:1]); c.Icy > 1 {
		t.Errorf("one reading counts for %.1f h", c.Icy)
	}
}

func TestSaltedRoad(t *testing.T) {
	now := time.Date(2026, 1, 15, 21, 0, 0, 0, time.UTC)
	w := world{halifax, func(t time.Time) Weather {
		x := Weather{Time: t, Air: -4, Dew: -5, Wind: 3, Cloud: 1, Solar: ptr(0)}
		if h := t.Sub(now).Hours(); h > 5 && h < 8 {
			x.Precip = 0.5
		}
		return x
	}, 0}
	seen, _ := w.readings(now, -3)
	at := func(crew float64, before *Memory, cold float64) *Forecast {
		road := halifax
		road.Crew = crew
		ahead := w.ahead(now)
		for i := range ahead {
			ahead[i].Air, ahead[i].Dew = ahead[i].Air-cold, ahead[i].Dew-cold
		}
		f, err := Make(Input{Road: road, Now: now, Readings: seen, Weather: ahead, Before: before})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	// Some light snow freezes on a road that nobody looks after.
	if h := at(0, nil, 0).Hours[10]; !Slippery(h.Condition) || h.Unsalted != "" {
		t.Errorf("not salted: %+v", h)
	}
	salted := at(1, nil, 0)
	if h := salted.Hours[10]; Slippery(h.Condition) || !Slippery(h.Unsalted) || h.Ice > 0.5 {
		t.Errorf("salted: %+v", h)
	}
	if h := salted.Hours[3]; h.Unsalted != "" {
		t.Errorf("before the snow: %+v", h)
	}
	// What the station saw before counts, also when its state is too old.
	known := &Memory{At: now.AddDate(0, 0, -2), Care: Care{At: now.AddDate(0, 0, -3), Open: 100}}
	if h := at(Learned, known, 0).Hours[10]; Slippery(h.Condition) {
		t.Errorf("salted as learned: %+v", h)
	}
	known.Care.Open, known.Care.Icy = 0, 100
	f := at(Learned, known, 0)
	if h := f.Hours[10]; !Slippery(h.Condition) {
		t.Errorf("not salted as learned: %+v", h)
	}
	if f.Memory.Care.Icy < 50 {
		t.Errorf("forgotten: %+v", f.Memory.Care)
	}
	// Salt does nothing in deep cold.
	if h := at(1, nil, 18).Hours[10]; !Slippery(h.Condition) {
		t.Errorf("salted at %.0f °C: %+v", h.Road, h)
	}
}
