package geomet_test

import (
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	. "github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/geomet/geomettest"
	"github.com/K0I05/signalsmesh/internal/roadcast"
)

func TestFetch(t *testing.T) {
	run := time.Date(2026, 1, 10, 6, 0, 0, 0, time.UTC)
	snowFrom := run.Add(10 * time.Hour)
	s := &geomettest.Service{Run: func() time.Time { return run }, At: func(lat, lon float64, at time.Time) roadcast.Weather {
		sun, sky, snow := 100.0, 250.0, 1.0
		w := roadcast.Weather{Air: lat - 45, Dew: lon + 60, Wind: 3, Cloud: 0.4, Solar: &sun, Longwave: &sky}
		if at.After(snowFrom) {
			w.Precip, w.Snow = 1.5, &snow
		}
		return w
	}}
	srv := httptest.NewServer(s)
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), URL: srv.URL}
	got, err := c.Latest(t.Context())
	if err != nil || !got.Equal(run) {
		t.Fatal(got, err)
	}
	a, name := Snap(44.65, -63.57)
	b, _ := Snap(45.9, -62.3)
	if name != "44.6400,-63.5700" {
		t.Fatal(name)
	}
	now := run.Add(7*time.Hour + 20*time.Minute)
	list, err := c.Fetch(t.Context(), []Point{a, b}, run, now)
	if err != nil {
		t.Fatal(err)
	}
	if n := s.Requests.Load(); int(n) != Requests(run, now)+1 {
		t.Fatalf("%d requests", n)
	}
	for i, p := range []Point{a, b} {
		w := list[i]
		if w[0].Time.After(now) || w[len(w)-1].Time.Before(now.Add(30*time.Hour)) {
			t.Fatal(w[0].Time, w[len(w)-1].Time)
		}
		for _, x := range w {
			if math.Abs(x.Air-(p.Lat-45)) > 0.03 || math.Abs(x.Dew-min(p.Lon+60, x.Air)) > 0.04 || x.Cloud < 0.39 || x.Cloud > 0.41 {
				t.Fatalf("%+v at %v", x, p)
			}
			if math.Abs(*x.Solar-100) > 0.5 || math.Abs(*x.Longwave-250) > 0.5 {
				t.Fatal(*x.Solar, *x.Longwave)
			}
			want := 0.0
			if x.Time.After(snowFrom) {
				want = 1.5
			}
			if math.Abs(x.Precip-want) > 0.01 || want > 0 && (x.Snow == nil || *x.Snow < 0.99) {
				t.Fatalf("%s: %g", x.Time, x.Precip)
			}
		}
	}
	far, _ := Snap(-33, 151)
	if _, err := c.Fetch(t.Context(), []Point{far}, run, now); !errors.Is(err, ErrOutside) {
		t.Fatal(err)
	}
	s.Down.Store(true)
	if _, err := c.Fetch(t.Context(), []Point{a}, run, now); err == nil || errors.Is(err, ErrOutside) {
		t.Fatal(err)
	}
}

func TestLatestNotThere(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html><p>Sorry")) }))
	defer srv.Close()
	if _, err := (&Client{HTTP: srv.Client(), URL: srv.URL}).Latest(t.Context()); err == nil {
		t.Fatal("found one")
	}
}

func TestGroups(t *testing.T) {
	g := Groups([]Point{{Lat: 44.1, Lon: -63.9}, {Lat: 45.9, Lon: -62.1}, {Lat: 46.1, Lon: -62.1}, {Lat: -0.5, Lon: 0.5}})
	if len(g) != 3 {
		t.Fatal(g)
	}
}

func FuzzTIFF(f *testing.F) {
	good := geomettest.TIFF(3, 2, -64, 45, 0.03, 0.0225, []float32{1, 2, 3, 4, 5, 6})
	f.Add(good)
	f.Add(good[:60])
	f.Add([]byte("II*\x00\xff\xff\xff\xff"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if g, err := ParseTIFF(b); err == nil {
			ValueAt(g, Point{Lat: 44.99, Lon: -63.95})
		}
	})
	g, err := ParseTIFF(good)
	if err != nil || ValueAt(g, Point{Lat: 44.97, Lon: -63.95}) != 5 || !math.IsNaN(ValueAt(g, Point{Lat: 44, Lon: -63.95})) {
		f.Fatal(g, err)
	}
}

