package winter

import (
	"fmt"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

var six = time.Date(2026, 1, 5, 22, 0, 0, 0, time.UTC)

// route is 20 km of road with a bridge, the same weather everywhere.
func route(setup Setup, sky func(h int) roadcast.Sky) Input {
	in := Input{Setup: setup, Guide: Usual(), At: six}
	for i := range 20 {
		x := Piece{RoadID: "a", From: float64(i) * 1000, To: float64(i+1) * 1000, Road: roadcast.Road{Lat: 47, Lon: -66, Traffic: 1, Bridge: i == 7}}
		if i >= 10 {
			x.RoadID, x.From, x.To = "b", x.From-10000, x.To-10000
		}
		for h := range Hours + 1 {
			s := sky(h)
			if x.Road.Bridge {
				s.Road -= 1.5
			}
			x.Sky = append(x.Sky, s)
			x.Ice = append(x.Ice, 0.3)
		}
		in.Pieces = append(in.Pieces, x)
	}
	return in
}

func usual(t *testing.T, more string) Setup {
	t.Helper()
	s, err := ParseSetup([]byte(`{"enabled": true, "roads": ["a", "b"], "salt": true` + more + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func option(p Plan, key string) Option {
	for _, o := range p.Options {
		if o.Key == key {
			return o
		}
	}
	return Option{}
}

func show(t *testing.T, p Plan) {
	t.Helper()
	for _, o := range p.Options {
		s := fmt.Sprintf("%s same=%v bad %.1f ice %.1f salt %.2f sand %.1f lane-km %.0f:", o.Key, o.Same, o.Bad, o.IceBad, o.Salt, o.Sand, o.LaneKm)
		for _, a := range o.Acts {
			s += fmt.Sprintf(" [%s plow=%v %s %.0f whole=%v %s %.1f° %.1fmm]", a.At.Format("15h"), a.Plow, a.Material, a.Rate, a.Whole, a.Why.Kind, a.Why.Temp, a.Why.Water)
		}
		t.Log(s)
	}
}

// snowy has snow from hour 4 to 11, 1 mm of water an hour.
func snowy(road, mm float64) func(int) roadcast.Sky {
	return func(h int) roadcast.Sky {
		s := roadcast.Sky{Road: road, Air: road - 1, Dew: road - 2.5, Wind: 4, Snow: 1}
		if h >= 4 && h < 12 {
			s.Precip = mm
		}
		return s
	}
}

func TestSnow(t *testing.T) {
	p := Make(route(usual(t, ""), snowy(-3, 1)), 2)
	show(t, p)
	best, none, plow := option(p, Advised), option(p, Nothing), option(p, PlowOnly)
	if len(best.Acts) < 4 || best.Acts[0].Material != "salt" || best.Acts[0].Rate < 28 || best.Acts[0].Rate > 55 || !best.Acts[0].Whole {
		t.Fatalf("%+v", best.Acts)
	}
	if at := best.Acts[0].At.Sub(six); at < 2*time.Hour || at > 4*time.Hour {
		t.Error("the first one is after", at)
	}
	if !(best.Bad < plow.Bad && plow.Bad <= none.Bad && best.Salt > 1 && plow.Salt == 0 && none.LaneKm == 0) {
		t.Error("wrong order")
	}
	if !option(p, Wait).Same || option(p, Now).Same {
		t.Error("waiting 2 hours changes nothing, going now does")
	}
	later := option(Make(route(usual(t, ""), snowy(-3, 1)), 8), Wait)
	if later.Same || later.Bad <= best.Bad || later.Acts[0].At.Before(six.Add(8*time.Hour)) {
		t.Errorf("%+v", later)
	}

	// Too cold for salt.
	p = Make(route(usual(t, `, "sand": true`), snowy(-15, 1)), 2)
	show(t, p)
	best = option(p, Advised)
	if best.Salt != 0 || best.Sand == 0 || !best.Acts[0].Why.Cold {
		t.Errorf("%+v", best)
	}

	// Where snow may lie, there is little to do.
	p = Make(route(usual(t, `, "target": "snow"`), snowy(-3, 0.4)), 2)
	show(t, p)
	if n := len(option(p, Advised).Acts); n != 0 {
		t.Error(n, "treatments")
	}
}

func TestFrost(t *testing.T) {
	night := func(h int) roadcast.Sky {
		return roadcast.Sky{Road: 0.8 - 0.1*float64(h), Air: 1, Dew: 0.4, Wind: 2}
	}
	p := Make(route(usual(t, `, "brine": true`), night), 2)
	show(t, p)
	best := option(p, Advised)
	if len(best.Acts) == 0 || best.Acts[0].Material != "brine" || best.Acts[0].Whole || best.Acts[0].Plow || best.Acts[0].Why.Kind != Frost || best.Acts[0].Litres < 20 {
		t.Fatalf("%+v", best.Acts)
	}
	if q := best.Acts[0].Parts; len(q) != 1 || q[0] != (Part{"a", 7000, 8000}) {
		t.Error("the bridge comes first:", q)
	}
	if best.Bad >= option(p, Nothing).Bad/2 {
		t.Error("brine does not help")
	}
}

func TestFreezingRainAndNothing(t *testing.T) {
	rain := func(h int) roadcast.Sky {
		s := roadcast.Sky{Road: -2, Air: -0.5, Dew: -1, Wind: 3}
		if h >= 3 && h < 7 {
			s.Precip = 0.8
		}
		return s
	}
	p := Make(route(usual(t, ""), rain), 2)
	show(t, p)
	best := option(p, Advised)
	if best.Acts[0].Why.Kind != FreezingRain || best.Bad >= option(p, Nothing).Bad {
		t.Errorf("%+v", best)
	}
	mild := Make(route(usual(t, ""), func(int) roadcast.Sky { return roadcast.Sky{Road: 6, Air: 7, Dew: 2, Wind: 3} }), 2)
	if len(option(mild, Advised).Acts) != 0 || mild.Risk == nil || mild.Risk.Chance != 0.3 {
		t.Errorf("%+v", mild)
	}
}

func TestSetup(t *testing.T) {
	for _, bad := range []string{`{"enabled": true}`, `{"roads": ["a", "a"]}`, `{"trucks": 101}`, `{"target": "x"}`, `{"load": -1}`, `{"speed": 1}`, `[]`} {
		if _, err := ParseSetup([]byte(bad)); err == nil {
			t.Error("accepted", bad)
		}
	}
	s := usual(t, `, "trucks": 2`)
	if h := s.RoundHours(40); h != 1 {
		t.Error("round", h)
	}
	g := Usual()
	if err := g.Check(); err != nil {
		t.Error(err)
	}
	if r, ok := g.rate(Snow, -3); !ok || r.Least != 42 {
		t.Error(r, ok)
	}
	if _, ok := g.rate(Snow, -10); ok {
		t.Error("too cold")
	}
	if r, ok := g.rate(Snow, 3); !ok || r.Least != 28 {
		t.Error(r, ok)
	}
	g.Rates = append(g.Rates, Rate{Snow, -3, -2, 1, 2})
	if g.Check() == nil {
		t.Error("overlap accepted")
	}
}

func BenchmarkMake(b *testing.B) {
	s, _ := ParseSetup([]byte(`{"enabled": true, "roads": ["a"], "salt": true}`))
	in := route(s, snowy(-3, 1))
	for b.Loop() {
		Make(in, 2)
	}
}

// Salt is advised only where it changes something: not where rain on a road
// that warms up melts the ice as soon, but for a single short bridge.
func TestSaltIsWorthIt(t *testing.T) {
	for _, ice := range []float64{0.6, 1, 1.5} {
		for _, cold := range []float64{-0.4, -1.3, -1.7} {
			for wet := 2; wet <= 5; wet++ {
				in := route(usual(t, ""), func(h int) roadcast.Sky {
					s := roadcast.Sky{Road: 0.1, Wind: 3}
					if h == 0 {
						s.Road = cold
					} else if h > 2 {
						s.Road = min(6, 0.1+float64(h-2))
					}
					if h < wet {
						s.Precip = 3
					}
					s.Air, s.Dew = s.Road+1, s.Road+0.5
					return s
				})
				for i := range in.Pieces {
					in.Pieces[i].Road.Bridge = false
					in.Pieces[i].On.Surface.Ice = ice
				}
				p := Make(in, 2)
				if best, plow := option(p, Advised), option(p, PlowOnly); len(best.Acts) > 0 && best.Acts[0].Whole && plow.Bad-best.Bad < 0.1 {
					show(t, p)
					t.Errorf("ice %g, %g degrees, %d wet hours: salt changes nothing", ice, cold, wet)
				}
			}
		}
	}

	in := route(usual(t, ""), func(int) roadcast.Sky { return roadcast.Sky{Road: 1, Air: 1, Dew: -0.5, Wind: 2} })
	in.Pieces[7].To = in.Pieces[7].From + 60
	for h := range in.Pieces[7].Sky {
		in.Pieces[7].Sky[h].Road = -1.5
	}
	if o := option(Make(in, 2), Nothing); o.Bad > 0.1 {
		t.Fatal(o.Bad)
	}
	if o := option(Make(in, 2), Advised); len(o.Acts) == 0 || o.Acts[0].Whole || o.Acts[0].Material != "salt" {
		show(t, Make(in, 2))
		t.Error("the bridge is left to freeze")
	}
}
