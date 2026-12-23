package engine

import (
	"math"
	"testing"
	"time"
)

func wind(pairs ...[2]float64) []windReading {
	out := make([]windReading, len(pairs))
	for i, p := range pairs {
		out[i] = windReading{speed: p[0], dir: p[1], hasDir: true}
	}
	return out
}

func TestWindStats(t *testing.T) {
	deg := func(rad float64) float64 { return rad * 180 / math.Pi }
	cases := []struct {
		name  string
		in    []windReading
		mean  float64
		extra map[string]float64 // expected; NaN means absent
	}{
		{"across north", wind([2]float64{5, 350}, [2]float64{5, 10}), 5,
			map[string]float64{windDir: 0, windVectorSpeed: 5 * math.Cos(math.Pi/18), windStddev: 0}},
		{"weighted by speed", wind([2]float64{3, 0}, [2]float64{4, 90}), 3.5,
			map[string]float64{windDir: 53.13, windVectorSpeed: 2.5, windMin: 3, windMax: 4, windMaxDir: 90, windStddev: 0.5}},
		{"north is 0, not 360", wind([2]float64{2, 360}), 2, map[string]float64{windDir: 0, windMaxDir: 0, windDirStddev: 0}},
		{"opposite winds cancel", wind([2]float64{5, 90}, [2]float64{5, 270}), 5,
			map[string]float64{windDir: math.NaN(), windVectorSpeed: 0}},
		{"calm has no direction", wind([2]float64{0, 123}, [2]float64{0, 7}), 0,
			map[string]float64{windDir: math.NaN(), windDirStddev: math.NaN(), windMaxDir: math.NaN(), windVectorSpeed: 0, windMax: 0}},
		{"calm lowers the vector speed only", wind([2]float64{4, 200}, [2]float64{0, 20}), 2,
			map[string]float64{windDir: 200, windDirStddev: 0, windVectorSpeed: 2}},
		{"no direction", []windReading{{speed: 1}, {speed: 3}}, 2,
			map[string]float64{windMin: 1, windMax: 3, windStddev: 1, windDir: math.NaN(), windVectorSpeed: math.NaN(), windMaxDir: math.NaN()}},
		// Yamartino by hand: two winds 90° apart give eps = sqrt(1/2).
		{"direction spread", wind([2]float64{5, 45}, [2]float64{5, 135}), 5,
			map[string]float64{windDir: 90, windDirStddev: deg(math.Pi / 4 * (1 + 0.1547005383792515*math.Pow(0.5, 1.5)))}},
	}
	for _, c := range cases {
		mean, extra, ok := windStats(c.in)
		if !ok || !near(mean, c.mean) {
			t.Errorf("%s: mean %v (%v), want %v", c.name, mean, ok, c.mean)
		}
		for k, want := range c.extra {
			got, has := extra[k]
			if math.IsNaN(want) {
				if has {
					t.Errorf("%s: %s = %v, want none", c.name, k, got)
				}
			} else if !has || !near(got, want) {
				t.Errorf("%s: %s = %v (%v), want %v", c.name, k, got, has, want)
			}
		}
	}
	if _, _, ok := windStats(nil); ok {
		t.Error("an empty window must report nothing")
	}
}

// For a steady spread of directions the Yamartino estimate must be close to
// the plain standard deviation.
func TestWindDirStddevMatchesPlain(t *testing.T) {
	var rs []windReading
	sq := 0.0
	for d := -20.0; d <= 20; d++ {
		rs = append(rs, windReading{speed: 6, dir: math.Mod(d+360, 360), hasDir: true})
		sq += d * d
	}
	_, extra, _ := windStats(rs)
	if plain := math.Sqrt(sq / 41); math.Abs(extra[windDirStddev]-plain) > 0.2 || extra[windDir] != 0 {
		t.Fatalf("dir %v ± %v, want 0 ± %v", extra[windDir], extra[windDirStddev], plain)
	}
}

