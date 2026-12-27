package engine

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/packs"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/testdb"
	"sigs.k8s.io/yaml"
)

type fixture struct {
	t   *testing.T
	ctx context.Context
	db  *store.Store
	eng *Engine
	now time.Time
	ws  string
}

func newFixture(t *testing.T, name string) *fixture { return fixtureAt(t, testdb.URL(t, name), name) }

func fixtureAt(t *testing.T, url, name string) *fixture {
	ctx := context.Background()
	db, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, ctx: ctx, db: db, now: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)}
	f.eng = New(db)
	f.eng.Now = func() time.Time { return f.now }
	ws, err := db.CreateWorkspace(ctx, model.Workspace{Name: "Plant", Slug: "plant-" + name})
	if err != nil {
		t.Fatal(err)
	}
	f.ws = ws.ID
	return f
}

func (f *fixture) device(name string, labels map[string]string) string {
	d, _, err := f.db.CreateDevice(f.ctx, model.Resource{OwnerWorkspace: f.ws, Name: name, Labels: labels})
	if err != nil {
		f.t.Fatal(err)
	}
	return d.ID
}

func (f *fixture) write(id, stream string, ts time.Time, v float64) {
	if err := f.db.WritePoints(f.ctx, id, ts, map[string]any{stream: v}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) points(id, stream string) map[time.Time]float64 {
	pts, err := f.db.Points(f.ctx, id, stream, f.now.Add(-48*time.Hour), f.now.Add(time.Hour), 10000)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[time.Time]float64{}
	for _, p := range pts {
		out[p.TS.UTC()] = p.Value.(float64)
	}
	return out
}

func (f *fixture) flow(name string, spec map[string]any, watermark time.Time) store.Flow {
	raw, _ := json.Marshal(spec)
	fl, err := f.db.CreateFlow(f.ctx, store.Flow{WorkspaceID: f.ws, Name: name, Spec: raw, Enabled: true, Watermark: &watermark})
	if err != nil {
		f.t.Fatal(err)
	}
	return fl
}

func (f *fixture) run(id string) store.Flow {
	fl, err := f.db.GetFlow(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.eng.RunFlow(f.ctx, fl); err != nil {
		f.t.Fatal(err)
	}
	fl, _ = f.db.GetFlow(f.ctx, id)
	return fl
}

func TestFlowPerDeviceWithLateData(t *testing.T) {
	f := newFixture(t, "engine_flow")
	a := f.device("meter-a", map[string]string{"site": "north"})
	b := f.device("meter-b", map[string]string{"site": "north"})
	f.device("meter-c", map[string]string{"site": "south"})
	t0 := f.now.Add(-time.Hour) // 11:00
	for i := range 6 {          // 11:00..11:50 every 10 min
		ts := t0.Add(time.Duration(i) * 10 * time.Minute)
		f.write(a, "temp", ts, float64(10+i))
		f.write(b, "temp", ts, float64(20+i))
	}
	fl := f.flow("avg15", map[string]any{
		"source":    map[string]any{"labels": map[string]string{"site": "north"}, "stream": "temp"},
		"aggregate": map[string]any{"fn": "avg", "window": "15m", "grace": "1m"},
		"output":    map[string]any{"stream": "temp_avg15"},
	}, t0)

	fl = f.run(fl.ID)
	if fl.LastError != "" {
		t.Fatalf("flow error: %s", fl.LastError)
	}
	// Windows 11:00, 11:15, 11:30, 11:45 are closed at 12:00 with 1m grace? The
	// last closed window ends at 11:45 (now-grace truncated to 15m).
	got := f.points(a, "temp_avg15")
	want := map[time.Time]float64{t0: 10.5, t0.Add(15 * time.Minute): 12, t0.Add(30 * time.Minute): 13.5}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for ts, v := range want {
		if got[ts] != v {
			t.Errorf("window %s: got %v want %v", ts.Format("15:04"), got[ts], v)
		}
	}
	if fl.Watermark == nil || !fl.Watermark.Equal(t0.Add(45*time.Minute)) {
		t.Fatalf("watermark %v", fl.Watermark)
	}

	// A late sample for the 11:30 window arrives within grace of the next run.
	f.write(a, "temp", t0.Add(44*time.Minute), 30)
	f.now = f.now.Add(15 * time.Minute) // 12:15
	f.run(fl.ID)
	got = f.points(a, "temp_avg15")
	if got[t0.Add(30*time.Minute)] != (13+14+30)/3.0 {
		t.Errorf("late data not picked up: %v", got[t0.Add(30*time.Minute)])
	}
	if got[t0.Add(45*time.Minute)] != 15 {
		t.Errorf("11:45 window: %v", got[t0.Add(45*time.Minute)])
	}
	if len(f.points(b, "temp_avg15")) == 0 {
		t.Error("second device got no results")
	}
}

func TestFlowGroupToAsset(t *testing.T) {
	f := newFixture(t, "engine_group")
	a := f.device("pump-a", map[string]string{"line": "1"})
	b := f.device("pump-b", map[string]string{"line": "1"})
	asset, err := f.db.CreateAsset(f.ctx, model.Resource{OwnerWorkspace: f.ws, Name: "Line 1"})
	if err != nil {
		t.Fatal(err)
	}
	t0 := f.now.Add(-2 * time.Hour)
	// Energy counters: a goes 100 -> 160 with a reset, b goes 0 -> 40.
	f.write(a, "energy", t0, 100)
	f.write(a, "energy", t0.Add(20*time.Minute), 130)
	f.write(a, "energy", t0.Add(40*time.Minute), 5) // counter reset
	f.write(a, "energy", t0.Add(50*time.Minute), 30)
	f.write(b, "energy", t0, 0)
	f.write(b, "energy", t0.Add(50*time.Minute), 40)
	fl := f.flow("line energy", map[string]any{
		"source":    map[string]any{"labels": map[string]string{"line": "1"}, "stream": "energy"},
		"aggregate": map[string]any{"fn": "delta", "window": "1h", "across": "group"},
		"output":    map[string]any{"stream": "energy_hourly", "resourceId": asset.ID},
	}, t0)
	fl = f.run(fl.ID)
	if fl.LastError != "" {
		t.Fatal(fl.LastError)
	}
	got := f.points(asset.ID, "energy_hourly")
	// a: +30, reset counts 5, +25 = 60; b: +40. Total 100.
	if got[t0] != 100 {
		t.Fatalf("group delta: got %v", got)
	}
}

func TestAlarmRaiseAndClear(t *testing.T) {
	f := newFixture(t, "engine_alarm")
	d := f.device("freezer", map[string]string{"room": "cold"})
	var mu sync.Mutex
	var events []Event
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev Event
		_ = json.NewDecoder(r.Body).Decode(&ev)
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}))
	defer hook.Close()
	spec, _ := json.Marshal(map[string]any{
		"source":    map[string]any{"labels": map[string]string{"room": "cold"}, "stream": "temp"},
		"condition": map[string]any{"op": "gt", "value": -10},
		"for":       "5m",
		"severity":  "major",
		"notify":    map[string]any{"webhook": hook.URL},
	})
	rule, err := f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: "too warm", Spec: spec, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	step := func(v float64, advance time.Duration) []store.Alarm {
		f.now = f.now.Add(advance)
		f.write(d, "temp", f.now, v)
		if err := f.eng.RunAlarms(f.ctx); err != nil {
			t.Fatal(err)
		}
		as, _ := f.db.Alarms(f.ctx, store.AlarmFilter{Workspace: f.ws, Limit: 10})
		return as
	}
	if as := step(-18, 0); len(as) != 0 {
		t.Fatal("alarm raised while cold")
	}
	if as := step(-5, time.Minute); len(as) != 0 {
		t.Fatal("alarm raised before the for duration")
	}
	if as := step(-4, 3*time.Minute); len(as) != 0 {
		t.Fatal("alarm raised at 3 minutes")
	}
	as := step(-3, 2*time.Minute)
	if len(as) != 1 || as[0].Severity != "major" || as[0].ClearedAt != nil || *as[0].RaiseValue != -3 {
		t.Fatalf("expected one open major alarm, got %+v", as)
	}
	if as := step(-2, time.Minute); len(as) != 1 {
		t.Fatal("alarm raised twice")
	}
	as = step(-15, time.Minute)
	if len(as) != 1 || as[0].ClearedAt == nil {
		t.Fatalf("alarm not cleared: %+v", as)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 || events[0].Kind != "raised" || events[1].Kind != "cleared" || events[0].Alarm.RuleName != rule.Name {
		t.Fatalf("webhook events: %+v", events)
	}
}

