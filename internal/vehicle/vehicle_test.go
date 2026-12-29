package vehicle

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 28, 6, 0, 0, 0, time.UTC)

// east returns the longitude some metres east of -63 at 45° north.
func east(m float64) float64  { return -63 + m/(perDegree*math.Cos(45*math.Pi/180)) }
func north(m float64) float64 { return 45 + m/perDegree }

func ptr[T any](v T) *T { return &v }

// drive goes along points at a speed, with a fix every so often.
func drive(start time.Time, every time.Duration, kmh float64, w Work, points ...[2]float64) []Fix {
	var out []Fix
	at, left := start, 0.0
	step := kmh / 3.6 * every.Seconds()
	for i := range len(points) - 1 {
		a, b := points[i], points[i+1]
		x, y := flat(a[0], a[1], b[0], b[1])
		l := math.Hypot(x, y)
		h := math.Mod(math.Atan2(x, y)*180/math.Pi+360, 360)
		for left <= l {
			k := left / l
			out = append(out, Fix{Time: at, Lat: a[0] + k*(b[0]-a[0]), Lon: a[1] + k*(b[1]-a[1]), Speed: ptr(kmh), Heading: ptr(h), Work: w})
			at, left = at.Add(every), left+step
		}
		left -= l
	}
	return out
}

func about(t *testing.T, what string, got, want, off float64) {
	t.Helper()
	if math.Abs(got-want) > off {
		t.Fatalf("%s: got %v, want about %v", what, got, want)
	}
}

