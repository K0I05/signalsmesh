package engine

import (
	"math"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/flood"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

func TestFloods(t *testing.T) {
	f := &roadFixture{fixture: newFixture(t, "engine_floods")}
	start := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	f.now = start
	f.pack("flood-warning")
	sensor, gauge := f.device("Brook level", map[string]string{"kind": "water-level"}), f.device("Rain gauge", map[string]string{"kind": "rain-gauge"})
	a, err := f.db.CreateAsset(f.ctx, model.Resource{OwnerWorkspace: f.ws, Name: "Mill Brook culvert", Labels: map[string]string{"kind": "flood-point"}})
	if err != nil {
		t.Fatal(err)
	}
	// Hangs 4 m over the bed; the road is at 2 m. A storm 20 days ago, and one
	// that begins two hours after the start.
	height := func(at time.Time) float64 {
		m := at.Sub(start).Minutes()
		if d := m + 20*24*60; d > 0 && d < 240 {
			return 0.6 + 1.7*math.Sin(d/240*math.Pi)
		}
		switch {
		case m < 120:
			return 0.6
		case m < 240:
			return 0.6 + (m-120)/60 // 1 m/h: at the road after 84 minutes, m = 204
		case m < 330:
			return 2.6 - (m-240)/45
		}
		return 0.6
	}
	send := func(from, to time.Time, step time.Duration) {
		var all []store.ResourceValues
		for at := from; at.Before(to); at = at.Add(step) {
			rain := 0.0
			if m := at.Sub(start).Minutes(); m > 60 && m <= 180 {
				rain = 24
			}
			all = append(all, store.ResourceValues{ResourceID: sensor, TS: at, Values: map[string]any{"distance": (4 - height(at)) * 100}},
				store.ResourceValues{ResourceID: gauge, TS: at, Values: map[string]any{"rain_rate": rain}})
		}
		if err := f.db.WriteMany(f.ctx, all); err != nil {
			t.Fatal(err)
		}
	}
	send(start.AddDate(0, 0, -21), start, 5*time.Minute)
	f.set(a.ID, map[string]string{flood.SetupKey: `{"enabled": true, "device": "` + sensor + `", "stream": "distance", "reads": "distance", "unit": "cm", "zero": 4, "road": 2,
		"rain": {"device": "` + gauge + `", "stream": "rain_rate"}}`})
	read := func() store.Flood {
		t.Helper()
		x, err := f.db.FloodOf(f.ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	alarms := func(names ...string) {
		t.Helper()
		if err := f.eng.RunAlarms(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.open(a.ID, names...)
	}
	f.roads()
	past, err := f.db.FloodEvents(f.ctx, a.ID, time.Unix(0, 0))
	if err != nil || len(past) != 1 || !past[0].Ended || past[0].Peak != 2.3 || past[0].Reached == nil || past[0].Warned != nil {
		t.Fatal(past, err)
	}
	if x := read(); x.State == nil || x.State.Level != flood.Normal || x.State.Height != 0.6 || x.Rain.H24 != 0 {
		t.Fatal(x.State, x.Rain)
	}

	began := map[int]float64{}
	run := func(until float64) {
		t.Helper()
		for m := f.now.Sub(start).Minutes(); m < until; m += 2 {
			send(f.now, f.now.Add(time.Second), time.Minute)
			f.roads()
			if l := read().State.Level; began[l] == 0 {
				began[l] = m
			}
			f.now = f.now.Add(2 * time.Minute)
		}
	}
	run(190)
	alarms("Road at risk of flooding")
	if x := read(); x.Rain.H1 < 19 || x.Rain.H1 > 21 || x.Rain.H24 < 46 || x.Rain.H24 > 49 {
		t.Fatal(x.Rain) // 24 mm/h that ended ten minutes ago
	}
	run(230)
	alarms("Water on the road")
	if began[flood.AtRisk] < 165 || began[flood.AtRisk] > 185 || began[flood.OnRoad] < 202 || began[flood.OnRoad] > 212 {
		t.Fatal(began)
	}
	run(600)
	alarms()
	all, err := f.db.FloodEvents(f.ctx, a.ID, time.Unix(0, 0))
	if err != nil || len(all) != 2 {
		t.Fatal(all, err)
	}
	e := all[1]
	if !e.Ended || e.Peak != 2.6 || e.Reached == nil || e.Warned == nil || e.Reached.Sub(*e.Warned) < 15*time.Minute || e.Minutes < 60 || e.Minutes > 80 || read().Warned != nil {
		t.Fatal(e, e.Warned, e.Reached)
	}

	// New settings: worked out again, and when it warned is still known.
	f.set(a.ID, map[string]string{flood.SetupKey: `{"enabled": true, "device": "` + sensor + `", "stream": "distance", "reads": "distance", "unit": "cm", "zero": 4, "road": 2.5}`})
	f.roads()
	if all, err = f.db.FloodEvents(f.ctx, a.ID, time.Unix(0, 0)); err != nil || len(all) != 2 || all[0].Reached != nil || all[1].Warned == nil || all[1].Road != 2.5 {
		t.Fatal(all, err)
	}
	// A sensor that says nothing leaves things as they were.
	was := read().State
	f.now = f.now.Add(2 * time.Hour)
	f.roads()
	if x := read(); !x.State.Time.Equal(was.Time) {
		t.Fatal(x.State)
	}
	alarms("Water level sensor is silent")
}
