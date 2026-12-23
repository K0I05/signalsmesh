package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

func (f *fixture) processor(k store.ProcessorKind, name, spec string) string {
	f.t.Helper()
	var err error
	if k == store.Calculations {
		_, err = CompileCalc([]byte(spec))
	} else {
		_, err = CompileAutomation([]byte(spec))
	}
	if err != nil {
		f.t.Fatalf("%s: %v", name, err)
	}
	p, err := f.db.CreateProcessor(f.ctx, k, store.Processor{WorkspaceID: f.ws, Name: name, Spec: []byte(spec), Enabled: true})
	if err != nil {
		f.t.Fatal(err)
	}
	return p.ID
}

func (f *fixture) calc(name, spec string) string { return f.processor(store.Calculations, name, spec) }
func (f *fixture) auto(name, spec string) string { return f.processor(store.Automations, name, spec) }

// drain processes until the queue is empty.
func (f *fixture) drain() {
	f.t.Helper()
	for i := 0; ; i++ {
		n, err := f.eng.ProcessQueue(f.ctx)
		if err != nil {
			f.t.Fatal(err)
		}
		if n == 0 {
			break
		}
		if i > 50 {
			f.t.Fatal("the queue never empties")
		}
	}
	items, err := f.db.NextQueued(f.ctx, 10)
	if err != nil || len(items) > 0 {
		f.t.Fatalf("left on the queue: %v %v", items, err)
	}
}

