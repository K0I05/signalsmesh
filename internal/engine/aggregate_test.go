package engine

import (
	"math"
	"testing"
	"time"
)

var t0 = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

func at(min int, v float64) Sample {
	return Sample{TS: t0.Add(time.Duration(min) * time.Minute), Num: v, IsN: true}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestWindowFunctions(t *testing.T) {
	end := t0.Add(10 * time.Minute)
	ss := []Sample{at(0, 10), at(2, 20), at(5, 30), at(9, 40)}
	cases := []struct {
		fn   Fn
		want float64
	}{
		{FnAvg, 25}, {FnMin, 10}, {FnMax, 40}, {FnSum, 100}, {FnCount, 4},
		{FnFirst, 10}, {FnLast, 40}, {FnStddev, math.Sqrt(125)},
		{FnDelta, 30}, {FnRate, 30.0 / 600},
		// held: 10 for 2m, 20 for 3m, 30 for 4m, 40 for 1m = 20+60+120+40 = 240 value-minutes
		{FnTWA, 24}, {FnIntegral, 4},
	}
	for _, c := range cases {
		got, ok := Window(c.fn, ss, nil, t0, end, nil)
		if !ok || !near(got, c.want) {
			t.Errorf("%s = %v (%v), want %v", c.fn, got, ok, c.want)
		}
	}
}

func TestCounterResetAndBaseline(t *testing.T) {
	end := t0.Add(10 * time.Minute)
	prev := at(-1, 100)
	// 100 -> 105 -> reset to 3 -> 8: increase = 5 + 3 + 5 = 13
	got, ok := Window(FnDelta, []Sample{at(1, 105), at(4, 3), at(8, 8)}, &prev, t0, end, nil)
	if !ok || got != 13 {
		t.Fatalf("delta = %v, want 13", got)
	}
}

func TestCarryInAndStates(t *testing.T) {
	end := t0.Add(10 * time.Minute)
	prev := Sample{TS: t0.Add(-time.Hour), Txt: "on"}
	off := Sample{TS: t0.Add(6 * time.Minute), Txt: "off"}
	got, ok := Window(FnTimeInState, []Sample{off}, &prev, t0, end, "on")
	if !ok || got != 360 {
		t.Fatalf("time on = %v, want 360s", got)
	}
	// No samples in the window, but a value carried in: power held at 2 kW for 10m = 1/3 kWh.
	p := at(-5, 2)
	got, ok = Window(FnIntegral, nil, &p, t0, end, nil)
	if !ok || !near(got, 2.0/6) {
		t.Fatalf("integral = %v", got)
	}
	if _, ok := Window(FnAvg, nil, &p, t0, end, nil); ok {
		t.Fatal("avg of an empty window must report nothing")
	}
}

func TestGroup(t *testing.T) {
	end := t0.Add(10 * time.Minute)
	per := map[string][]Sample{"a": {at(0, 10), at(5, 20)}, "b": {at(1, 30)}}
	if got, _ := Group(FnAvg, per, nil, t0, end, nil); got != 20 {
		t.Fatalf("pooled avg = %v, want 20", got)
	}
	meters := map[string][]Sample{"a": {at(0, 0), at(9, 5)}, "b": {at(0, 100), at(9, 103)}}
	if got, _ := Group(FnDelta, meters, nil, t0, end, nil); got != 8 {
		t.Fatalf("group delta = %v, want 8", got)
	}
}
