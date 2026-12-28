package engine

import (
	"math"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

// lonAt is the longitude some metres east of -63 at 45° north.
func lonAt(m float64) float64 { return -63 + m/(111194.93*math.Cos(math.Pi/4)) }

// plow drives a truck from one place on the road along latitude 45 to
// another, with a position every ten seconds at 36 km/h.
func (f *fixture) plow(id string, start time.Time, from, to float64, values map[string]any) time.Time {
	f.t.Helper()
	at, step, heading := start, 100.0, 90.0
	if to < from {
		step, heading = -100, 270
	}
	for m := from; (to-m)*step >= 0; m += step {
		v := map[string]any{"latitude": 45.0, "longitude": lonAt(m), "speed": 36.0, "heading": heading}
		for k, x := range values {
			v[k] = x
		}
		f.send(id, at, v)
		at = at.Add(10 * time.Second)
	}
	return at
}

func (f *fixture) passes(road string) []store.RoadPass {
	f.t.Helper()
	list, err := f.db.RoadPasses(f.ctx, []string{road}, f.now.Add(-48*time.Hour), f.now.Add(time.Hour), 100)
	if err != nil {
		f.t.Fatal(err)
	}
	return list
}

func (f *fixture) vehicles() {
	f.t.Helper()
	for range 10 { // each look goes through a few hours
		f.now = f.now.Add(vehicleRest)
		if err := f.eng.RunVehicles(f.ctx); err != nil {
			f.t.Fatal(err)
		}
	}
}

func TestRoadPasses(t *testing.T) {
	f := newFixture(t, "engine_vehicles")
	f.now = time.Now().UTC().Truncate(time.Second) // a new vehicle's last day is looked at
	road := f.asset("Main Street", map[string]string{"kind": "road-segment"})
	f.attr(road, "path", `[[45,-63],[45,-62.98]]`) // 1573 m
	truck := f.device("truck-1", map[string]string{"kind": "vehicle"})

	// It drives before anyone says that it is a vehicle.
	start := f.now.Add(-5 * time.Hour)
	working := map[string]any{"plow.down": true, "spreader.on": true, "spreader.rate": 100.0, "spreader.material": "salt"}
	east := f.plow(truck, start, -500, 2000, working)
	f.vehicles()
	if got := f.passes(road); len(got) != 0 {
		t.Fatalf("a device that is no vehicle has passes: %+v", got)
	}
	f.attr(truck, "vehicle", `{"kind":"plow"}`)
	f.vehicles()
	got := f.passes(road)
	if len(got) != 1 || got[0].Back || got[0].Material != "salt" || got[0].Kg == nil || math.Abs(*got[0].Kg-157) > 12 {
		t.Fatalf("one pass east: %+v", got)
	}
	if v := f.latest(road, hoursPlowed); v != nil {
		t.Fatalf("plowed in one direction only, but says %v", v)
	}

	// It comes back, and the road is done.
	f.plow(truck, east.Add(time.Minute), 2000, -500, map[string]any{"plow.down": true, "spreader.on": false, "spreader.rate": 0.0})
	f.vehicles()
	if got = f.passes(road); len(got) != 2 || !got[0].Back || len(got[0].Treated) != 0 {
		t.Fatalf("two passes: %+v", got)
	}
	hours, _ := f.latest(road, hoursPlowed).(float64)
	if math.Abs(hours-f.now.Sub(start.Add(3*time.Minute)).Hours()) > 0.15 {
		t.Errorf("plowed %v hours ago", hours)
	}
	if v := f.latest(road, hoursTreated); v != nil {
		t.Errorf("treated in one direction only, but says %v", v)
	}

	// The clock goes on without new positions.
	f.now = f.now.Add(2 * time.Hour)
	if err := f.eng.RunVehicles(f.ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.latest(road, hoursPlowed).(float64); math.Abs(v-hours-2) > 0.1 {
		t.Errorf("two hours later it says %v, before %v", v, hours)
	}

	// Positions that come late, from a time without a connection, count too,
	// and nothing is counted twice.
	late := f.device("truck-2", nil)
	f.attr(late, "vehicle", `{}`)
	at := f.now.Add(-time.Hour)
	f.plow(late, at.Add(130*time.Second), 800, 2000, map[string]any{"plow.down": true})
	f.vehicles()
	if got = f.passes(road); len(got) != 3 || len(got[0].Plowed) != 1 || got[0].Plowed[0][0] < 700 {
		t.Fatalf("half a pass: %+v", got[0])
	}
	f.plow(late, at, -500, 700, map[string]any{"plow.down": true})
	f.vehicles()
	if got = f.passes(road); len(got) != 3 || len(got[0].Plowed) != 1 || got[0].Plowed[0][0] > 100 || got[0].Plowed[0][1] < 1450 {
		t.Fatalf("the other half came later: %+v", got[0])
	}

	// Nothing is left to do.
	left, err := f.db.VehicleChanges(f.ctx, f.now.Add(time.Hour), 0, 1, 10)
	if err != nil || len(left) != 0 {
		t.Fatalf("left: %+v %v", left, err)
	}
}
