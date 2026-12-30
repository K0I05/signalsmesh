package engine

import (
	"fmt"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/waste"
)

func TestWaste(t *testing.T) {
	f := &roadFixture{fixture: newFixture(t, "engine_waste")}
	start := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	f.now = start
	f.pack("waste-bins")
	var ids []string
	for i := range 3 {
		ids = append(ids, f.device(fmt.Sprintf("Bin %d", i+1), map[string]string{"kind": "waste-bin", "waste": "park"}))
	}
	write := func(id string, at time.Time, v map[string]any) {
		t.Helper()
		if err := f.db.WriteMany(f.ctx, []store.ResourceValues{{ResourceID: id, TS: at, Values: v}}); err != nil {
			t.Fatal(err)
		}
	}
	// 30 days with two readings a day: 5, 10 and 15 points a day, by the
	// distance down from 100 cm to 0. All are emptied every 6 days.
	reading := func(i, half int) float64 { return 100 - float64((half%12)*(i+1))*2.5 }
	for half := range 60 {
		for i, id := range ids {
			write(id, start.Add(time.Duration(half-59)*12*time.Hour), map[string]any{"distance": reading(i, half)})
		}
	}
	a, err := f.db.CreateAsset(f.ctx, model.Resource{OwnerWorkspace: f.ws, Name: "Park", Labels: map[string]string{"kind": "waste-area"}})
	if err != nil {
		t.Fatal(err)
	}
	setup := `{"enabled": true, "bins": {"waste": "park"}, "stream": "distance", "empty": 100, "full": 0, "limit": 80}`
	f.set(a.ID, map[string]string{waste.SetupKey: setup})
	read := func() store.WasteArea {
		t.Helper()
		x, err := f.db.WasteArea(f.ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	f.roads()
	x := read()
	// They were at 27.5, 55 and 82.5 % at the end of a cycle.
	if x.State == nil || x.State.Bins != 3 || x.State.Due != 1 || x.State.Full != 0 || x.State.Silent != 0 || x.Bins[ids[1]].Fill != 55 {
		t.Fatal(x.State, x.Note, x.Bins)
	}
	if pace, ok := x.Bins[ids[1]].Pace(); !ok || pace < 9 || pace > 11 {
		t.Fatal(pace)
	}
	list, err := f.db.Emptied(f.ctx, a.ID, start.AddDate(0, 0, -90))
	if err != nil || len(list) != 12 || list[0].Days != 6 || list[0].After != 0 {
		t.Fatal(len(list), list, err)
	}
	alarms := func(names ...string) {
		t.Helper()
		if err := f.eng.RunAlarms(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.open(a.ID, names...)
	}
	alarms()
	// The third runs over. Then the truck comes, and one reading more says so.
	f.now = start.Add(6 * time.Hour)
	write(ids[2], f.now, map[string]any{"distance": 2.0})
	f.roads()
	if x := read(); x.State.Full != 1 || x.State.Due != 1 {
		t.Fatal(x.State)
	}
	alarms("Bins are full to the brim")
	f.now = start.Add(8 * time.Hour)
	write(ids[2], f.now, map[string]any{"distance": 97.0})
	f.roads()
	if x := read(); x.State.Full != 1 || x.Bins[ids[2]].Doubt == nil {
		t.Fatal(x.State, x.Bins[ids[2]])
	}
	f.now = start.Add(10 * time.Hour)
	write(ids[2], f.now, map[string]any{"distance": 96.0})
	f.roads()
	alarms()
	// Asked again with the same settings it comes to the same.
	for range 2 {
		list, err = f.db.Emptied(f.ctx, a.ID, start.AddDate(0, 0, -90))
		if err != nil || len(list) != 13 || list[0].Device != ids[2] || list[0].Before != 98 || !list[0].Time.Equal(start.Add(8*time.Hour)) {
			t.Fatal(len(list), list, err)
		}
		f.set(a.ID, map[string]string{waste.SetupKey: setup})
		f.roads()
	}
	// Two days later nothing is known of the first two.
	f.now = start.Add(55 * time.Hour)
	write(ids[2], f.now.Add(-time.Hour), map[string]any{"distance": 80.0})
	f.roads()
	if x := read(); x.State.Silent != 2 || x.State.Average != 20 {
		t.Fatal(x.State)
	}
	alarms("Bins without readings")
	got, err := f.db.Latest(f.ctx, a.ID)
	if err != nil || got["waste.bins"].Value != 3.0 || got["waste.silent"].Value != 2.0 {
		t.Fatal(got, err)
	}
	f.set(a.ID, map[string]string{waste.SetupKey: `{"enabled": true, "bins": {"waste": "nowhere"}, "stream": "distance"}`})
	f.roads()
	if x := read(); x.State != nil || x.Note == "" {
		t.Fatal(x)
	}
}
