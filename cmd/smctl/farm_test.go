package main

import (
	"math"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/farm"
)

func TestFarmWeather(t *testing.T) {
	low := time.Date(2026, 5, 14, 8, 0, 0, 0, time.UTC)
	w := farmWeather{low: low, min: -0.5}
	if air, _, wind, _ := w.at(low); math.Abs(air+0.5) > 1e-9 || wind > 1 {
		t.Fatal(air, wind)
	}
	if air, _, _, _ := w.at(low.Add(-farmDay)); math.Abs(air-1.9) > 1e-9 {
		t.Fatal(air)
	}
	last, _, _, _ := w.at(low.Add(-20 * farmDay))
	for at := low.Add(-20 * farmDay); at.Before(low.Add(3 * farmDay)); at = at.Add(10 * time.Minute) {
		air, dew, _, _ := w.at(at)
		if math.Abs(air-last) > 1 || dew > air || air < -0.5-1e-9 || air > 25 {
			t.Fatalf("%v: %.2f after %.2f, dew point %.2f", at, air, last, dew)
		}
		last = air
	}
}

func TestFarmFields(t *testing.T) {
	for _, f := range append(farmFields, potatoField) {
		if f.crop != "potato" && f.pick() == "" || f.stage != "" && f.pick() != f.stage {
			t.Errorf("%s: stage %q is not one of %s", f.name, f.stage, f.crop)
		}
		if a := farm.Hectares(f.area(45, -64)); a < 2 || a > 20 {
			t.Errorf("%s has %.1f ha", f.name, a)
		}
	}
}
