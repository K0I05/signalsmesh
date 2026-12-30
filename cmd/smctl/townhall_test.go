package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/building"
	"github.com/K0I05/signalsmesh/internal/images"
)

func TestTownHall(t *testing.T) {
	zone, _ := time.LoadLocation("America/Halifax")
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, zone) // a Wednesday
	p := newHall(now, zone)
	a, rooms := arenaPlay{from: now, to: now}, newRooms(now, zone)
	known := map[string]bool{}
	for _, x := range append(append([]townThing{}, arenaThings...), hallThings...) {
		known[x.name] = true
		if x.device != (a.at(now)[x.name] != nil || p.at(now)[x.name] != nil || rooms.at(now)[x.name] != nil) {
			t.Error("no readings for", x.name)
		}
	}
	for _, r := range hallRelations {
		if !known[r[0]] || !known[r[2]] {
			t.Error(r)
		}
	}
	ids := map[string]string{}
	for name := range known {
		ids[name] = name
	}
	streams := p.at(now)
	for k, v := range a.at(now) {
		streams[k] = v
	}
	for k, v := range rooms.at(now) {
		streams[k] = v
	}
	for _, f := range hallFloors(ids)["Town hall"] {
		if err := f.floor.Check(); err != nil {
			t.Error(err)
		}
		if p, err := images.Parse(f.drawing); err != nil || p.Width != planW {
			t.Error(p.Width, err)
		}
		for _, r := range f.floor.Rooms {
			if r.Inside != nil && streams[r.Inside.Device][r.Inside.Stream] == nil || r.Setpoint != nil && streams[r.Setpoint.Device][r.Setpoint.Stream] == nil {
				t.Error("no readings for", r.Name)
			}
		}
	}
	const chamber = "Council chamber thermostat"
	if rooms.set(chamber, "setpoint", 40, now) == nil {
		t.Error("set to 40")
	}
	if err := rooms.set(chamber, "setpoint", 21, now); err != nil {
		t.Error(err)
	}
	if v := rooms.at(now.Add(2 * time.Hour))[chamber]["temperature"].(float64); v < 20.5 || rooms.at(now)[chamber]["temperature"].(float64) > 18 {
		t.Error("two hours later it is", v)
	}
	if v := rooms.at(now)[hallMeeting]["co2"].(float64); v < 1200 || rooms.at(now.Add(12 * time.Hour))[hallMeeting]["co2"].(float64) > 500 {
		t.Error("the air in the meeting room is", v)
	}
	var hall building.Setup
	for name, x := range hallSetups(ids, "America/Halifax") {
		raw, _ := json.Marshal(x["building"])
		s, err := building.ParseSetup(raw)
		if err != nil {
			t.Fatal(name, err)
		}
		points := []building.Point{*s.Outside}
		for _, x := range s.Equipment {
			points = append(points, x.Point, building.Point{Device: x.Device, Stream: x.Power})
		}
		for _, x := range s.Meters {
			points = append(points, x.Point)
		}
		for _, x := range points {
			if _, ok := streams[x.Device][x.Stream]; !ok {
				t.Error(name, x)
			}
		}
		if name == "Town hall" {
			hall = s
		}
	}
	// The boiler is in the wrong on weekends since it broke, and not while it
	// keeps the offices from getting too cold.
	list := func(name, stream string, from, to time.Time) (out []building.Sample) {
		for t := from; t.Before(to); t = t.Add(10 * time.Minute) {
			v := p.at(t)[name][stream]
			f, ok := v.(float64)
			if !ok {
				f = float64(v.(int))
			}
			out = append(out, building.Sample{At: t, V: f})
		}
		return out
	}
	off := func(from time.Time, days int) (hours float64) {
		to := from.AddDate(0, 0, days)
		for _, u := range hall.Runs(hall.Equipment[0], list("Town hall boiler", "running", from, to), list("Town hall boiler", "input", from, to), list("Office temperature", "temperature", from, to), from, to) {
			hours += u.Off
		}
		return hours
	}
	if h := off(time.Date(2026, 12, 19, 0, 0, 0, 0, zone), 2); h < 40 {
		t.Error("on a weekend", h)
	}
	if h := off(time.Date(2026, 11, 28, 0, 0, 0, 0, zone), 2); h > 1 {
		t.Error("on a weekend before", h)
	}
	if h := off(time.Date(2026, 12, 21, 0, 0, 0, 0, zone), 2); h > 1 {
		t.Error("on two working days", h)
	}
	before, after := p.counts.at(now), p.counts.at(now.Add(24*time.Hour))
	for i := range before {
		if v := after[i] - before[i]; v < 30 || v > 5000 {
			t.Error("a day of meter", i, v)
		}
	}
}