func TestSetup(t *testing.T) {
	s, err := ParseSetup(json.RawMessage(`{"kind":"plow","plate":"P-12","inputs":{"1":{"stream":"plow.down","invert":true},"9":{"stream":"spreader.rate","scale":0.1}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.Inputs["1"].Value(0) != 1 || s.Inputs["1"].Value(1) != 0 || s.Inputs["9"].Value(1253) != 125.3 {
		t.Fatal(s)
	}
	for _, bad := range []string{`{"kinds":1}`, `{"inputs":{"0":{"stream":"a"}}}`, `{"inputs":{"01":{"stream":"a"}}}`, `{"inputs":{"1":{"stream":"a b"}}}`, `{"inputs":{"1":{"stream":"latitude"}}}`, `[]`} {
		if _, err := ParseSetup(json.RawMessage(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestFixes(t *testing.T) {
	var pts []Point
	add := func(after time.Duration, stream string, v any) {
		p := Point{Time: t0.Add(after), Stream: stream}
		switch x := v.(type) {
		case float64:
			p.Num = &x
		case string:
			p.Text = &x
		}
		pts = append(pts, p)
	}
	add(-10*time.Minute, PlowDown, 1.0)
	add(-10*time.Minute, Latitude, 45.0)
	add(-10*time.Minute, Longitude, -63.0)
	add(0, Latitude, 45.0)
	add(0, Longitude, -63.0)
	add(0, Rate, 120.0)
	add(0, Material, "salt")
	add(10*time.Second, Latitude, 46.0) // 111 km away
	add(10*time.Second, Longitude, -63.0)
	add(20*time.Second, Latitude, 45.0) // without its longitude
	add(30*time.Second, Latitude, 45.0)
	add(30*time.Second, Longitude, -63.001)
	add(30*time.Second, PlowDown, "false")
	add(30*time.Second, SpreaderOn, 0.0)
	add(2*time.Hour, Latitude, 45.0)
	add(2*time.Hour, Longitude, -63.0)
	f := Fixes(pts, t0)
	if len(f) != 3 {
		t.Fatal(len(f), f)
	}
	if !f[0].Plow || !f[0].Spread || *f[0].Rate != 120 || f[0].Material != "salt" {
		t.Fatal("what was known before counts", f[0])
	}
	if f[1].Plow || f[1].Spread || f[1].Rate != nil {
		t.Fatal(f[1])
	}
	if f[2].Spread || f[2].Material != "" {
		t.Fatal("an old rate counts", f[2])
	}
	// Carried somewhere else while off: believed after some fixes.
	pts = nil
	for i := range 10 {
		lat := 45.0
		if i > 3 {
			lat = 46
		}
		add(time.Duration(i)*10*time.Second, Latitude, lat)
		add(time.Duration(i)*10*time.Second, Longitude, -63.0)
	}
	if f = Fixes(pts, t0); len(f) != 7 || f[6].Lat != 46 {
		t.Fatal(len(f))
	}
}

func TestTrips(t *testing.T) {
	work := Work{Plow: true, Spread: true, Rate: ptr(100.0)}
	a, b := [2]float64{45, east(0)}, [2]float64{45, east(10000)}
	f := drive(t0, 10*time.Second, 40, work, a, b)
	rest := func(from time.Time, at [2]float64, d time.Duration) {
		for x := time.Duration(0); x < d; x += 30 * time.Second {
			jitter := float64(x/(30*time.Second)%2) * 5
			f = append(f, Fix{Time: from.Add(x), Lat: at[0] + jitter/perDegree, Lon: at[1], Speed: ptr(0.0)})
		}
	}
	end := f[len(f)-1].Time.Add(10 * time.Second)
	rest(end, b, 3*time.Minute) // a light
	f = append(f, drive(f[len(f)-1].Time.Add(10*time.Second), 10*time.Second, 40, Work{}, b, a)...)
	end = f[len(f)-1].Time.Add(10 * time.Second)
	rest(end, a, time.Hour)
	f = append(f, drive(f[len(f)-1].Time.Add(10*time.Second), 10*time.Second, 80, Work{}, a, b)...)
	trips := Trips(f)
	if len(trips) != 2 {
		t.Fatalf("%d trips: %+v", len(trips), trips)
	}
	x := trips[0]
	about(t, "km", x.Km, 20, 0.3)
	about(t, "plowed", x.PlowedKm, 10, 0.2)
	about(t, "kg", x.Kg, 1000, 20)
	if !x.Start.Equal(t0) || !x.End.Equal(end) || x.Ongoing || x.TopSpeed != 40 {
		t.Fatalf("%+v, want the end %v", x, end)
	}
	if y := trips[1]; !y.Ongoing || y.TopSpeed != 80 || y.PlowedKm != 0 {
		t.Fatalf("%+v", y)
	}
	// Without speeds, and with a tracker that is switched off with the key.
	g := drive(t0, 30*time.Second, 50, Work{}, a, b)
	g = append(g, drive(t0.Add(3*time.Hour), 30*time.Second, 50, Work{}, b, a)...)
	for i := range g {
		g[i].Speed, g[i].Heading = nil, nil
	}
	if trips = Trips(g); len(trips) != 2 || trips[0].Ongoing || !trips[1].Ongoing {
		t.Fatalf("%+v", trips)
	}
	if n := len(Track(f, 100)); n < 80 || n > 110 {
		t.Fatal(n)
	}
	if n := len(Trips(nil)); n != 0 {
		t.Fatal(n)
	}
}

func TestPasses(t *testing.T) {
	west := &Road{ID: "west", Path: [][2]float64{{45, east(0)}, {45, east(1500)}, {45, east(3000)}}}
	eastern := &Road{ID: "east", Path: [][2]float64{{45, east(3010)}, {45, east(6000)}}}
	cross := &Road{ID: "cross", Path: [][2]float64{{north(-1000), east(1500)}, {north(1000), east(1500)}}}
	ramp := &Road{ID: "ramp", OneWay: true, Path: [][2]float64{{north(10), east(0)}, {north(10), east(3000)}}}
	net := NewNet([]*Road{west, eastern, cross})
	work := Work{Plow: true, Spread: true, Rate: ptr(120.0), Liquid: ptr(10.0), Material: "salt"}
	a, b := [2]float64{45, east(-500)}, [2]float64{45, east(6500)}

	// Every half a minute at 60 km/h is every 500 m.
	for _, every := range []time.Duration{time.Second, 10 * time.Second, 30 * time.Second} {
		ps := net.Passes(drive(t0, every, 60, work, a, b))
		if len(ps) != 2 {
			t.Fatalf("%v: %+v", every, ps)
		}
		for i, r := range []*Road{west, eastern} {
			p := ps[i]
			if p.Road != r.ID || p.Back || p.Material != "salt" {
				t.Fatalf("%v: %+v", every, p)
			}
			if at, share := Since(r.Length(), []Pass{p}, func(p Pass) []Range { return p.Plowed }); !at.Equal(p.End) || share < WholeFrom {
				t.Fatalf("%v: %s is plowed to %v", every, r.ID, share)
			}
			about(t, "kg", *p.Kg, p.Metres/1000*120, 0.1)
			about(t, "litres", *p.Litres, p.Metres/1000*10, 0.1)
		}
	}
	back := net.Passes(drive(t0, 10*time.Second, 60, Work{}, b, a))
	if len(back) != 2 || !back[0].Back || back[0].Road != "east" || len(back[0].Plowed) != 0 || back[0].Kg != nil {
		t.Fatalf("%+v", back)
	}
	// Against a one-way road, and along it.
	one := NewNet([]*Road{ramp})
	if ps := one.Passes(drive(t0, 10*time.Second, 60, Work{}, b, a)); len(ps) != 0 {
		t.Fatalf("%+v", ps)
	}
	if ps := one.Passes(drive(t0, 10*time.Second, 60, Work{}, a, b)); len(ps) != 1 {
		t.Fatalf("%+v", ps)
	}
	// There and back within minutes is two passes; the fix beside the road,
	// slow or standing, does not end one.
	f := drive(t0, 5*time.Second, 50, work, [2]float64{45, east(0)}, [2]float64{45, east(2900)}, [2]float64{45, east(0)})
	f[30].Speed, f[30].Heading = ptr(0.0), nil
	if ps := net.Passes(f); len(ps) != 2 || ps[0].Back == ps[1].Back {
		t.Fatalf("%+v", ps)
	}
	// Parked on it all day, and a road crossed.
	var parked []Fix
	for i := range 1000 {
		parked = append(parked, Fix{Time: t0.Add(time.Duration(i) * time.Minute), Lat: 45 + float64(i%3)*3/perDegree, Lon: east(1000 + float64(i%5)*4), Speed: ptr(float64(i % 3)), Work: work})
	}
	if ps := net.Passes(parked); len(ps) != 0 {
		t.Fatalf("%+v", ps)
	}
}

func TestSince(t *testing.T) {
	plowed := func(p Pass) []Range { return p.Plowed }
	half := func(h int, a, b float64) Pass {
		return Pass{End: t0.Add(time.Duration(h) * time.Hour), Plowed: []Range{{a, b}}}
	}
	at, share := Since(1000, []Pass{half(5, 0, 500), half(4, 0, 600), half(3, 450, 1000), half(1, 0, 1000)}, plowed)
	if !at.Equal(t0.Add(3*time.Hour)) || share != 1 {
		t.Fatal(at, share)
	}
	if at, share = Since(1000, []Pass{half(5, 0, 500)}, plowed); !at.IsZero() || share != 0.5 {
		t.Fatal(at, share)
	}
}
