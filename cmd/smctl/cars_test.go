package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/parking"
)

func TestCars(t *testing.T) {
	zone, err := time.LoadLocation("America/Halifax")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, zone) // a Wednesday
	p := newCars(now, zone)
	var in, out float64
	for at := now.AddDate(0, 0, -60); at.Before(now); at = at.Add(3 * time.Minute) {
		i, o := p.gate(at)
		if i < in || o < out || i < o || i-o > carLot {
			t.Fatal(at, i, o, in, out) // over the change of the clocks too
		}
		in, out = i, o
	}
	if i, o := p.gate(now); i-o < carLot-3 {
		t.Error("not full at noon", i-o)
	}
	taken := 0
	for i := range carSpaces {
		if p.space(i, now) {
			taken++
		}
	}
	if taken < carSpaces-1 {
		t.Error(taken)
	}
	ids := map[string]string{carGate: "g"}
	for name, set := range p.setups(ids, map[string]any{"latitude": 44.6, "longitude": -63.5}, "America/Halifax") {
		if set["parking"] == nil {
			continue
		}
		raw, _ := json.Marshal(set["parking"])
		if _, err := parking.ParseSetup(raw); err != nil {
			t.Error(name, err)
		}
	}
	known := map[string]bool{"Town hall": true}
	for _, x := range carThings() {
		known[x.name] = true
		if x.device != (p.at(now)[x.name] != nil) {
			t.Error("readings of", x.name)
		}
	}
	for _, r := range carRelations() {
		if !known[r[0]] || !known[r[2]] {
			t.Error(r)
		}
	}
}
