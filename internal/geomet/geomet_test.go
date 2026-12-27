package geomet

import (
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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
	g := Groups([]Point{{44.1, -63.9}, {45.9, -62.1}, {46.1, -62.1}, {-0.5, 0.5}})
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
		if g, err := parseTIFF(b); err == nil {
			g.at(Point{44.99, -63.95})
		}
	})
	g, err := parseTIFF(good)
	if err != nil || g.at(Point{44.97, -63.95}) != 5 || !math.IsNaN(g.at(Point{44, -63.95})) {
		f.Fatal(g, err)
	}
}
