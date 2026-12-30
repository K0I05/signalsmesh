package main

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/twin"
)

func TestArena(t *testing.T) {
	from := time.Date(2026, 1, 9, 18, 0, 0, 0, time.UTC)
	a := arenaPlay{from: from, to: from.Add(20 * time.Minute)}
	ice := func(minute int) float64 {
		return a.at(from.Add(time.Duration(minute) * time.Minute))["Ice sensor"]["ice_temperature"].(float64)
	}
	if v := ice(-1); v > -5.2 {
		t.Error("before", v)
	}
	if v := ice(5); v < -3.2 {
		t.Error("too cold after 5 minutes", v)
	}
	if v := ice(19); v > 0 || v < -1 {
		t.Error("at the end", v)
	}
	if v := ice(60); math.Abs(v-iceGoal) > 0.4 {
		t.Error("an hour later", v)
	}
	if a.at(from)["Brine pump"]["running"] != 0 || a.at(a.to)["Brine pump"]["running"] != 1 {
		t.Error("the pump")
	}
	known := map[string]bool{}
	for _, x := range arenaThings {
		known[x.name] = true
		if x.device != (a.at(from)[x.name] != nil) {
			t.Error("no readings for", x.name)
		}
	}
	for _, r := range arenaRelations {
		if !known[r[0]] || !known[r[2]] || !slices.Contains(twin.Kinds, r[1]) || r[3] != "" && !slices.Contains(twin.Media, r[3]) {
			t.Error(r)
		}
	}
}
