package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/stretch"
	"github.com/K0I05/signalsmesh/internal/vehicle"
	"github.com/K0I05/signalsmesh/internal/winter"
)

func (f *roadFixture) route(name, setup string) string {
	f.t.Helper()
	a, err := f.db.CreateAsset(f.ctx, model.Resource{Kind: model.KindAsset, OwnerWorkspace: f.ws, Name: name})
	if err != nil {
		f.t.Fatal(err)
	}
	f.set(a.ID, map[string]string{winter.SetupKey: setup})
	return a.ID
}

func (f *roadFixture) winter(id string) store.WinterRoute {
	f.t.Helper()
	x, err := f.db.WinterRoute(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return x
}

func (f *roadFixture) log(id string) []store.WinterEntry {
	f.t.Helper()
	x, err := f.db.WinterLog(f.ctx, []string{id}, f.start, f.now.Add(time.Hour), 100)
	if err != nil {
		f.t.Fatal(err)
	}
	return x
}

func TestWinterRoute(t *testing.T) {
	f := newRoads(t, "winter")
	near := f.station("Km 1", `{"enabled": true, "salt": "no"}`)
	mild := func(time.Time) float64 { return 2.5 }
	f.report(near, f.start, f.now, mild)
	road := f.highway("Highway", `{"enabled": true, "salt": "no", "parts": [{"from": 5000, "to": 5100, "bridge": true}]}`)
	id := f.route("North", `{"enabled": true, "roads": ["`+road+`"], "salt": true}`)
	off := f.route("Off", `{"enabled": false, "roads": ["`+road+`"]}`)
	bare := f.highway("Bare", `{"enabled": false}`)
	alone := f.route("Alone", `{"enabled": true, "roads": ["`+bare+`"], "salt": true}`)
	// The road of a workspace that is not below is not for this route.
	elsewhere, err := f.db.CreateWorkspace(f.ctx, model.Workspace{Name: "Other", Slug: "winter-other"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.db.CreateAsset(f.ctx, model.Resource{OwnerWorkspace: elsewhere.ID, Name: "Theirs"})
	if err != nil {
		t.Fatal(err)
	}
	f.set(b.ID, map[string]string{"path": `[[44.65, -63.57], [44.75, -63.57]]`, stretch.SetupKey: `{"enabled": true}`})
	theirs := f.route("Theirs", `{"enabled": true, "roads": ["`+b.ID+`"], "salt": true}`)

	f.now = time.Date(2026, 12, 21, 20, 7, 0, 0, time.UTC)
	f.roads()
	f.now = f.now.Add(2 * time.Minute)
	f.roads()
	// It was looked at before its road had a forecast, and is again soon.
	f.now = f.now.Add(2 * time.Minute)
	f.roads()
	x := f.winter(id)
	hour := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	if x.Problem != "" || x.Plan == nil || !x.Hour.Equal(hour) || x.State == nil || len(x.State.Pieces) != 12 {
		t.Fatalf("%+v", x)
	}
	best, none := x.Plan.Options[0], x.Plan.Options[4]
	if len(best.Acts) == 0 || best.Salt == 0 || best.Bad >= none.Bad || none.Bad < 2 {
		t.Fatalf("%v %v: %+v", best.Bad, none.Bad, best.Acts)
	}
	if first := best.Acts[0]; first.Why.Kind != winter.Frost && first.Why.Kind != winter.Ice && first.Why.Kind != winter.FreezingRain {
		t.Errorf("%+v", first)
	}
	if v := f.value(id, "winter.bad_hours_untreated_24h"); v != none.Bad {
		t.Error("untreated:", v)
	}
	if x := f.winter(off); x.Plan != nil || x.Problem != "" {
		t.Errorf("%+v", x)
	}
	for _, id := range []string{alone, theirs} {
		if x := f.winter(id); x.Plan != nil || x.Problem == "" {
			t.Errorf("%+v", x)
		}
	}

	// Hour by hour, until the first round is due.
	due := best.Acts[0].At
	for f.now.Before(due.Add(10*time.Minute)) || len(f.log(id)) == 0 {
		f.report(near, f.now, f.now.Add(time.Hour), func(at time.Time) float64 { return 2.5 - at.Sub(hour).Hours() })
		f.now = f.now.Add(time.Hour)
		f.roads()
		f.now = f.now.Add(time.Minute)
		f.roads()
		if f.now.Sub(hour) > 12*time.Hour {
			t.Fatal("no advice was due")
		}
	}
	log := f.log(id)
	if len(log) != 1 || log[0].Kind != "advice" || log[0].Decision != "" {
		t.Fatalf("%+v", log)
	}
	if v := f.value(id, "winter.round_soon"); v != 1.0 {
		t.Error("round soon is", v)
	}
	if x := f.winter(id); x.Note == "" {
		t.Error("it does not say that no rounds are recorded")
	}

	// A truck salts both lanes, so the next plan needs nothing at once.
	truck := f.device("Truck 4", nil)
	kg := 600.0
	var passes []vehicle.Pass
	for _, back := range []bool{false, true} {
		passes = append(passes, vehicle.Pass{Road: road, Back: back, Start: f.now.Add(-6 * time.Minute), End: f.now.Add(-time.Minute), Metres: 11000, Treated: []vehicle.Range{{0, 12000}}, Kg: &kg, Material: "salt"})
	}
	if _, err := f.db.SetPasses(f.ctx, store.VehicleChange{ID: truck, From: f.now.Add(-time.Hour)}, f.now, passes, f.now); err != nil {
		t.Fatal(err)
	}
	f.set(id, map[string]string{winter.SetupKey: `{"enabled": true, "roads": ["` + road + `"], "salt": true}`})
	f.roads()
	x = f.winter(id)
	if x.Note != "" || x.Plan == nil {
		t.Fatalf("%+v", x)
	}
	if a := x.Plan.Options[0].Acts; len(a) > 0 && !a[0].At.After(f.now) {
		t.Errorf("still advised now: %+v", a[0])
	}
	r, err := f.db.RoadPasses(f.ctx, []string{road}, f.start, f.now.Add(time.Hour), 10)
	if err != nil || len(r) != 2 {
		t.Fatal(r, err)
	}
	setup, _ := winter.ParseSetup(x.Setup)
	act := log[0].Act
	act.Whole, act.Parts = true, nil
	if s := ServedFor(act, f.now.Add(time.Hour), setup, map[string]float64{road: 11120}, r); s == nil || s.Treated != 1 || s.Kg < 1100 || s.Kg > 1200 || s.Plowed != 0 {
		t.Errorf("%+v", s)
	}

	// Switched off, its warning ends.
	x.Soon = true
	if err := f.db.SetWinterRoute(f.ctx, x, x.Due); err != nil {
		t.Fatal(err)
	}
	f.set(id, map[string]string{winter.SetupKey: `{"enabled": false}`})
	f.roads()
	if v := f.value(id, "winter.round_soon"); v != 0.0 || f.winter(id).Plan != nil {
		t.Error("round soon is", v)
	}
}

// A route plans as soon as the forecast arrives that it had to do without, and
// says what was wrong with the last one.
func TestWinterWaits(t *testing.T) {
	f := newRoads(t, "winter_waits")
	near := f.station("Km 1", `{"enabled": true, "salt": "no"}`)
	f.report(near, f.start, f.now, func(time.Time) float64 { return 2.5 })
	road := f.highway("Highway", `{"enabled": true, "salt": "no"}`)
	id := f.route("North", `{"enabled": true, "roads": ["`+road+`"], "salt": true}`)
	f.now = time.Date(2026, 12, 21, 20, 7, 0, 0, time.UTC)
	for range 3 {
		f.roads()
		f.now = f.now.Add(2 * time.Minute)
	}
	if x := f.winter(id); x.Plan == nil {
		t.Fatalf("%+v", x)
	}

	// The stretches of an older version have no dew point.
	l, err := f.db.RoadLine(f.ctx, road)
	if err != nil {
		t.Fatal(err)
	}
	for i := range l.Stretches {
		l.Stretches[i].Dew = nil
	}
	if err := f.db.SetRoadLine(f.ctx, l, l.Due); err != nil {
		t.Fatal(err)
	}
	if err := f.db.PlanAgain(f.ctx, id, f.now); err != nil {
		t.Fatal(err)
	}
	f.roads()
	x := f.winter(id)
	if x.Plan != nil || !strings.Contains(x.Problem, "Highway (its last forecast was made by an older version") || x.Due.Sub(f.now) < 40*time.Minute {
		t.Fatalf("%+v", x)
	}

	// The road is forecast anew long before the route would look again.
	l.Due = f.now
	if err := f.db.SetRoadLine(f.ctx, l, f.lineDue(road)); err != nil {
		t.Fatal(err)
	}
	f.roads()
	f.now = f.now.Add(time.Minute)
	f.roads()
	x = f.winter(id)
	if x.Plan == nil || x.Problem != "" || x.Due.Sub(f.now) < 40*time.Minute {
		t.Fatalf("%+v", x)
	}
}

func (f *roadFixture) lineDue(id string) time.Time {
	f.t.Helper()
	l, err := f.db.RoadLine(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return l.Due
}

func TestAdviceAgain(t *testing.T) {
	f := newRoads(t, "winter_again")
	id := f.route("North", `{"enabled": true, "roads": ["00000000-0000-0000-0000-000000000001"], "salt": true}`)
	at := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	say := func(at time.Time, rate float64) {
		if err := f.eng.advise(f.ctx, id, winter.Act{At: at, Material: "salt", Rate: rate}, at.Add(7*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	f.now = at.Add(12 * time.Hour)
	say(at, 30)
	say(at, 40)                  // worked out anew within the hour
	say(at.Add(time.Hour), 50)   // nobody did anything
	say(at.Add(2*time.Hour), 60) //
	say(at.Add(2*time.Hour), 60) //
	if l := f.log(id); len(l) != 1 || l[0].Act.Rate != 60 || !l[0].At.Equal(at) || !l[0].Again.Equal(at.Add(2*time.Hour)) {
		t.Fatalf("%+v", l)
	}
	if _, err := f.db.DecideWinter(f.ctx, id, f.log(id)[0].ID, "follow", "", "a", at); err != nil {
		t.Fatal(err)
	}
	say(at.Add(2*time.Hour), 60) // answered; not advised once more
	say(at.Add(4*time.Hour), 20)
	if l := f.log(id); len(l) != 2 || l[0].Act.Rate != 20 {
		t.Fatalf("%+v", l)
	}
}
