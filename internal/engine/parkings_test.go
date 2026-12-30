package engine

import (
	"fmt"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/parking"
	"github.com/K0I05/signalsmesh/internal/store"
)

func TestParkings(t *testing.T) {
	f := &roadFixture{fixture: newFixture(t, "engine_parking")}
	start := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC) // a Wednesday
	f.now = start
	f.pack("parking")
	var ids []string
	for i := range 4 {
		l := map[string]string{"parking": "church-street"}
		if i == 0 {
			l["space"] = "accessible"
		}
		ids = append(ids, f.device(fmt.Sprintf("Space %d", i+1), l))
	}
	gate := f.device("Gate", nil)
	write := func(id string, at time.Time, v map[string]any) {
		t.Helper()
		if err := f.db.WriteMany(f.ctx, []store.ResourceValues{{ResourceID: id, TS: at, Values: v}}); err != nil {
			t.Fatal(err)
		}
	}
	// Three weeks: all four are taken from 9 to 11, two of them until 15.
	for d := range 21 {
		day := start.AddDate(0, 0, -d-1).Truncate(24 * time.Hour)
		for i, id := range ids {
			write(id, day, map[string]any{"occupied": false})
			write(id, day.Add(9*time.Hour), map[string]any{"occupied": true})
			end := 11 * time.Hour
			if i > 1 {
				end = 15 * time.Hour
			}
			write(id, day.Add(end), map[string]any{"occupied": false})
		}
	}
	asset := func(name, setup string) string {
		t.Helper()
		a, err := f.db.CreateAsset(f.ctx, model.Resource{OwnerWorkspace: f.ws, Name: name, Labels: map[string]string{"kind": "parking"}})
		if err != nil {
			t.Fatal(err)
		}
		f.set(a.ID, map[string]string{parking.SetupKey: setup})
		return a.ID
	}
	street := asset("Church Street", `{"enabled": true, "spaces": 4, "sensors": {"parking": "church-street"}, "stream": "occupied", "limit": 120, "from": "08:00", "to": "18:00"}`)
	write(gate, start.Add(-30*time.Hour), map[string]any{"in": 100.0, "out": 80.0})
	write(gate, start.Add(-20*time.Hour), map[string]any{"in": 130.0, "out": 90.0})
	write(gate, start.Add(-time.Hour), map[string]any{"in": 135.0, "out": 91.0})
	lot := asset("Harbour lot", `{"enabled": true, "spaces": 50, "counts": "gates", "counted": {"at": "2026-06-09T09:30:00Z", "taken": 10},
		"gates": [{"device": "`+gate+`", "stream": "in"}, {"device": "`+gate+`", "stream": "out", "out": true}]}`)
	read := func(id string) store.Parking {
		t.Helper()
		x, err := f.db.ParkingOf(f.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for range 10 { // a week of the past at a time
		f.roads()
	}
	if x := read(street); x.State == nil || x.State.Free != 4 || x.State.Kinds["accessible"].Free != 1 || !x.Filled.Equal(start) {
		t.Fatal(x.State, x.Note, x.Filled)
	}
	// 10 + 30 - 10, then + 5 - 1
	if x := read(lot); x.State == nil || x.State.Taken != 34 || x.State.Free != 16 || x.Cars != 34 {
		t.Fatal(x.State, x.Note, x.Cars)
	}
	week, err := f.db.ParkingWeek(f.ctx, street, "America/Halifax", start.AddDate(0, 0, -56)) // three hours behind
	if err != nil || week[0][6] == nil || week[0][6].Used != 100 || week[0][6].Full != 100 || week[0][6].Days != 3 || week[0][9].Used != 50 || week[0][13].Used != 0 {
		t.Fatal(week[0], err)
	}
	hours, err := f.db.ParkingHours(f.ctx, lot, start.Add(-48*time.Hour), start)
	if err != nil || len(hours) != 27 || hours[0].Known != 30 || hours[0].Used != 20 || hours[26].Used != 68 || hours[7].Came != 30 {
		t.Fatal(len(hours), hours, err)
	}

	// All four are taken, one for longer than it may.
	alarms := func(id string, names ...string) {
		t.Helper()
		if err := f.eng.RunAlarms(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.open(id, names...)
	}
	write(ids[0], start.Add(time.Minute), map[string]any{"occupied": true})
	run := func(until time.Duration) {
		for f.now.Before(start.Add(until)) {
			f.now = f.now.Add(time.Minute)
			f.roads()
			if err := f.eng.RunAlarms(f.ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	run(100 * time.Minute)
	for _, id := range ids[1:] {
		write(id, start.Add(100*time.Minute), map[string]any{"occupied": true})
	}
	run(115 * time.Minute)
	if x := read(street).State; x.Level != parking.Full || x.Over != 0 || x.Kinds["accessible"].Free != 0 {
		t.Fatal(x)
	}
	alarms(street, "Parking is full")
	run(140 * time.Minute)
	if x := read(street).State; x.Over != 1 {
		t.Fatal(x)
	}
	alarms(street, "Parking is full", "Cars stay longer than they may")
	// It leaves, and another comes.
	write(ids[0], start.Add(140*time.Minute), map[string]any{"occupied": false})
	write(ids[0], start.Add(141*time.Minute), map[string]any{"occupied": true})
	run(150 * time.Minute)
	if x := read(street); x.State.Over != 0 || x.State.Level != parking.Full || !x.Spaces[ids[0]].Since.Equal(start.Add(141*time.Minute)) {
		t.Fatal(x.State, x.Spaces[ids[0]])
	}
	alarms(street, "Parking is full")
	got, err := f.db.Latest(f.ctx, street)
	if err != nil || got["parking.free_accessible"].Value != 0.0 || got["parking.level_name"].Value != "Full" {
		t.Fatal(got, err)
	}
	// After a day without a word nothing is known.
	f.now = start.Add(40 * time.Hour)
	f.roads()
	if x := read(street); x.State != nil {
		t.Fatal(x.State)
	}
	// A device of somebody else.
	f.set(lot, map[string]string{parking.SetupKey: `{"enabled": true, "spaces": 50, "counts": "taken", "device": "00000000-0000-0000-0000-000000000001", "stream": "x"}`})
	f.roads()
	if x := read(lot); x.State != nil || x.Note == "" {
		t.Fatal(x)
	}
}
