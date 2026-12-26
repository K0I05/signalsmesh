package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func compileLevels(t *testing.T, levels string) (*calculation, error) {
	t.Helper()
	return CompileCalc([]byte(`{"kind":"levels","source":{"labels":{"k":"x"}},"levels":` + levels + `}`))
}

const gusts = `{"value":"gust","stream":"wind_level","raiseAfter":"1m","clearAfter":"10m",
	"steps":[{"name":"advisory","at":15,"clear":13},{"name":"warning","at":25,"clear":21}]}`

func TestLevelSteps(t *testing.T) {
	type reading struct {
		minute int
		value  float64
		want   int
	}
	for name, c := range map[string]struct {
		levels   string
		readings []reading
	}{
		"a gust must last":                          {gusts, []reading{{0, 5, 0}, {1, 16, 0}, {2, 14, 0}, {3, 16, 0}, {4, 15, 1}}},
		"straight to a warning and back to nothing": {gusts, []reading{{0, 30, 0}, {1, 30, 2}, {2, 5, 2}, {11, 5, 2}, {12, 5, 0}}},
		"down one level at a time":                  {gusts, []reading{{0, 30, 0}, {1, 30, 2}, {2, 18, 2}, {12, 18, 1}, {13, 12, 1}, {23, 12, 0}}},
		"between the limits nothing changes":        {gusts, []reading{{0, 30, 0}, {1, 30, 2}, {2, 24, 2}, {60, 21, 2}, {61, 20.9, 2}, {71, 20.9, 1}}},
		"the wait starts again":                     {gusts, []reading{{0, 30, 0}, {1, 30, 2}, {2, 10, 2}, {11, 22, 2}, {12, 10, 2}, {21, 10, 2}, {22, 10, 0}}},
		"low values, at once": {`{"value":"m","stream":"v","below":true,"steps":[{"name":"a","at":500,"clear":600},{"name":"b","at":200,"clear":300}]}`,
			[]reading{{0, 900, 0}, {1, 500, 1}, {2, 550, 1}, {3, 150, 2}, {4, 300, 2}, {5, 301, 1}, {6, 601, 0}}},
		"one limit": {`{"value":"m","stream":"v","steps":[{"name":"a","at":1}]}`, []reading{{0, 0, 0}, {1, 1, 1}, {2, 0, 0}}},
	} {
		calc, err := compileLevels(t, c.levels)
		if err != nil {
			t.Fatal(name, err)
		}
		var st levelState
		start := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
		for _, r := range c.readings {
			// Taking the same value in twice, as after a failure, changes nothing.
			for range 2 {
				if got := calc.spec.Levels.step(&st, r.value, start.Add(time.Duration(r.minute)*time.Minute)); got != r.want {
					t.Errorf("%s: minute %d, value %v: level %d, want %d", name, r.minute, r.value, got, r.want)
				}
			}
		}
	}
}

func TestLevelsSpec(t *testing.T) {
	for want, levels := range map[string]string{
		"needs at":          `{"value":"v","stream":"l","steps":[{"name":"a"}]}`,
		"safe side":         `{"value":"v","stream":"l","steps":[{"name":"a","at":5,"clear":6}]}`,
		"more severe value": `{"value":"v","stream":"l","steps":[{"name":"a","at":5},{"name":"b","at":5}]}`,
		"less severe value": `{"value":"v","stream":"l","steps":[{"name":"a","at":5},{"name":"b","at":9,"clear":4}]}`,
		"name of its own":   `{"value":"v","stream":"l","steps":[{"name":"none","at":5}]}`,
		"give 1 to":         `{"value":"v","stream":"l","steps":[]}`,
		"levels.stream":     `{"value":"v","steps":[{"name":"a","at":5}]}`,
		"value:":            `{"value":"v +","stream":"l","steps":[{"name":"a","at":5}]}`,
		"result itself":     `{"value":"l","stream":"l","steps":[{"name":"a","at":5}]}`,
		"nothing starts":    `{"value":"1","stream":"l","steps":[{"name":"a","at":5}]}`,
		"between 0 and 24h": `{"value":"v","stream":"l","clearAfter":"25h","steps":[{"name":"a","at":5}]}`,
	} {
		if _, err := compileLevels(t, levels); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	if _, err := CompileCalc([]byte(`{"source":{"labels":{"k":"x"}},"outputs":[{"stream":"a","expr":"b"}],"levels":` + gusts + `}`)); err == nil {
		t.Error("levels on a formula were accepted")
	}
}

func TestLevels(t *testing.T) {
	f := newFixture(t, "engine_levels")
	d := f.device("mast", map[string]string{"k": "x"})
	id := f.calc("wind", `{"kind":"levels","source":{"labels":{"k":"x"}},"levels":`+gusts+`}`)
	put := func(after time.Duration, v float64) {
		t.Helper()
		f.now = f.now.Add(after)
		f.write(d, "gust", f.now, v)
		f.drain()
	}
	want := func(level float64, name string) {
		t.Helper()
		if l, n := f.latest(d, "wind_level"), f.latest(d, "wind_level.name"); l != level || n != name {
			t.Fatalf("got %v %v, want %v %v", l, n, level, name)
		}
	}
	put(0, 30)
	want(0, "none")
	put(time.Minute, 30)
	want(2, "warning")

	// A late reading does not count, and neither does silence.
	put(time.Minute, 5)
	f.write(d, "gust", f.now.Add(-30*time.Second), 40)
	f.drain()
	f.now = f.now.Add(3 * time.Hour)
	f.drain()
	want(2, "warning")
	put(0, 5)
	want(0, "none")

	// A clock that is a day ahead does not make the next readings late.
	f.write(d, "gust", f.now.Add(24*time.Hour), 5)
	f.drain()
	f.now = f.now.Add(time.Minute)
	f.write(d, "gust", f.now, 30)
	f.drain()
	f.now = f.now.Add(time.Minute)
	f.write(d, "gust", f.now, 30)
	f.drain()
	if p, err := f.db.ValueAt(f.ctx, d, "wind_level", f.now); err != nil || p.Value() != 2.0 {
		t.Errorf("%v %v", p, err)
	}

	if _, err := f.eng.BackfillCalc(f.ctx, f.ws, id, f.now.Add(-time.Hour)); err == nil {
		t.Error("levels were backfilled")
	}
	c, _ := compileLevels(t, gusts)
	f.now = f.now.Add(25 * time.Hour)
	f.write(d, "gust", f.now, 16)
	tr, err := f.eng.TryCalc(f.ctx, f.ws, c, d)
	if err != nil || tr.Error != "" || tr.Streams["wind_level"] != 1.0 || tr.Streams["wind_level.name"] != "advisory" || tr.Inputs["gust"] != 16.0 {
		t.Errorf("%+v %v", tr, err)
	}
	f.noErrors(store.Calculations)
}
