package main

import (
	"slices"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/farm"
	"github.com/K0I05/signalsmesh/internal/twin"
)

func TestBarn(t *testing.T) {
	from := time.Date(2026, 7, 9, 18, 0, 0, 0, time.UTC)
	b := barnPlay{from: from, to: from.Add(25 * time.Minute)}
	index := func(minute int) float64 {
		air := b.at(from.Add(time.Duration(minute) * time.Minute))["Barn 1 air"]
		v, ok := farm.HeatStress(air["temperature"].(float64), air["humidity"].(float64))
		if !ok {
			t.Fatal(air)
		}
		return v
	}
	if v := index(-1); v < 74 || v > 78 {
		t.Error("before", v)
	}
	if v := index(8); v < 80 {
		t.Error("8 minutes later", v)
	}
	if v := index(24); v < 82 || v > 88 {
		t.Error("at the end", v)
	}
	if v := index(60); v > 78 {
		t.Error("afterwards", v)
	}
	if day := waterTotal(from) - waterTotal(from.Add(-24*time.Hour)); day < 5990 || day > 6010 || waterTotal(from) < waterTotal(from.Add(-time.Hour)) || waterTotal(from) < 0 {
		t.Error("water", day)
	}
	known := map[string]bool{}
	for _, x := range barnThings() {
		known[x.name] = true
		if x.device != (b.at(from)[x.name] != nil) {
			t.Error("no readings for", x.name)
		}
	}
	for _, r := range barnRelations {
		if !known[r[0]] || !known[r[2]] || !slices.Contains(twin.Kinds, r[1]) || r[3] != "" && !slices.Contains(twin.Media, r[3]) {
			t.Error(r)
		}
	}
}