// packRule adds one alarm rule of a starter pack.
func (f *fixture) packRule(pack, rule string) {
	f.t.Helper()
	bundle, err := packs.Bundle(pack)
	if err != nil {
		f.t.Fatal(err)
	}
	var b struct {
		AlarmRules []struct {
			Name string         `json:"name"`
			Spec map[string]any `json:"spec"`
		} `json:"alarmRules"`
	}
	if err := yaml.Unmarshal(bundle, &b); err != nil {
		f.t.Fatal(err)
	}
	for _, r := range b.AlarmRules {
		if r.Name == rule {
			spec, _ := json.Marshal(r.Spec)
			if _, err = f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: r.Name, Spec: spec, Enabled: true}); err != nil {
				f.t.Fatal(err)
			}
			return
		}
	}
	f.t.Fatalf("%s has no alarm rule %q", pack, rule)
}

func TestFreezerTooWarm(t *testing.T) {
	f := newFixture(t, "engine_freezer")
	f.packRule("cold-chain", "Freezer too warm")
	freezer := f.device("freezer", map[string]string{"kind": "cold-storage", "storage": "freezer"})
	fridge := f.device("fridge", map[string]string{"kind": "cold-storage"})
	// Minutes since the last step, the freezer's temperature, and whether its alarm is open after it.
	for i, s := range []struct {
		wait time.Duration
		temp float64
		open bool
	}{
		{0, -18, false},
		{time.Minute, -10, false}, // a defrost
		{20 * time.Minute, -10, false},
		{time.Minute, -15, false}, // the limit itself is fine
		{time.Minute, -14, false},
		{31 * time.Minute, -9, true},
		{time.Minute, -18, false},
	} {
		f.now = f.now.Add(s.wait)
		f.write(freezer, "temperature", f.now, s.temp)
		f.write(fridge, "temperature", f.now, 4)
		if err := f.eng.RunAlarms(f.ctx); err != nil {
			t.Fatal(err)
		}
		as, err := f.db.Alarms(f.ctx, store.AlarmFilter{Workspace: f.ws, OpenOnly: true, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if (len(as) == 1) != s.open || len(as) > 1 || (s.open && as[0].ResourceID != freezer) {
			t.Fatalf("step %d: %+v", i, as)
		}
	}
}

// The cold chain pack's Frozen alarm is for fridges: freezers are left out
// once labelled, and an alarm already open on one clears.
func TestFrozenAlarmSkipsFreezers(t *testing.T) {
	f := newFixture(t, "engine_frozen")
	f.packRule("cold-chain", "Frozen")
	ids := map[string]string{
		"fridge":       f.device("fridge", map[string]string{"kind": "cold-storage", "storage": "fridge"}),
		"plain":        f.device("plain", map[string]string{"kind": "cold-storage"}),
		"freezer":      f.device("freezer", map[string]string{"kind": "cold-storage", "storage": "freezer"}),
		"late-freezer": f.device("late-freezer", map[string]string{"kind": "cold-storage"}),
	}
	step := func(advance time.Duration) map[string]bool {
		f.now = f.now.Add(advance)
		for _, id := range ids {
			f.write(id, "temperature", f.now, -18)
		}
		if err := f.eng.RunAlarms(f.ctx); err != nil {
			t.Fatal(err)
		}
		as, err := f.db.Alarms(f.ctx, store.AlarmFilter{Workspace: f.ws, OpenOnly: true, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		open := map[string]bool{}
		for _, a := range as {
			open[a.ResourceName] = true
		}
		return open
	}
	step(0)
	if got, want := step(31*time.Minute), map[string]bool{"fridge": true, "plain": true, "late-freezer": true}; !maps.Equal(got, want) {
		t.Fatalf("open: %v, want %v", got, want)
	}
	late := []string{ids["late-freezer"]}
	if _, err := f.db.BulkLabel(f.ctx, late, map[string]string{"storage": "freezer"}, nil); err != nil {
		t.Fatal(err)
	}
	if got, want := step(time.Minute), map[string]bool{"fridge": true, "plain": true}; !maps.Equal(got, want) {
		t.Fatalf("open after labelling: %v, want %v", got, want)
	}
	// Taking the label off starts the wait again.
	if _, err := f.db.BulkLabel(f.ctx, late, nil, []string{"storage"}); err != nil {
		t.Fatal(err)
	}
	if got := step(time.Minute); got["late-freezer"] {
		t.Fatalf("raised at once: %v", got)
	}
}

func TestAlarmSpecValidate(t *testing.T) {
	bad := []string{
		`{"source":{"stream":"t"},"condition":{"op":"gt","value":1}}`,
		`{"source":{"deviceId":"x","stream":"t"},"condition":{"op":"between","value":1}}`,
		`{"source":{"deviceId":"x","stream":"t"},"condition":{"op":"gt","value":1},"severity":"huge"}`,
		`{"source":{"deviceId":"x","stream":"t"},"condition":{"op":"gt","value":1},"notify":{"emails":["Bob <b@x.io>"]}}`,
		`{"source":{"deviceId":"x","stream":"t"},"condition":{"op":"gt","value":1},"notify":{"webhook":"file:///etc/passwd"}}`,
		`{"source":{"deviceId":"x","stream":"t"},"except":{"a":"b"},"condition":{"op":"gt","value":1}}`,
		`{"source":{"labels":{"a":"b"},"stream":"t"},"except":{"c":""},"condition":{"op":"gt","value":1}}`,
	}
	for _, b := range bad {
		if _, err := DecodeAlarmSpec(json.RawMessage(b)); err == nil {
			t.Errorf("accepted %s", b)
		}
	}
	s, err := DecodeAlarmSpec(json.RawMessage(`{"source":{"deviceId":"x","stream":"t"},"condition":{"op":"lte","value":0},"notify":{"emails":["ops@example.com"]}}`))
	if err != nil || s.Severity != "warning" {
		t.Fatalf("good spec: %v %+v", err, s)
	}
}