// The published formulas, worked by hand: 2 at 0° and 6 at 90°.
func TestWindReferenceFormulas(t *testing.T) {
	_, extra, _ := windStats(wind([2]float64{2, 0}, [2]float64{6, 90}))
	u := math.Sqrt(6*6+2*2) / 2 // resultant speed; the mean speed is 4
	want := map[string]float64{
		windVectorSpeed: u,
		windDir:         71.57, // atan2(6, 2): the strong wind counts more
		windUnitDir:     45,    // both count the same
		windDirStddevW:  180 / math.Pi * math.Sqrt(2*(1-u/4)),
	}
	for k, w := range want {
		if !near(extra[k], w) {
			t.Errorf("%s = %v, want %v", k, extra[k], w)
		}
	}
	// 359° and 1° average to north.
	_, extra, _ = windStats(wind([2]float64{5, 359}, [2]float64{5, 1}))
	if extra[windDir] != 0 || extra[windUnitDir] != 0 {
		t.Errorf("359° and 1°: %v", extra)
	}
	// Calm readings and speeds without a direction leave the deviation alone.
	rs := wind([2]float64{5, 80}, [2]float64{7, 100})
	_, a, _ := windStats(rs)
	_, b, _ := windStats(append(rs, windReading{speed: 0, dir: 200, hasDir: true}, windReading{speed: 9}))
	if !near(a[windDirStddevW], b[windDirStddevW]) || !near(a[windDirStddev], b[windDirStddev]) {
		t.Errorf("deviation moved: %v, %v", a, b)
	}
	// For small swings both deviations agree with each other: about 10°.
	if math.Abs(a[windDirStddevW]-10) > 0.3 || math.Abs(a[windDirStddev]-10) > 0.3 {
		t.Errorf("deviations %v and %v, want about 10", a[windDirStddevW], a[windDirStddev])
	}
}

