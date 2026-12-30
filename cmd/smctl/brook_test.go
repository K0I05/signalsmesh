package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/flood"
)

// The brook gets onto the road as the setup says, and the server would have
// said so before.
func TestBrook(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	b := newBrook(now, now)
	raw, err := json.Marshal(brookSetups(map[string]string{"Mill Brook level": "l", "Mill Brook rain gauge": "r", "Station Street level": "s"}, map[string]any{"latitude": 44.0, "longitude": -63.0})["Mill Brook culvert"]["flood"])
	if err != nil {
		t.Fatal(err)
	}
	s, err := flood.ParseSetup(raw)
	if err != nil {
		t.Fatal(err)
	}
	began := map[int]int{}
	var list []flood.Reading
	var state *flood.State
	for m := -30; m < 300; m++ {
		at := now.Add(time.Duration(m) * time.Minute)
		list = append(list, flood.Reading{Time: at, Value: s.Height(b.at(at)["Mill Brook level"]["distance"].(float64))})
		state = flood.Judge(list[max(0, len(list)-40):], s, state)
		if _, ok := began[state.Level]; !ok {
			began[state.Level] = m
		}
	}
	if road := began[flood.OnRoad]; road < 45 || road > 60 || road-began[flood.AtRisk] < 12 || state.Level != flood.Normal {
		t.Fatal(began, state)
	}
	if err := b.sign.show("message", json.RawMessage(`{"text": "WATER\nON ROAD", "minutes": 30, "priority": 90}`), now); err != nil {
		t.Fatal(err)
	}
	if v := b.at(now)[brookSign]; v["message"] != "WATER\nON ROAD" || v["minutes_left"] != 30.0 {
		t.Fatal(v)
	}
	known := map[string]bool{}
	for _, x := range brookThings {
		known[x.name] = true
		if x.device != (b.at(now)[x.name] != nil) {
			t.Error("readings of", x.name)
		}
	}
	for _, r := range brookRelations {
		if !known[r[0]] || !known[r[2]] {
			t.Error(r)
		}
	}
}
