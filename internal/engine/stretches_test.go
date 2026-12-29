package engine

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/stretch"
	"github.com/K0I05/signalsmesh/internal/terrain"
)

// highway is a road of 11 km that starts next to the station.
func (f *roadFixture) highway(name, setup string) string {
	f.t.Helper()
	a, err := f.db.CreateAsset(f.ctx, model.Resource{Kind: model.KindAsset, OwnerWorkspace: f.ws, Name: name, Labels: map[string]string{"kind": "road-segment"}})
	if err != nil {
		f.t.Fatal(err)
	}
	f.set(a.ID, map[string]string{"path": `[[44.65, -63.57], [44.75, -63.57]]`, stretch.SetupKey: setup})
	return a.ID
}

func (f *roadFixture) line(id string) store.RoadLine {
	f.t.Helper()
	x, err := f.db.RoadLine(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return x
}

// level is land that is 100 m high everywhere. It counts what is asked.
func (f *roadFixture) level() *int {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		img := image.NewRGBA(image.Rect(0, 0, 256, 256))
		for i := range 256 * 256 {
			img.Set(i%256, i/256, color.RGBA{128, 100, 0, 255})
		}
		_ = png.Encode(w, img)
	}))
	f.t.Cleanup(srv.Close)
	f.eng.Terrain = &terrain.Client{HTTP: srv.Client(), URL: srv.URL}
	return &asked
}

func TestStretches(t *testing.T) {
	f := newRoads(t, "stretches")
	asked := f.level()
	mild := func(time.Time) float64 { return 2.5 }
	near := f.station("Km 1", `{"enabled": true, "salt": "no"}`)
	second := f.device("Km 9", map[string]string{"kind": "road-weather"})
	f.set(second, map[string]string{"latitude": "44.73", "longitude": "-63.58", roadcast.SetupKey: `{"enabled": true, "salt": "no"}`})
	f.report(near, f.start, f.now, mild)
	f.report(second, f.start, f.now, mild)
	id := f.highway("Highway", `{"enabled": true, "parts": [{"from": 5000, "to": 5100, "bridge": true}]}`)
	gone := f.highway("Gone", `{"enabled": true, "parts": [{"from": 5000, "to": 5100, "bridge": true}]}`)
	off := f.highway("Off", `{"enabled": false}`)
	broken := f.highway("Broken", `{"enabled": true, "length": 1}`)
	bare := f.highway("Bare", `{"enabled": true}`)
	if err := f.db.DeleteAttribute(f.ctx, bare, store.ScopeServer, "path"); err != nil {
		t.Fatal(err)
	}

	// The stations come first, at two minutes past; the road waits.
	f.now = time.Date(2026, 12, 21, 20, 3, 0, 0, time.UTC)
	f.roads()
	// At the full hour all is there: the first round finds out which weather
	// it needs, the second one has it.
	f.now = f.now.Add(4 * time.Minute)
	f.roads()
	f.now = f.now.Add(2 * time.Minute)
	f.roads()
	x := f.line(id)
	hour := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	if x.Problem != "" || x.Note != "" || !x.Hour.Equal(hour) || len(x.Stretches) != 12 || len(x.Memory) != 12 {
		t.Fatalf("%q %q %v %d", x.Problem, x.Note, x.Hour, len(x.Stretches))
	}
	if !x.Due.Equal(hour.Add(time.Hour + lineWait)) {
		t.Error("due", x.Due)
	}
	bridges := 0
	for _, s := range x.Stretches {
		if s.Height == nil || *s.Height != 100 || s.Sky != 1 || s.Km < 0 || s.Km > 6 || s.Unsure() || len(s.Road) != 25 || len(s.Condition) != 25 {
			t.Fatalf("%+v", s)
		}
		if s.Bridge {
			bridges++
		}
	}
	if bridges != 1 || *asked == 0 {
		t.Error(bridges, "bridges,", *asked, "tiles")
	}
	// Rain and then a clear, cold night: the bridge freezes first.
	if v := f.value(id, "forecast.ice_soon"); v != 1.0 || !x.Soon {
		t.Error("ice soon is", v)
	}
	if v := f.value(id, "forecast.ice_where"); v != "km 5.0 to 5.1" {
		t.Error("where:", v)
	}
	// The stations were forecast from each other too.
	all, err := f.db.RoadForecasts(f.ctx, near, []time.Time{hour})
	between := false
	for _, a := range all {
		between = between || a.Source == roadcast.Between && len(a.Hours) == 25
	}
	if err != nil || !between {
		t.Error("no forecast from the station beside", err)
	}

	if x := f.line(off); x.Problem != "" || x.Stretches != nil {
		t.Error(x)
	}
	if x := f.line(broken); !strings.Contains(x.Problem, "length") {
		t.Error(x.Problem)
	}
	if x := f.line(bare); !strings.Contains(x.Problem, "no line on the map") {
		t.Error(x.Problem)
	}

	// Nothing more happens in this hour, unless the road changes.
	tiles := *asked
	f.now = f.now.Add(5 * time.Minute)
	f.set(id, map[string]string{stretch.SetupKey: `{"enabled": true, "length": 2000}`})
	f.roads()
	if x := f.line(id); len(x.Stretches) != 6 || !x.Hour.Equal(hour) {
		t.Error(len(x.Stretches), "stretches", x.Problem)
	}
	if *asked > tiles+2 {
		t.Error("asked for", *asked-tiles, "more tiles")
	}
	// Without the attribute the warning ends.
	if v := f.value(gone, "forecast.ice_soon"); v != 1.0 {
		t.Error("ice soon is", v)
	}
	if err := f.db.DeleteAttribute(f.ctx, gone, store.ScopeServer, stretch.SetupKey); err != nil {
		t.Fatal(err)
	}
	// The next hour.
	f.report(near, f.now, f.now.Add(time.Hour), mild)
	f.now = hour.Add(time.Hour + 8*time.Minute)
	f.report(second, f.now.Add(-40*time.Minute), f.now, mild)
	f.roads()
	f.roads()
	if x := f.line(id); !x.Hour.Equal(hour.Add(time.Hour)) || x.Problem != "" {
		t.Error(x.Hour, x.Problem)
	}
	if v := f.value(gone, "forecast.ice_soon"); v != 0.0 {
		t.Error("ice soon is", v)
	}
	if x := f.line(gone); x.Soon || x.Stretches != nil {
		t.Error(x.Soon, len(x.Stretches))
	}

}

func TestStretchesWithoutWeather(t *testing.T) {
	f := newRoads(t, "stretches-alone")
	f.eng.Weather = nil
	id := f.highway("Highway", `{"enabled": true}`)
	f.now = time.Date(2026, 12, 21, 20, 7, 0, 0, time.UTC)
	f.roads()
	if x := f.line(id); !strings.Contains(x.Problem, "no station near by") {
		t.Error(x.Problem)
	}
	// A station near by brings its own weather.
	st := f.station("Km 1", `{"enabled": true}`)
	f.report(st, f.start, f.now, func(time.Time) float64 { return 2.5 })
	f.set(id, map[string]string{stretch.SetupKey: `{"enabled": true}`})
	f.roads()
	f.now = f.now.Add(2 * time.Minute)
	f.roads()
	if x := f.line(id); x.Problem != "" || len(x.Stretches) != 11 || !strings.Contains(x.Note, "Without the public weather") {
		t.Error(x.Problem, x.Note, len(x.Stretches))
	}
	// One of another workspace says nothing here.
	if got := fmt.Sprint(f.line(id).Stretches[10].Km); got != "10.6" {
		t.Error("the nearest station is", got, "km away")
	}
}
