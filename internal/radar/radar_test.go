package radar

import (
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/geomet"
)

func road() Place {
	return Place{Line: []geomet.Point{{Lat: 44.6, Lon: -63.6}, {Lat: 44.9, Lon: -63.4}}}
}

func field(a geomet.Area, step func(p geomet.Point) uint8) *geomet.Field {
	f := &geomet.Field{Area: a, Steps: make([]uint8, a.W*a.H)}
	for y := range a.H {
		for x := range a.W {
			f.Steps[y*a.W+x] = step(a.Center(x, y))
		}
	}
	return f
}

func TestSetup(t *testing.T) {
	for _, bad := range []string{`{`, `[]`, `{"on": true}`, `{"within": 0.5}`, `{"within": 80}`, `{"from": "none"}`, `{"from": "strong"}`} {
		if _, err := ParseSetup([]byte(bad)); err == nil {
			t.Errorf("%s is taken", bad)
		}
	}
	if s, err := ParseSetup([]byte(`{"enabled": true}`)); err != nil || s.within() != 5 || s.from() != 2 {
		t.Fatal(s, err)
	}
}

func TestCells(t *testing.T) {
	p := road()
	g := Groups([]Place{p})
	if len(g) != 1 {
		t.Fatal(g)
	}
	cells := p.Cells(g[0].Area)
	// 37 km long and 10 km wide with round ends is about 450 km².
	km2 := float64(len(cells)) * geomet.CellLat * kmLat * geomet.CellLon * kmLat * 0.71
	if km2 < 420 || km2 > 480 {
		t.Fatalf("%.0f km²", km2)
	}
	if d := p.away(geomet.Point{Lat: 44.6, Lon: -63.7}); d < 7.8 || d > 8 {
		t.Fatal(d)
	}
	if (Place{Line: []geomet.Point{{Lat: 44, Lon: -60}, {Lat: 44, Lon: -70}}}).Check() == nil {
		t.Fatal("a road of 800 km is taken")
	}
	far := Place{Line: []geomet.Point{{Lat: 60, Lon: -100}}}
	if n := len(Groups([]Place{p, far, p})); n != 2 {
		t.Fatal(n)
	}
}

func TestRateLeavesOutSpecks(t *testing.T) {
	p := road()
	a := Groups([]Place{p})[0].Area
	x, y := a.Cell(p.Line[0])
	f := field(a, func(geomet.Point) uint8 { return 0 })
	f.Steps[y*a.W+x], f.Steps[y*a.W+x+1] = 9, 9
	if r := Rate(f, geomet.Scales[geomet.Rain], p.Cells(a)); r != 0 {
		t.Fatal(r)
	}
	f.Steps[(y+1)*a.W+x] = 3
	if r := Rate(f, geomet.Scales[geomet.Rain], p.Cells(a)); r != 2 {
		t.Fatal(r)
	}
}

func TestKindIsThatOfTheNearestClouds(t *testing.T) {
	p := road()
	a := Groups([]Place{p})[0].Area
	// Snow 40 km to the west, rain far to the south.
	f := field(a, func(q geomet.Point) uint8 {
		switch {
		case q.Lon < -64.1:
			return 4
		case q.Lat < 44.1:
			return 1
		}
		return 0
	})
	if k := KindAt(f, p); k != geomet.SnowFall {
		t.Fatal(k)
	}
	if k := KindAt(field(a, func(geomet.Point) uint8 { return 0 }), p); k != geomet.NoFall {
		t.Fatal(k)
	}
	i := 0
	if k := KindAt(field(a, func(geomet.Point) uint8 { i++; return []uint8{1, 1, 10}[i%3] }), p); k != geomet.FreezingRain {
		t.Fatal(k)
	}
}

func TestLook(t *testing.T) {
	now := time.Date(2026, 12, 28, 20, 0, 0, 0, time.UTC)
	times := []time.Time{now, now.Add(12 * time.Minute), now.Add(24 * time.Minute)}
	o := Look(Setup{}, geomet.RainFall, times, []float64{0.1, 0, 4})
	if o.Now || o.Since == nil || !o.Since.Equal(times[2]) || o.Top() != 3 || o.Unit != "mm/h" || o.Freezing {
		t.Fatalf("%+v", o)
	}
	if o = Look(Setup{From: "heavy"}, geomet.RainFall, times, []float64{0, 0, 4}); o.Since != nil {
		t.Fatalf("%+v", o)
	}
	if o = Look(Setup{From: "heavy"}, geomet.FreezingRain, times, []float64{0, 0.1, 0}); !o.Freezing || o.Now {
		t.Fatalf("%+v", o)
	}
	if o = Look(Setup{}, geomet.SnowFall, times, []float64{1, 1, 2}); !o.Now || o.Unit != "cm/h" || o.Top() != 4 {
		t.Fatalf("%+v", o)
	}
}
