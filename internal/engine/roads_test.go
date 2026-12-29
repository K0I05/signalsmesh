package engine

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/feeds"
	"github.com/K0I05/signalsmesh/internal/feeds/feedstest"
	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/geomet/geomettest"
	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/store"
)

type roadFixture struct {
	*fixture
	service *geomettest.Service
	start   time.Time
}

// newRoads has weather in which a wet evening is followed by a clear, cold
// night.
func newRoads(t *testing.T, name string) *roadFixture {
	f := &roadFixture{fixture: newFixture(t, name), start: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)}
	f.now = time.Date(2026, 12, 21, 20, 5, 0, 0, time.UTC)
	f.service = &geomettest.Service{
		Run: func() time.Time { return f.now.Add(-5 * time.Hour).Truncate(6 * time.Hour) },
		At:  func(_, _ float64, at time.Time) roadcast.Weather { return f.weather(at) },
	}
	srv := httptest.NewServer(f.service)
	t.Cleanup(srv.Close)
	f.eng.Weather = &geomet.Client{HTTP: srv.Client(), URL: srv.URL}
	return f
}

func (f *roadFixture) weather(at time.Time) roadcast.Weather {
	sun, sky := 0.0, 310.0
	w := roadcast.Weather{Time: at, Air: 3, Dew: 2, Wind: 2, Cloud: 1, Solar: &sun, Longwave: &sky}
	if rain := time.Date(2026, 12, 21, 20, 30, 0, 0, time.UTC); at.After(rain.Add(-4*time.Hour)) && at.Before(rain) {
		w.Precip = 1
	}
	if clear := time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC); at.After(clear) {
		h := at.Sub(clear).Hours()
		sky = 210
		w.Cloud, w.Air, w.Dew = 0, 3-min(h, 9), 2-min(h, 9)
	}
	return w
}

func (f *roadFixture) station(name, setup string) string {
	id := f.device(name, map[string]string{"kind": "road-weather"})
	f.set(id, map[string]string{"latitude": "44.65", "longitude": "-63.57", roadcast.SetupKey: setup})
	return id
}

func (f *roadFixture) set(id string, values map[string]string) {
	f.t.Helper()
	raw := map[string]json.RawMessage{}
	for k, v := range values {
		raw[k] = json.RawMessage(v)
	}
	if err := f.db.SetAttributes(f.ctx, id, store.ScopeServer, raw); err != nil {
		f.t.Fatal(err)
	}
}

// report has a station measure from one time to another.
func (f *roadFixture) report(id string, from, to time.Time, road func(time.Time) float64) {
	f.t.Helper()
	var all []store.ResourceValues
	for at := from; !at.After(to); at = at.Add(10 * time.Minute) {
		w := f.weather(at)
		condition := "dry"
		if w.Precip > 0 {
			condition = "wet"
		}
		all = append(all, store.ResourceValues{ResourceID: id, TS: at, Values: map[string]any{"temperature": w.Air, "dewpoint": w.Dew, "wind_avg_speed": w.Wind,
			"precipitation_rate": w.Precip, "pavement1.surface_temperature": road(at), "pavement1.condition": condition}})
	}
	if err := f.db.WriteMany(f.ctx, all); err != nil {
		f.t.Fatal(err)
	}
}