// The README's calculation for sensors that report components.
func TestWindFromComponents(t *testing.T) {
	c, err := CompileCalc([]byte(`{"source": {"labels": {"kind": "sonic"}}, "outputs": [
		{"stream": "wind_speed", "expr": "sqrt(wind_u * wind_u + wind_v * wind_v)"},
		{"stream": "wind_direction", "expr": "(degrees(atan2(-wind_u, -wind_v)) + 360) % 360"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct{ u, v, speed, dir float64 }{
		{0, -5, 5, 0}, {-5, 0, 5, 90}, {0, 5, 5, 180}, {5, 0, 5, 270}, {3, 4, 5, 216.86989764584402},
	} {
		env := map[string]any{"wind_u": x.u, "wind_v": x.v}
		for i, want := range []float64{x.speed, x.dir} {
			got, err := c.outputs[i].Eval(env)
			if f, _ := got.(float64); err != nil || !near(f, want) {
				t.Errorf("u %v v %v: %v (%v), want %v", x.u, x.v, got, err, want)
			}
		}
	}
}

func TestPairWind(t *testing.T) {
	sec := func(s int, v float64) Sample {
		return Sample{TS: t0.Add(time.Duration(s) * time.Second), Num: v, IsN: true}
	}
	prev := sec(-20, 10)
	speeds := []Sample{sec(0, 1), sec(100, 2), sec(120, -999), sec(200, 3), sec(400, 4), sec(500, 5)}
	dirs := []Sample{sec(90, 20), sec(101, 30), sec(199, 999), sec(230, 40), sec(500, 50)}
	got := pairWind(speeds, dirs, &prev)
	want := []windReading{{1, 10, true}, {2, 30, true}, {3, 40, true}, {4, 0, false}, {5, 50, true}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("reading %d = %v, want %v", i, got[i], want[i])
		}
	}
	if rs := pairWind(speeds[:1], nil, nil); len(rs) != 1 || rs[0].hasDir {
		t.Errorf("without directions: %v", rs)
	}
}

func TestWindSpecValidation(t *testing.T) {
	spec := func(stream, dir, out string, fn Fn) *FlowSpec {
		return &FlowSpec{Source: FlowSource{DeviceID: "d", Stream: stream, DirectionStream: dir},
			Aggregate: FlowAggregate{Fn: fn, Window: Duration(10 * time.Minute)}, Output: FlowOutput{Stream: out}}
	}
	if err := spec("ws", "wd", "wind_10m", FnWind).Validate(); err != nil {
		t.Fatal(err)
	}
	long := "a234567890123456789012345678901234567890123456789012345678901"
	for _, s := range []*FlowSpec{
		spec("ws", "", "wind", FnWind), spec("ws", "ws", "wind", FnWind), spec("ws", "wd", "wd", FnWind),
		spec("ws", "wind.dir", "wind", FnWind), spec("ws", "wd", long, FnWind), spec("ws", "wd", "avg", FnAvg),
	} {
		if s.Validate() == nil {
			t.Errorf("accepted %+v", s)
		}
	}
}

func TestWindFlow(t *testing.T) {
	f := newFixture(t, "engine_wind")
	a := f.device("mast-a", map[string]string{"kind": "wx"})
	b := f.device("mast-b", map[string]string{"kind": "wx"})
	start := f.now.Add(-time.Hour)
	for m := range 60 { // one reading a minute, swinging around north
		ts := start.Add(time.Duration(m) * time.Minute)
		dir := 350.0
		if m%2 == 1 {
			dir = 10
		}
		if err := f.db.WritePoints(f.ctx, a, ts, map[string]any{"ws": float64(4 + 2*(m%2)), "wd": dir}); err != nil {
			t.Fatal(err)
		}
		if err := f.db.WritePoints(f.ctx, b, ts, map[string]any{"ws": 10.0, "wd": 90.0}); err != nil {
			t.Fatal(err)
		}
	}
	for win, n := range map[string]int{"2m": 29, "10m": 5, "1h": 0} { // the last window is inside the grace period
		out := "wind_" + win
		fl := f.flow(out, map[string]any{
			"source":    map[string]any{"labels": map[string]string{"kind": "wx"}, "stream": "ws", "directionStream": "wd"},
			"aggregate": map[string]any{"fn": "wind", "window": win, "grace": "1m"},
			"output":    map[string]any{"stream": out},
		}, start)
		f.run(fl.ID)
		mean, dir := f.points(a, out), f.points(a, out+".dir")
		if len(mean) != n || len(dir) != n {
			t.Fatalf("%s: %d means, %d directions, want %d", win, len(mean), len(dir), n)
		}
		if n == 0 {
			continue
		}
		if mean[start] != 5 || f.points(a, out+".max")[start] != 6 || f.points(a, out+".max_dir")[start] != 10 {
			t.Errorf("%s: mean %v", win, mean[start])
		}
		// 4 at 350° and 6 at 10°: just east of north.
		if d := dir[start]; math.Abs(d-2.02) > 0.01 {
			t.Errorf("%s: direction %v, want 2.02", win, d)
		}
		if d := f.points(b, out+".dir")[start]; d != 90 {
			t.Errorf("%s: mast b direction %v", win, d)
		}
	}

	// Hourly once the hour is final, pooled over both masts.
	mast := f.device("site", nil)
	fl := f.flow("site", map[string]any{
		"source":    map[string]any{"labels": map[string]string{"kind": "wx"}, "stream": "ws", "directionStream": "wd"},
		"aggregate": map[string]any{"fn": "wind", "window": "1h", "grace": "1m", "across": "group"},
		"output":    map[string]any{"stream": "wind_1h", "resourceId": mast},
	}, start)
	f.now = f.now.Add(2 * time.Minute)
	f.run(fl.ID)
	if got := f.points(mast, "wind_1h"); len(got) != 1 || got[start] != 7.5 {
		t.Errorf("site mean %v, want 7.5", got)
	}
}