func (f *fixture) latest(id, stream string) any {
	f.t.Helper()
	m, err := f.db.Latest(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return m[stream].Value
}

func (f *fixture) asset(name string, labels map[string]string) string {
	a, err := f.db.CreateAsset(f.ctx, model.Resource{OwnerWorkspace: f.ws, Name: name, Labels: labels})
	if err != nil {
		f.t.Fatal(err)
	}
	return a.ID
}

func (f *fixture) attr(id, key, value string) {
	if err := f.db.SetAttributes(f.ctx, id, store.ScopeServer, map[string]json.RawMessage{key: json.RawMessage(value)}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) noErrors(k store.ProcessorKind) {
	f.t.Helper()
	ps, err := f.db.Processors(f.ctx, k, f.ws)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, p := range ps {
		if p.LastError != "" {
			f.t.Errorf("%s: %s", p.Name, p.LastError)
		}
	}
}

func TestCalculations(t *testing.T) {
	f := newFixture(t, "engine_calc")
	d := f.device("s1", map[string]string{"site": "north", "kind": "climate"})
	north := f.asset("North", map[string]string{"site": "north"})
	south := f.asset("South", map[string]string{"site": "south"})

	// Nothing is queued while nothing listens.
	f.write(d, "temperature", f.now.Add(-time.Hour), 1)
	if items, _ := f.db.NextQueued(f.ctx, 10); len(items) != 0 {
		t.Fatalf("queued without a reader: %v", items)
	}

	f.calc("dew point", `{"source":{"labels":{"kind":"climate"}},"outputs":[
		{"stream":"gamma","expr":"ln(humidity/100) + 17.62*temperature/(243.12+temperature)"},
		{"stream":"dew_point","expr":"round(243.12*gamma/(17.62-gamma), 2)"}]}`)
	// Chained onto the first, with a limit kept on the site and a window.
	f.calc("margin", `{"source":{"labels":{"kind":"climate"}},
		"inputs":{"limit":{"attribute":"dew_limit","from":{"label":"site"},"default":10},"recent":{"stream":"temperature","window":"10m"}},
		"outputs":[{"stream":"dew_margin","expr":"limit - dew_point"},{"stream":"temp_max","expr":"max(recent)"},{"attribute":"wet","expr":"dew_point > limit"}]}`)
	f.calc("to site", `{"source":{"labels":{"kind":"climate"}},"when":"dew_point > 5","outputs":[{"stream":"site_dew_point","expr":"dew_point"}],"to":{"label":"site"}}`)
	f.attr(north, "dew_limit", "12")

	f.write(d, "temperature", f.now.Add(-5*time.Minute), 30)
	f.write(d, "humidity", f.now.Add(-5*time.Minute), 1)
	if err := f.db.WritePoints(f.ctx, d, f.now, map[string]any{"temperature": 20.0, "humidity": 60.0}); err != nil {
		t.Fatal(err)
	}
	f.drain()
	f.noErrors(store.Calculations)
	if v := f.latest(d, "dew_point"); v != 12.0 {
		t.Errorf("dew point %v", v)
	}
	if v := f.latest(d, "dew_margin"); v != 0.0 {
		t.Errorf("margin %v", v)
	}
	if v := f.latest(d, "temp_max"); v != 30.0 {
		t.Errorf("window max %v", v)
	}
	if v := f.latest(north, "site_dew_point"); v != 12.0 {
		t.Errorf("copied to the site: %v", v)
	}
	if v := f.latest(south, "site_dew_point"); v != nil {
		t.Errorf("copied to the wrong site: %v", v)
	}
	attrs, _ := f.db.AttributeMap(f.ctx, d, store.ScopeServer)
	if string(attrs["wet"]) != "false" {
		t.Errorf("attribute %s", attrs["wet"])
	}

	// The same values again change nothing and start nothing.
	if err := f.db.WritePoints(f.ctx, d, f.now, map[string]any{"temperature": 20.0, "humidity": 60.0}); err != nil {
		t.Fatal(err)
	}
	if items, _ := f.db.NextQueued(f.ctx, 10); len(items) != 0 {
		t.Errorf("unchanged values queued: %v", items)
	}

	// A late sample is worked out with the values of its own time.
	f.write(d, "humidity", f.now.Add(-4*time.Minute), 100)
	f.drain()
	if v := f.points(d, "dew_point")[f.now.Add(-4*time.Minute)]; v != 30 {
		t.Errorf("late sample: %v", v)
	}
	if v := f.latest(d, "dew_point"); v != 12.0 {
		t.Errorf("late sample changed the latest value: %v", v)
	}
}

func TestCalculationLoopStops(t *testing.T) {
	f := newFixture(t, "engine_loop")
	d := f.device("s1", map[string]string{"k": "x"})
	f.calc("a", `{"source":{"labels":{"k":"x"}},"outputs":[{"stream":"b","expr":"a + 1"}]}`)
	f.calc("b", `{"source":{"labels":{"k":"x"}},"outputs":[{"stream":"a","expr":"b + 1"}]}`)
	f.write(d, "a", f.now, 1)
	f.drain()
	if a, b := f.latest(d, "a"), f.latest(d, "b"); a != 3.0 || b != 2.0 {
		t.Errorf("a=%v b=%v", a, b)
	}
}

func TestBadExpressionIsReported(t *testing.T) {
	f := newFixture(t, "engine_badexpr")
	d := f.device("s1", map[string]string{"k": "x"})
	id := f.calc("bad", `{"source":{"labels":{"k":"x"}},"outputs":[{"stream":"b","expr":"mode * 2"}]}`)
	if err := f.db.WritePoints(f.ctx, d, f.now, map[string]any{"mode": "cool"}); err != nil {
		t.Fatal(err)
	}
	f.drain()
	p, _ := f.db.GetProcessor(f.ctx, store.Calculations, id)
	if !strings.Contains(p.LastError, "s1: b: cannot use") || p.Runs != 1 {
		t.Errorf("%+v", p)
	}
}

func TestBackfill(t *testing.T) {
	f := newFixture(t, "engine_backfill")
	d := f.device("s1", map[string]string{"k": "x"})
	for i := range 5 {
		f.write(d, "c", f.now.Add(-time.Duration(i)*time.Hour), float64(i))
	}
	fired := f.auto("watch", `{"source":{"labels":{"k":"x"}},"when":"f > 0","mode":"every","steps":[{"type":"set","name":"x","expr":"1"}]}`)
	id := f.calc("fahrenheit", `{"source":{"labels":{"k":"x"}},"outputs":[{"stream":"f","expr":"c*1.8+32"},{"attribute":"f","expr":"c"}]}`)
	n, err := f.eng.BackfillCalc(f.ctx, f.ws, id, f.now.Add(-150*time.Minute))
	if err != nil || n != 3 {
		t.Fatal(n, err)
	}
	f.drain()
	if pts := f.points(d, "f"); len(pts) != 3 || pts[f.now.Add(-2*time.Hour)] != 35.6 {
		t.Errorf("%v", pts)
	}
	if attrs, _ := f.db.AttributeMap(f.ctx, d, store.ScopeServer); len(attrs) != 0 {
		t.Errorf("backfill wrote attributes: %v", attrs)
	}
	if runs, _ := f.db.RunLog(f.ctx, fired, 10); len(runs) != 0 {
		t.Errorf("backfill started an automation %d times", len(runs))
	}
}

func TestRollup(t *testing.T) {
	f := newFixture(t, "engine_rollup")
	north := f.asset("North", map[string]string{"site": "north"})
	south := f.asset("South", map[string]string{"site": "south"})
	a := f.device("a", map[string]string{"site": "north", "kind": "room"})
	b := f.device("b", map[string]string{"site": "north", "kind": "room"})
	c := f.device("c", map[string]string{"site": "south", "kind": "room"})
	f.calc("rooms", `{"kind":"rollup","source":{"labels":{"kind":"room"}},"to":{"label":"site"},"every":"1m","outputs":[
		{"stream":"avg_temp","fn":"avg","expr":"temp"},{"stream":"hot_rooms","fn":"count","expr":"temp > 25 ? 1 : null"}]}`)
	f.write(a, "temp", f.now, 20)
	f.write(b, "temp", f.now, 30)
	f.write(c, "temp", f.now, 10)
	f.drain()
	f.noErrors(store.Calculations)
	if v := f.latest(north, "avg_temp"); v != 25.0 {
		t.Errorf("north %v", v)
	}
	if v := f.latest(north, "hot_rooms"); v != 1.0 {
		t.Errorf("hot rooms %v", v)
	}
	if v := f.latest(south, "avg_temp"); v != 10.0 {
		t.Errorf("south %v", v)
	}
	// The next result waits for the interval, then uses the newest values.
	f.now = f.now.Add(20 * time.Second)
	f.write(b, "temp", f.now, 22)
	f.drain()
	if v := f.latest(north, "avg_temp"); v != 25.0 {
		t.Errorf("recomputed too early: %v", v)
	}
	f.now = f.now.Add(41 * time.Second)
	f.drain()
	if v := f.latest(north, "avg_temp"); v != 21.0 {
		t.Errorf("not recomputed: %v", v)
	}
	if v := f.latest(north, "hot_rooms"); v != 0.0 {
		t.Errorf("hot rooms after cooling: %v", v)
	}
}

func TestGeofence(t *testing.T) {
	f := newFixture(t, "engine_geo")
	yard := f.asset("Yard", map[string]string{"fleet": "one"})
	f.attr(yard, "perimeter", `{"polygon":[[44.0,-63.0],[44.0,-62.0],[45.0,-62.0],[45.0,-63.0]]}`)
	d := f.device("truck", map[string]string{"fleet": "one"})
	f.calc("zones", `{"kind":"geofence","source":{"labels":{"fleet":"one"}},"position":{"lat":"lat","lon":"lon"},"zones":[
		{"name":"yard","attribute":"perimeter","from":{"label":"fleet"}},
		{"name":"depot","shapes":[{"circle":{"lat":44.5,"lon":-62.5,"radius":1000}}]}]}`)
	at := func(min int, lat, lon float64) {
		if err := f.db.WritePoints(f.ctx, d, f.now.Add(time.Duration(min)*time.Minute), map[string]any{"lat": lat, "lon": lon}); err != nil {
			t.Fatal(err)
		}
		f.drain()
	}
	at(-3, 43, -62.5)
	f.noErrors(store.Calculations)
	if f.latest(d, "yard.inside") != 0.0 || f.latest(d, "yard.event") != nil {
		t.Error("first position is outside, with no event")
	}
	at(-2, 44.5, -62.5)
	if f.latest(d, "yard.inside") != 1.0 || f.latest(d, "yard.event") != "entered" || f.latest(d, "depot.inside") != 1.0 {
		t.Error("not inside both")
	}
	at(-1, 44.6, -62.5)
	if f.latest(d, "depot.event") != "left" || f.latest(d, "yard.event") != "entered" {
		t.Error("leaving the depot only")
	}
}

type fakeAI struct {
	mu      sync.Mutex
	prompts []string
	fail    error
}

func (a *fakeAI) Ask(_ context.Context, _, _, prompt string, _ []AIField) (map[string]any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.prompts = append(a.prompts, prompt)
	if a.fail != nil {
		return nil, a.fail
	}
	return map[string]any{"cause": "door", "urgent": true}, nil
}

type mailbox struct{ got []Mail }

func (m *mailbox) Send(x Mail) error { m.got = append(m.got, x); return nil }

func TestAutomation(t *testing.T) {
	f := newFixture(t, "engine_auto")
	var mu sync.Mutex
	var hooks []map[string]any
	var keys []string
	status := 500
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		hooks = append(hooks, m)
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		w.WriteHeader(status)
	}))
	defer srv.Close()
	brain, box := &fakeAI{}, &mailbox{}
	f.eng.AI, f.eng.Mail = brain, box

	d := f.device("freezer", map[string]string{"site": "a", "kind": "cold"})
	fan := f.device("fan", map[string]string{"site": "a", "role": "fan"})
	f.device("other fan", map[string]string{"site": "b", "role": "fan"})
	id := f.auto("too warm", `{"source":{"labels":{"kind":"cold"}},"when":"temp > -10","steps":[
		{"type":"ai","name":"why","prompt":"{{device.name}} is at {{temp}}. Door: {{door}}","fields":[{"name":"cause"},{"name":"urgent","type":"bool"}]},
		{"type":"if","when":"why.urgent","then":[
			{"type":"command","command":"speed","params":{"level":"{{abs(temp)}}"},"to":{"label":"site","kind":"device","labels":{"role":"fan"}}},
			{"type":"webhook","url":"`+srv.URL+`","body":{"text":"{{device.name}}: {{why.cause}}","temp":"{{temp}}"}}],
		 "else":[{"type":"write","stream":"note","expr":"'fine'"}]},
		{"type":"wait","for":"5m"},
		{"type":"if","when":"temp > -10","then":[{"type":"email","emails":["ops@example.com"],"subject":"{{device.name}} still at {{temp}}"}]},
		{"type":"write","attribute":"last_cause","expr":"why.cause"}]}`)
	run := func() store.Run {
		t.Helper()
		if _, err := f.eng.RunDue(f.ctx); err != nil {
			t.Fatal(err)
		}
		runs, err := f.db.RunLog(f.ctx, id, 10)
		if err != nil || len(runs) == 0 {
			t.Fatal(runs, err)
		}
		return runs[0]
	}

	f.write(d, "temp", f.now, -20)
	f.write(d, "door", f.now, 1)
	f.drain()
	if runs, _ := f.db.RunLog(f.ctx, id, 10); len(runs) != 0 {
		t.Fatal("fired while cold")
	}
	f.now = f.now.Add(time.Second)
	f.write(d, "temp", f.now, -5)
	f.now = f.now.Add(time.Second)
	f.write(d, "temp", f.now, -4) // still true: no second run
	f.drain()
	r := run()
	if r.Status != "queued" || r.Attempts != 1 || !strings.Contains(r.Error, "500") {
		t.Fatalf("after a failing webhook: %+v", r)
	}
	if runs, _ := f.db.RunLog(f.ctx, id, 10); len(runs) != 1 {
		t.Fatalf("%d runs", len(runs))
	}
	if brain.prompts[0] != "freezer is at -5. Door: 1" {
		t.Errorf("prompt %q", brain.prompts[0])
	}

	// The retry goes on at the webhook: no second AI call or command.
	status = 200
	f.now = f.now.Add(11 * time.Second)
	r = run()
	if r.Status != "waiting" || len(brain.prompts) != 1 || len(hooks) != 2 || keys[0] != keys[1] || keys[0] == "" {
		t.Fatalf("after the retry: %s, %d prompts, %d hooks, keys %v", r.Status, len(brain.prompts), len(hooks), keys)
	}
	if hooks[1]["text"] != "freezer: door" || hooks[1]["temp"] != -5.0 {
		t.Errorf("webhook body %v", hooks[1])
	}
	cmds, _ := f.db.Commands(f.ctx, fan, 10)
	if len(cmds) != 1 || cmds[0].Name != "speed" || !strings.Contains(string(cmds[0].Params), "5") {
		t.Errorf("commands %+v", cmds)
	}

	// After the wait the inputs are read again: it has cooled down.
	f.now = f.now.Add(4 * time.Minute)
	f.write(d, "temp", f.now, -19)
	f.drain()
	f.now = f.now.Add(2 * time.Minute)
	r = run()
	if r.Status != "done" || len(box.got) != 0 {
		t.Fatalf("after the wait: %+v, mail %v", r, box.got)
	}
	attrs, _ := f.db.AttributeMap(f.ctx, d, store.ScopeServer)
	if string(attrs["last_cause"]) != `"door"` {
		t.Errorf("attributes %v", attrs)
	}
	f.noErrors(store.Automations)

	// It cooled down, so getting warm again fires again. A permanent
	// failure is not retried and shows on the automation.
	brain.fail = Permanent(errors.New("no key"))
	f.now = f.now.Add(time.Minute)
	f.write(d, "temp", f.now, 0)
	f.drain()
	if r = run(); r.Status != "failed" || r.Error != "no key" {
		t.Fatalf("%+v", r)
	}
	p, _ := f.db.GetProcessor(f.ctx, store.Automations, id)
	if p.LastError != "freezer: no key" || p.Runs != 2 {
		t.Errorf("%+v", p)
	}
}

