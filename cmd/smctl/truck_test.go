package main

import (
	"math"
	"testing"
	"time"
)

func TestTruck(t *testing.T) {
	if _, err := newTruck("45,-63", 50, 0); err == nil {
		t.Fatal("a path with one corner")
	}
	if _, err := newTruck("45,-63 95,-63", 50, 0); err == nil {
		t.Fatal("a corner off the earth")
	}
	// 1 km north, at 36 km/h: 100 s, then 100 s of rest, and back.
	x, err := newTruck("45,-63 45.0089932,-63", 36, 100*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	x.plow, x.spread, x.rate = true, true, 125
	start := time.UnixMilli(int64(math.Round(2000 * 1000 * (x.length()/x.speed + x.rest.Seconds()))))
	at := func(s int) (float64, int, uint64) {
		r := x.at(start.Add(time.Duration(s) * time.Second))
		return (r.Lat - 45) * metresPerDegree, r.Heading, r.Values[9].Raw
	}
	for _, c := range []struct {
		s       int
		m       float64
		heading int
		rate    uint64
	}{{50, 500, 0, 1250}, {150, 1000, 0, 0}, {250, 500, 180, 1250}, {350, 0, 180, 0}} {
		if m, h, rate := at(c.s); math.Abs(m-c.m) > 1 || h != c.heading || rate != c.rate {
			t.Errorf("after %d s: %v m, %d°, %d", c.s, m, h, rate)
		}
	}
}
