package engine

import (
	"math"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/building"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

func TestBuildingsAreWorkedOut(t *testing.T) {
	f := &roadFixture{fixture: newFixture(t, "engine_buildings")}
	z, _ := time.LoadLocation("America/Halifax")
	f.now = time.Date(2026, 11, 14, 16, 20, 0, 0, z) // a Saturday
	other, err := f.db.CreateWorkspace(f.ctx, model.Workspace{Name: "Other", Slug: "other"})
	if err != nil {
		t.Fatal(err)
	}
	ahu := f.device("Air handler", nil)
	meter := f.device("Meter", nil)
	out := f.device("Outside", nil)
	far, _, err := f.db.CreateDevice(f.ctx, model.Resource{OwnerWorkspace: other.ID, Name: "Far"})
	if err != nil {
		t.Fatal(err)
	}
	// From 6 to 18 every day; the building is open from Monday to Friday.
	on := func(at time.Time) float64 {
		if h := at.In(z).Hour(); h >= 6 && h < 18 {
			return 1
		}
		return 0
	}
	first := time.Date(2026, 10, 20, 9, 0, 0, 0, z)
	count := 1000.0
	send := func(from, to time.Time) {
		t.Helper()
		var all []store.ResourceValues
		for at := from; at.Before(to); at = at.Add(10 * time.Minute) {
			all = append(all, store.ResourceValues{ResourceID: ahu, TS: at, Values: map[string]any{"running": on(at)}},
				store.ResourceValues{ResourceID: meter, TS: at, Values: map[string]any{"energy": count}},
				store.ResourceValues{ResourceID: out, TS: at, Values: map[string]any{"temperature": 5.0}})
			count += 1 + on(at) // 6 kW, and 12 while it runs
		}
		if err := f.db.WriteMany(f.ctx, all); err != nil {
			t.Fatal(err)
		}
	}
	send(first, f.now)
	a, err := f.db.CreateAsset(f.ctx, model.Resource{OwnerWorkspace: f.ws, Name: "Town hall", Labels: map[string]string{"kind": "building"}})
	if err != nil {
		t.Fatal(err)
	}
	setup := `{"enabled": true, "type": "office", "area": 1000, "tz": "America/Halifax", "hours": [{"days": [1,2,3,4,5], "from": "08:00", "to": "17:00"}],
		"equipment": [{"device": "` + ahu + `", "stream": "running", "kind": "ventilation", "rating": 6}, {"device": "` + far.ID + `", "stream": "running", "kind": "other"}],
		"meters": [{"device": "` + meter + `", "stream": "energy", "fuel": "electricity"}], "outside": {"device": "` + out + `", "stream": "temperature"}}`
	f.set(a.ID, map[string]string{building.SetupKey: setup})
	run := func() store.Building {
		t.Helper()
		if err := f.eng.runBuildings(f.ctx, 0, 1); err != nil {
			t.Fatal(err)
		}
		x, err := f.db.BuildingOf(f.ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	x := run()
	if !x.Filled.Equal(f.now) || !x.Due.Equal(f.now.Add(buildingCheck)) || x.Note == "" {
		t.Fatalf("%+v", x)
	}
	days := func() []building.DayUse {
		t.Helper()
		by, err := f.db.BuildingHistory(f.ctx, []string{a.ID}, "2026-01-01")
		if err != nil {
			t.Fatal(err)
		}
		return by[a.ID]
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.1 }
	d := days()
	last := d[len(d)-2] // the Friday
	if d[0].Day != "2026-10-21" || len(d) != 25 || last.Day != "2026-11-13" || !last.Open || !near(last.Known, 24) || !near(last.Total(), 24*6+12*6) ||
		!near(last.Fuels["electricity"].Off, 13.5*6+1.5*6) || !near(last.Lost["electricity"], 9) || last.Outside == nil || *last.Outside != 5 {
		t.Fatalf("%d %+v", len(d), last)
	}
	latest := func(stream string) any {
		t.Helper()
		by, err := f.db.LatestOf(f.ctx, []string{a.ID}, []string{stream})
		if err != nil {
			t.Fatal(err)
		}
		p := by[a.ID][stream]
		return p.Value()
	}
	if latest("building.open") != 0.0 || latest("closed.running") != 1.0 || latest("closed.minutes") != 620.0 || latest("closed.what") != "Air handler" {
		t.Fatal(latest("building.open"), latest("closed.running"), latest("closed.minutes"), latest("closed.what"))
	}

	// It goes on in small steps, and the day comes out the same.
	for range 27 {
		was := f.now
		f.now = f.now.Add(20 * time.Minute)
		send(was, f.now)
		run()
	}
	d = days()
	if n := len(d); n != 26 || !near(d[n-2].Known, 24) || !near(d[n-2].Total(), 24*6+12*6) || !near(d[n-2].Lost["electricity"], 72) || d[n-2].Open {
		t.Fatalf("%d %+v", n, d[n-2:])
	}
	if latest("closed.running") != 0.0 || latest("closed.minutes") != 0.0 || !near(latest("energy.day").(float64), 216) {
		t.Fatal(latest("closed.running"), latest("closed.minutes"), latest("energy.day"))
	}

	// Other hours: all of the past is judged by them.
	f.set(a.ID, map[string]string{building.SetupKey: `{"enabled": true, "tz": "America/Halifax", "hours": [{"days": [1,2,3,4,5,6,7], "from": "06:00", "to": "18:00"}],
		"equipment": [{"device": "` + ahu + `", "stream": "running", "kind": "ventilation", "rating": 6}]}`})
	run()
	if d := days(); d[3].Lost["electricity"] != 0 || len(d[3].Fuels) != 0 || !d[4].Open {
		t.Fatalf("%+v", d[3])
	}
	// It looks again when the building opens.
	f.now = time.Date(2026, 11, 16, 4, 58, 0, 0, z)
	if x := run(); !x.Due.Equal(time.Date(2026, 11, 16, 5, 0, 0, 0, z)) {
		t.Fatal(x.Due)
	}
	f.set(a.ID, map[string]string{building.SetupKey: `{"enabled": true, "tz": "Mars"}`})
	if x := run(); x.Note == "" {
		t.Fatal(x)
	}
}