func TestAutomationLimits(t *testing.T) {
	f := newFixture(t, "engine_limits")
	d := f.device("s", map[string]string{"k": "x"})
	id := f.auto("each", `{"source":{"labels":{"k":"x"}},"streams":["v"],"cooldown":"10s","maxPerHour":2,"steps":[{"type":"write","stream":"v","expr":"v + 1"}]}`)
	for i := range 6 {
		f.now = f.now.Add(6 * time.Second)
		f.write(d, "v", f.now, float64(i*10))
		f.drain()
		if _, err := f.eng.RunDue(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.drain() // its own output does not start it again
	}
	runs, _ := f.db.RunLog(f.ctx, id, 10)
	if len(runs) != 2 {
		t.Errorf("%d runs", len(runs))
	}
	p, _ := f.db.GetProcessor(f.ctx, store.Automations, id)
	if !strings.Contains(p.LastError, "limit of 2 runs") {
		t.Errorf("last error %q", p.LastError)
	}
	// Old data, as after an outage, starts nothing.
	f.now = f.now.Add(5 * time.Hour)
	f.write(d, "v", f.now.Add(-2*time.Hour), 7)
	f.drain()
	if runs, _ := f.db.RunLog(f.ctx, id, 10); len(runs) != 2 {
		t.Error("old data started a run")
	}
}

func TestAutomationOnAlarm(t *testing.T) {
	f := newFixture(t, "engine_onalarm")
	d := f.device("s", map[string]string{"k": "x"})
	id := f.auto("alarm", `{"source":{"labels":{"k":"x"}},"on":"alarm","when":"event.kind == 'raised'","steps":[{"type":"write","stream":"note","expr":"event.alarm + ' ' + event.value"}]}`)
	spec, _ := json.Marshal(map[string]any{"source": map[string]any{"deviceId": d, "stream": "v"}, "condition": map[string]any{"op": "gt", "value": 5}})
	if _, err := f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: "High", Spec: spec, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, v := range []float64{9, 1} { // raised, then cleared
		f.now = f.now.Add(time.Minute)
		f.write(d, "v", f.now, v)
		if err := f.eng.RunAlarms(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.drain()
		if _, err := f.eng.RunDue(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if runs, _ := f.db.RunLog(f.ctx, id, 10); len(runs) != 1 {
		t.Errorf("%d runs", len(runs))
	}
	if v := f.latest(d, "note"); v != "High 9" {
		t.Errorf("note %v", v)
	}
}

func TestSpecsAreChecked(t *testing.T) {
	src := `"source":{"labels":{"k":"x"}}`
	for _, s := range []string{
		`{"outputs":[{"stream":"a","expr":"b"}]}`,
		`{` + src + `}`,
		`{` + src + `,"outputs":[{"stream":"a","expr":"a+1"}]}`,
		`{` + src + `,"outputs":[{"stream":"a","expr":"1"}]}`,
		`{` + src + `,"outputs":[{"stream":"a b","expr":"b"}]}`,
		`{` + src + `,"outputs":[{"attribute":"a","scope":"client","expr":"b"}]}`,
		`{` + src + `,"kind":"rollup","outputs":[{"stream":"a","fn":"avg","expr":"b"}]}`,
		`{` + src + `,"kind":"rollup","to":{"label":"s"},"outputs":[{"stream":"a","expr":"b"}]}`,
		`{` + src + `,"kind":"geofence","zones":[{"name":"z","shapes":[{"polygon":[[1,1],[2,2]]}]}]}`,
		`{` + src + `,"kind":"geofence","zones":[{"name":"z","shapes":[{"polygon":[[1,1],[2,2],[91,0]]}]}]}`,
		`{` + src + `,"inputs":{"ts":{"stream":"b"}},"outputs":[{"stream":"a","expr":"b"}]}`,
	} {
		if _, err := CompileCalc([]byte(s)); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
	for _, s := range []string{
		`{` + src + `,"when":"a>1"}`,
		`{` + src + `,"steps":[{"type":"set","name":"x","expr":"1"}]}`,
		`{` + src + `,"when":"a>1","steps":[{"type":"launch"}]}`,
		`{` + src + `,"when":"a>1","steps":[{"type":"webhook","url":"file:///etc/passwd"}]}`,
		`{` + src + `,"when":"a>1","steps":[{"type":"webhook","url":"https://x.example","body":{"a":"{{ b"}}]}`,
		`{` + src + `,"when":"a>1","steps":[{"type":"email","emails":["x"],"subject":"s"}]}`,
		`{` + src + `,"when":"a>1","steps":[{"type":"command","command":"ota_update"}]}`,
		`{` + src + `,"when":"a>1","steps":[{"type":"wait","for":"100h"}]}`,
		`{` + src + `,"mode":"change","streams":["a"],"steps":[{"type":"wait","for":"1m"}]}`,
	} {
		if _, err := CompileAutomation([]byte(s)); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
