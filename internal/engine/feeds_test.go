package engine

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/feeds"
	"github.com/K0I05/signalsmesh/internal/feeds/feedstest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

func TestFeeds(t *testing.T) {
	f := newFixture(t, "feeds")
	f.now = time.Now().UTC().Truncate(time.Second).Add(2 * time.Second)
	net := &feedstest.Net{}
	f.eng.Feeds = &feeds.Client{HTTP: net.Client(), Now: func() time.Time { return f.now }}
	other, err := f.db.CreateWorkspace(f.ctx, model.Workspace{Name: "Other", Slug: "other"})
	if err != nil {
		t.Fatal(err)
	}
	stations := []feeds.Station{{ID: "CYAA", Name: "Bay", Lat: 44, Lon: -63, Kind: feeds.Weather}, {ID: "CYBB", Name: "Bay", Lat: 45, Lon: -63, Kind: feeds.Weather}}
	add := func(ws string) []model.Resource {
		t.Helper()
		made, _, err := f.db.AddFeedStations(f.ctx, ws, "airports", stations, map[string]string{"region": "north"})
		if err != nil {
			t.Fatal(err)
		}
		return made
	}
	mine, theirs := add(f.ws), add(other.ID)
	if len(mine) != 2 || mine[0].Name != "Bay" || mine[1].Name != "Bay (CYBB)" || mine[0].Labels["feed"] != "airports" || mine[0].Labels["region"] != "north" {
		t.Fatal(mine)
	}
	if made, had, err := f.db.AddFeedStations(f.ctx, f.ws, "airports", stations, nil); len(made) != 0 || had != 2 || err != nil {
		t.Fatal("added twice", made, had, err)
	}
	report := func(at time.Time, temp int) {
		net.Set("data/metar", fmt.Sprintf(`[{"icaoId":"CYAA","obsTime":%d,"temp":%d}]`, at.Unix(), temp))
	}
	run := func() {
		t.Helper()
		if err := f.eng.RunFeeds(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	report(f.now, 5)
	run()
	if f.latest(mine[0].ID, "temperature") != 5.0 || f.latest(theirs[0].ID, "temperature") != 5.0 {
		t.Fatal("no reading for both workspaces")
	}
	if n := len(net.Asked); n != 1 {
		t.Error("asked", n, "times for the same two stations")
	}
	x, err := f.db.Feed(f.ctx, mine[1].ID)
	if err != nil || x.Problem == "" {
		t.Error("a silent station has no problem", x, err)
	}
	run()
	if len(net.Asked) != 1 {
		t.Error("asked again too early")
	}
	// The same report again is not a new reading.
	report(f.now, 7)
	f.now = f.now.Add(11 * time.Minute)
	run()
	if len(net.Asked) != 2 || f.latest(mine[0].ID, "temperature") != 5.0 {
		t.Error("an old report was saved again")
	}
	// A source that is down is asked less and less often, and then recovers.
	net.Down("aviationweather.gov", 429)
	asked := len(net.Asked)
	for range 24 * 6 {
		f.now = f.now.Add(10 * time.Minute)
		run()
	}
	if n := len(net.Asked) - asked; n < 10 || n > 40 {
		t.Error("asked a source that is down", n, "times in a day")
	}
	net.Down("aviationweather.gov", 0)
	f.now = time.Now().UTC().Add(4 * time.Minute) // readings must not lie ahead of the real clock
	if _, err := f.db.Pool().Exec(f.ctx, `UPDATE feed_stations SET due = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	report(f.now, 9)
	run()
	if x, _ := f.db.Feed(f.ctx, mine[0].ID); f.latest(mine[0].ID, "temperature") != 9.0 || x.Problem != "" {
		t.Error("did not recover", x)
	}
	// Without sources nothing happens.
	f.eng.Feeds = nil
	run()
}

func TestFetches(t *testing.T) {
	f := newFixture(t, "fetches")
	f.now = time.Now().UTC().Truncate(time.Second).Add(2 * time.Second)
	var asked atomic.Int64
	var answer atomic.Value
	var status atomic.Int64
	status.Store(200)
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the key went to another host:", r.Header.Get("X-Key"))
	}))
	defer elsewhere.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if r.URL.Path == "/away" {
			http.Redirect(w, r, elsewhere.URL, http.StatusFound)
			return
		}
		if r.Header.Get("X-Key") != "abc" {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(int(status.Load()))
		_, _ = fmt.Fprint(w, answer.Load())
	}))
	defer srv.Close()
	make := func(name, path, more string) store.Integration {
		t.Helper()
		x, _, err := f.db.CreateIntegration(f.ctx, store.Integration{WorkspaceID: f.ws, Name: name, Enabled: true, Spec: []byte(`{"items": "STATION", "device": "STID", "time": "at", "fields": {"temperature": "obs.air_temp.value"}, ` + more + `
			"fetch": {"url": "` + srv.URL + path + `", "every": 300, "headers": {"X-Key": "abc"}}}`)})
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	run := func() {
		t.Helper()
		if err := f.eng.RunFetches(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	say := func(at time.Time, temp float64) {
		s := at.Format(time.RFC3339)
		answer.Store(fmt.Sprintf(`{"STATION": [{"STID": "A1", "at": %q, "obs": {"air_temp": {"value": %g}}}, {"STID": "B2", "at": %q, "obs": {"air_temp": {"value": 1}}}, {"STID": "C3", "at": "2091-01-01T00:00:00Z", "obs": {"air_temp": {"value": 1}}}]}`, s, temp, s))
	}
	own, _, err := f.db.CreateDevice(f.ctx, model.Resource{OwnerWorkspace: f.ws, Name: "A1"})
	if err != nil {
		t.Fatal(err)
	}
	say(f.now, 4)
	x := make("Weather", "/latest", "")
	state := func(x store.Integration) store.Integration {
		t.Helper()
		x, err := f.db.GetIntegration(f.ctx, x.ID)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	run()
	// Others in the list are left out, and that is no mistake.
	if s := state(x); f.latest(own.ID, "temperature") != 4.0 || s.LastError != "" || s.Received != 1 {
		t.Fatal(f.latest(own.ID, "temperature"), s)
	}
	run()
	if asked.Load() != 1 {
		t.Error("asked too early")
	}
	say(f.now, 6) // the same time
	f.now = f.now.Add(5 * time.Minute)
	run()
	if s := state(x); asked.Load() != 2 || f.latest(own.ID, "temperature") != 4.0 || s.Received != 1 || s.LastError != "" {
		t.Error("saved the same reading again", asked.Load(), s)
	}
	status.Store(500)
	for range 12 {
		f.now = f.now.Add(5 * time.Minute)
		run()
	}
	if s := state(x); asked.Load() > 7 || !strings.Contains(s.LastError, "500") {
		t.Error("asked", asked.Load(), "times", s)
	}
	status.Store(200)
	f.now = time.Now().UTC().Truncate(time.Second).Add(2 * time.Second)
	if x, err = f.db.UpdateIntegration(f.ctx, x); err != nil { // a change starts it at once
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	say(f.now, 8)
	run()
	if s := state(x); f.latest(own.ID, "temperature") != 8.0 || s.LastError != "" {
		t.Error("did not go on", s)
	}
	// One that adds devices adds those it finds; one that is sent away stops.
	all, away := make("All", "/latest", `"createDevices": true, "labels": {"kind": "weather"},`), make("Away", "/away", "")
	run()
	if d, err := f.db.DeviceByName(f.ctx, f.ws, "B2"); err != nil || d.Labels["integration"] != "All" || d.Labels["kind"] != "weather" {
		t.Error(d, err, state(all))
	}
	if _, err := f.db.DeviceByName(f.ctx, f.ws, "C3"); err == nil {
		t.Error("added a device for a reading of the future")
	}
	if s := state(away); !strings.Contains(s.LastError, "another") || strings.Contains(s.LastError, "127.0.0.1") {
		t.Error(s.LastError)
	}
}