func (f *roadFixture) roads() {
	f.t.Helper()
	if err := f.eng.RunRoads(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

func TestRoadForecast(t *testing.T) {
	f := newRoads(t, "roads")
	mild := func(time.Time) float64 { return 2.5 }
	id := f.station("Km 12", `{"enabled": true, "salt": "no"}`)
	salted := f.station("Km 14", `{"enabled": true, "salt": "yes"}`)
	off := f.station("Km 13", `{"enabled": false}`)
	f.report(id, f.start, f.now, mild)
	f.report(off, f.start, f.now, mild)
	f.report(salted, f.start, f.now, mild)
	f.roads()

	x, err := f.db.RoadStation(f.ctx, id)
	if err != nil || x.Problem != "" || x.WeatherProblem != "" || !x.Soon || x.Run.IsZero() || x.Memory == nil {
		t.Fatalf("%+v, %v", x, err)
	}
	list, err := f.db.RoadForecasts(f.ctx, id, nil)
	if err != nil || len(list) != 2 {
		t.Fatal(len(list), err)
	}
	public, alone := list[0], list[1]
	if public.Source != "public" || alone.Source != "station" || len(public.Hours) != 25 || public.Run == nil || alone.Run != nil {
		t.Fatalf("%+v", list)
	}
	if h := public.Hours[6]; h.Road > -1 || h.Condition != roadcast.Ice || h.Ice < 0.5 || h.Grip > 0.45 {
		t.Fatalf("%+v", h)
	}
	if h := alone.Hours[6]; h.Road < 0 { // it cannot know that the sky clears
		t.Fatalf("%+v", h)
	}
	latest, err := f.db.Latest(f.ctx, id)
	if err != nil || latest["forecast.ice_soon"].Value != 1.0 || latest["forecast.weather"].Value != "public" || latest["forecast.road_min_24h"].Value.(float64) > -2 {
		t.Fatalf("%v, %v", latest, err)
	}
	if latest["forecast.salt_soon"].Value != 0.0 { // nobody salts there
		t.Fatal(latest["forecast.salt_soon"])
	}
	latest2, err := f.db.Latest(f.ctx, salted)
	if err != nil || latest2["forecast.ice_soon"].Value != 0.0 || latest2["forecast.salt_soon"].Value != 1.0 {
		t.Fatalf("%v, %v", latest2, err)
	}
	if at := latest["forecast.ice_soon"].TS; at.After(f.now) {
		t.Fatal(at)
	}
	if got, _ := f.db.RoadForecasts(f.ctx, off, nil); len(got) != 0 {
		t.Fatal("a forecast nobody asked for")
	}

	// Nothing more is asked or made within the hour.
	n := f.service.Requests.Load()
	f.now = f.now.Add(20 * time.Minute)
	f.roads()
	if got := f.service.Requests.Load(); got != n+1 { // for something newer
		t.Fatal(got - n)
	}

	// Later, forecasts are compared with what happened.
	cold := func(at time.Time) float64 {
		h := int(at.Sub(public.MadeAt).Hours())
		return public.Hours[min(max(h, 0), 24)].Road + 0.5
	}
	for h := range 6 {
		to := public.MadeAt.Add(time.Duration(h+1) * time.Hour)
		f.report(id, to.Add(-50*time.Minute), to, cold)
		f.now = to.Add(5 * time.Minute)
		f.roads()
	}
	f.set(id, map[string]string{roadcast.SetupKey: `{"enabled": true, "surface": "concrete", "salt": "no"}`})
	f.roads() // again for the same hour, which does not count twice
	scores, err := f.db.RoadScores(f.ctx, id, f.now.AddDate(0, 0, -30))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]store.RoadScoreSum{}
	for _, s := range scores {
		seen[fmt.Sprint(s.Source, s.Lead)] = s
	}
	if s := seen["public6"]; s.N != 1 || math.Abs(s.Off-0.5) > 0.06 || s.Warm > -0.4 || s.ColdHit != 1 || s.StayOff < 2 || s.IceN != 1 {
		t.Fatalf("%+v", s)
	}
	if s := seen["public1"]; s.N != 6 {
		t.Fatalf("%+v", s)
	}
	if err := f.db.PruneRoadForecasts(f.ctx, f.now.AddDate(0, 0, 15)); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.db.RoadForecasts(f.ctx, id, nil); len(got) != 0 {
		t.Fatal("old forecasts stay")
	}
}

func TestRoadForecastAlone(t *testing.T) {
	f := newRoads(t, "roads_alone")
	mild := func(time.Time) float64 { return 2.5 }
	f.service.Down.Store(true)
	id := f.station("Km 12", `{"enabled": true, "salt": "no"}`)
	own := f.station("Km 14", `{"enabled": true, "weather": "station"}`)
	lost := f.device("Km 15", nil)
	f.set(lost, map[string]string{roadcast.SetupKey: `{"enabled": true}`})
	wrong := f.station("Km 16", `{"enabled": true, "sensor": "two"}`)
	silent := f.station("Km 17", `{"enabled": true}`)
	for _, x := range []string{id, own, lost, wrong} {
		f.report(x, f.start, f.now, mild)
	}
	f.roads()
	state := func(id string) store.RoadStation {
		x, err := f.db.RoadStation(f.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	if x := state(id); x.Problem != "" || x.WeatherProblem == "" {
		t.Fatalf("%+v", x)
	}
	if x := state(own); x.Problem != "" || x.WeatherProblem != "" {
		t.Fatalf("%+v", x)
	}
	for _, id := range []string{lost, wrong, silent} {
		if state(id).Problem == "" {
			t.Fatalf("%+v", state(id))
		}
	}
	if latest, _ := f.db.Latest(f.ctx, id); latest["forecast.weather"].Value != "station" {
		t.Fatal(latest)
	}
	if latest, _ := f.db.Latest(f.ctx, silent); len(latest) != 0 {
		t.Fatal("a silent station seems to send")
	}
	// Setting a position is enough to try again.
	f.set(lost, map[string]string{"latitude": "44.65", "longitude": "-63.57"})
	fresh := f.station("Km 18", `{"enabled": true}`)
	f.write(fresh, "pavement1.surface_temperature", f.now, 2)
	f.roads()
	if x := state(lost); x.Problem != "" {
		t.Fatalf("%+v", x)
	}
	if x := state(fresh); !strings.Contains(x.Problem, "next full hour") {
		t.Fatalf("%+v", x)
	}
	// The service comes back within the hour.
	f.service.Down.Store(false)
	f.now = f.now.Add(11 * time.Minute)
	f.roads()
	if x := state(id); x.WeatherProblem != "" || !x.Soon {
		t.Fatalf("%+v", x)
	}
	if list, _ := f.db.RoadForecasts(f.ctx, own, nil); len(list) != 1 {
		t.Fatal(len(list))
	}
	// The sensor in the road stops: the warning does not stay for good.
	for at := f.now; at.Before(f.now.Add(3 * time.Hour)); at = at.Add(10 * time.Minute) {
		f.write(id, "temperature", at, 1)
	}
	f.now = f.now.Add(3 * time.Hour)
	f.roads()
	if latest, _ := f.db.Latest(f.ctx, id); state(id).Problem == "" || latest["forecast.ice_soon"].Value != 0.0 || latest["forecast.salt_soon"].Value != 0.0 {
		t.Fatalf("%+v, %#v", state(id), latest["forecast.ice_soon"])
	}
}

func TestForecastSources(t *testing.T) {
	f := newRoads(t, "sources")
	net := &feedstest.Net{}
	f.eng.Feeds = &feeds.Client{HTTP: net.Client(), Now: func() time.Time { return f.now }}
	// The American forecast is five degrees too warm, and the airport has snow.
	net.Set("api.weather.gov/points/", `{"properties":{"forecastGridData":"https://api.weather.gov/gridpoints/AAA/1,2"}}`)
	net.Set("api.weather.gov/gridpoints/AAA/1,2", `{"properties":{"updateTime":"2026-12-21T18:00:00+00:00","temperature":{"values":[{"validTime":"2026-12-21T00:00:00+00:00/P5D","value":8}]},
		"dewpoint":{"values":[{"validTime":"2026-12-21T00:00:00+00:00/P5D","value":1}]}}}`)
	begin := time.Date(2026, 12, 21, 18, 0, 0, 0, time.UTC).Unix()
	net.Set("api/data/taf", fmt.Sprintf(`[{"name":"Bay Intl","lat":44.6,"lon":-63.5,"issueTime":"2026-12-21T17:40:00Z","fcsts":[{"timeFrom":%d,"timeTo":%d,"wspd":10,"wxString":"-SN","clouds":[{"cover":"OVC"}]}]}]`, begin, begin+30*3600))
	auto, fixed, alone := f.station("auto", `{"enabled": true}`), f.station("fixed", `{"enabled": true, "weather": "nws"}`), f.station("alone", `{"enabled": true, "weather": "station"}`)
	sent := f.now.Add(-20 * time.Hour)
	run := func() {
		t.Helper()
		var values []store.ResourceValues
		for ; !sent.After(f.now); sent = sent.Add(20 * time.Minute) {
			w := f.weather(sent)
			for _, id := range []string{auto, fixed, alone} {
				values = append(values, store.ResourceValues{ResourceID: id, TS: sent, Values: map[string]any{"temperature": w.Air, "dewpoint": w.Dew, "pavement1.surface_temperature": 2.5, "pavement1.condition": "wet"}})
			}
		}
		if err := f.db.WriteMany(f.ctx, values); err != nil {
			t.Fatal(err)
		}
		if err := f.eng.RunRoads(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	site := func(id string) store.RoadStation {
		t.Helper()
		x, err := f.db.RoadStation(f.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	made := func(id string) map[string]store.RoadForecast {
		t.Helper()
		all, err := f.db.RoadForecasts(f.ctx, id, nil)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]store.RoadForecast{}
		for _, x := range all {
			out[x.Source] = x
		}
		return out
	}
	run()
	all := made(auto)
	if len(all) != 4 || site(auto).Source != "public" || site(fixed).Source != "nws" || site(alone).Source != "station" || len(made(alone)) != 1 {
		t.Fatal(len(all), site(auto), site(fixed), site(alone))
	}
	if a, b := all["public"].Hours[12], all["nws"].Hours[12]; b.Air < a.Air+5 || b.Road <= a.Road {
		t.Error("the warmer forecast does not make a warmer road", a, b)
	}
	if h := all["airport"].Hours[6]; h.Precip == 0 || h.Snow != 1 || h.Air != all["public"].Hours[6].Air || all["airport"].Place != "Bay Intl" {
		t.Error("airport:", h, all["airport"].Place)
	}
	if n := net.Count("gridpoints"); n != 1 {
		t.Error("asked", n, "times for one place")
	}

	// After some days in which the American one was better, it is used.
	for day := range 6 {
		for source, off := range map[string]float64{"public": 2, "nws": 1, "airport": 1.95} {
			if _, err := f.db.Pool().Exec(f.ctx, `INSERT INTO road_scores VALUES ($1::uuid, $2, 6, $3, 20, $4, 0, 60, 10, 0, 0, 0, 0, 0, 0, 0, 0, 0)`, auto, source, f.now.AddDate(0, 0, -day-1), off*20); err != nil {
				t.Fatal(err)
			}
		}
	}
	f.now = f.now.Add(time.Hour)
	run()
	if s := site(auto); s.Source != "nws" || s.WeatherProblem != "" || f.latest(auto, "forecast.weather") != "nws" {
		t.Error(s)
	}
	// One that is gone gives way to another, and says so.
	net.Down("api.weather.gov", 503)
	if _, err := f.db.Pool().Exec(f.ctx, `UPDATE forecast_points SET weather = NULL WHERE source = 'nws'`); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	run()
	if s := site(fixed); s.Source != "public" || !strings.Contains(s.WeatherProblem, "National Weather Service") || !strings.Contains(s.WeatherProblem, "503") {
		t.Error(s)
	}
	if s := site(auto); s.Source != "public" || s.WeatherProblem != "" {
		t.Error(s)
	}
}