func TestRadar(t *testing.T) {
	newest := time.Date(2026, 12, 28, 20, 30, 0, 0, time.UTC)
	s := &geomettest.Service{Radar: func() time.Time { return newest }, Echo: func(lat, lon float64, at time.Time) geomettest.Echo {
		switch {
		case lat > 47:
			return geomettest.Echo{Unseen: true}
		case lon < -64+at.Sub(newest).Hours():
			return geomettest.Echo{Fall: SnowFall, Rate: 1.2}
		}
		return geomettest.Echo{}
	}}
	srv := httptest.NewServer(s)
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), URL: srv.URL}
	r, err := c.Radar(t.Context())
	if err != nil || !r.Newest.Equal(newest) || !r.Run.Equal(newest) || !r.Until.Equal(newest.Add(72*time.Minute)) || !r.Oldest.Equal(newest.Add(-3*time.Hour)) {
		t.Fatalf("%+v, %v", r, err)
	}
	now, later := Frame{Time: newest}, Frame{Time: newest.Add(time.Hour), Run: newest}
	for f, want := range map[Frame]bool{now: true, later: true, {Time: newest.Add(time.Hour)}: false, {Time: newest.Add(time.Minute)}: false,
		{Time: newest, Run: newest}: false, {Time: later.Time, Run: newest.Add(-RadarEvery)}: false, {Time: newest.Add(-4 * time.Hour)}: false} {
		if r.Has(f) != want {
			t.Error(f, want)
		}
	}
	a := AreaAround(44, -65, 46, -62, 0.5)
	if a.Has(a.Cell(Point{Lat: 43.4, Lon: -65})) || !a.Has(a.Cell(Point{Lat: 43.6, Lon: -65})) || !a.Has(a.Cell(Point{Lat: 46.4, Lon: -61.6})) {
		t.Fatalf("%+v", a)
	}
	step := func(p Picture, f Frame, at Point) float64 {
		t.Helper()
		g, err := c.RadarField(t.Context(), p, f, a)
		if err != nil {
			t.Fatal(err)
		}
		x, y := a.Cell(at)
		if n := g.At(x, y); n > 0 {
			return Scales[p][n-1].From
		}
		return 0
	}
	west, east := Point{Lat: 45, Lon: -64.5}, Point{Lat: 45, Lon: -63.5}
	if v := step(Snow, now, west); v != 1 {
		t.Fatal(v)
	}
	if v := step(Snow, now, east); v != 0 {
		t.Fatal(v)
	}
	if v := step(Snow, later, east); v != 1 {
		t.Fatal(v)
	}
	if v := step(Kind, now, west); v != float64(SnowFall) {
		t.Fatal(v)
	}
	if _, err := c.RadarField(t.Context(), Kind, later, a); !errors.Is(err, ErrNoFrame) {
		t.Fatal(err)
	}
	if _, err := c.RadarField(t.Context(), Rain, Frame{Time: newest.Add(-9 * time.Hour)}, a); !errors.Is(err, ErrNoFrame) {
		t.Fatal(err)
	}
	if _, err := c.RadarField(t.Context(), Rain, now, AreaAround(20, -120, 60, -60, 0)); err == nil {
		t.Fatal("half a continent at once")
	}
	b, err := c.RadarBlind(t.Context(), newest, AreaAround(46, -65, 48, -62, 0))
	if err != nil {
		t.Fatal(err)
	}
	if b.At(5, 5) != 1 || b.At(5, b.H-5) != 0 {
		t.Fatal("wrong about where it sees")
	}
	// Tile 3/2/2 of 512 has the east of the continent.
	if tile, err := c.RadarTile(t.Context(), Snow, now, 3, 2, 2); err != nil || string(tile[1:4]) != "PNG" {
		t.Fatal(err)
	}
}

func TestRadarUnknownColours(t *testing.T) {
	im := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	im.SetNRGBA(3, 3, color.NRGBA{12, 34, 56, 255})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, im)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), URL: srv.URL}
	for _, n := range []int{40, 41} { // the second has another size
		if _, err := c.RadarField(t.Context(), Rain, Frame{Time: time.Now()}, Area{West: -64, North: 45, W: n, H: n}); err == nil {
			t.Fatal("read all the same")
		}
	}
}

func TestGlobal(t *testing.T) {
	run := time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC)
	s := &geomettest.Service{Run: func() time.Time { return run }, At: func(lat, _ float64, at time.Time) roadcast.Weather {
		sun := 200.0
		w := roadcast.Weather{Air: lat - 25, Dew: 9, Wind: 3, Cloud: 0.4, Solar: &sun}
		if at.After(run.Add(24*time.Hour)) && at.Before(run.Add(48*time.Hour)) {
			w.Precip = 1
		}
		return w
	}}
	srv := httptest.NewServer(s)
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), URL: srv.URL}
	if got, err := c.LatestGlobal(t.Context()); err != nil || !got.Equal(run) {
		t.Fatal(got, err)
	}
	list, err := c.FetchGlobal(t.Context(), []Point{{45, -64}, {44.5, -63.5}}, run)
	if err != nil || len(list) != 2 {
		t.Fatal(err)
	}
	if n := s.Requests.Load(); int(n) != GlobalRequests()+1 {
		t.Errorf("%d requests, not %d", n, GlobalRequests()+1)
	}
	w := list[0]
	rain := 0.0
	for i, x := range w {
		if math.Abs(x.Air-20) > 0.2 || x.Dew != 9 || math.Abs(*x.Solar-200) > 0.1 || i > 0 && x.Time.Sub(w[i-1].Time) != 3*time.Hour {
			t.Fatalf("%+v", x)
		}
		rain += x.Precip * 3
	}
	if math.Abs(rain-24) > 0.01 || !w[len(w)-1].Time.Equal(run.Add(192*time.Hour)) {
		t.Error(rain, w[len(w)-1].Time)
	}
}
