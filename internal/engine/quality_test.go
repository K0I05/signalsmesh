package engine

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/quality"
	"github.com/K0I05/signalsmesh/internal/store"
)

const testChecks = `{"kind":"quality","source":{"labels":{"kind":"station"}},"quality":{
	"near":{"km":30},
	"streams":{"temperature":{"min":-60,"max":57,"jump":[{"by":3,"in":"3m"},{"by":20,"in":"60m"}],"near":8},
		"pavement*.surface_temperature":{"min":-60,"max":80}},
	"derived":{"road_surface_min":["pavement*.surface_temperature"]}}}`

func (f *fixture) send(id string, ts time.Time, values map[string]any) {
	f.t.Helper()
	if err := f.db.WritePoints(f.ctx, id, ts, values); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) marked(id, stream string, want quality.Mark, checks ...string) {
	f.t.Helper()
	m, err := f.db.Latest(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	p, ok := m[stream]
	if !ok || p.Mark == nil || *p.Mark != want || !slices.Equal(p.Checks, checks) {
		f.t.Errorf("%s is %v %v, want %v %v", stream, p.Mark, p.Checks, want, checks)
	}
}

func TestQualityMarks(t *testing.T) {
	f := newFixture(t, "engine_quality")
	d := f.device("s1", map[string]string{"kind": "station"})
	f.calc("checks", testChecks)
	f.calc("double", `{"source":{"labels":{"kind":"station"}},"outputs":[{"stream":"double","expr":"temperature * 2"}]}`)
	f.calc("max", `{"source":{"labels":{"kind":"station"}},"inputs":{"t":{"stream":"temperature","window":"1h"}},"outputs":[{"stream":"hourmax","expr":"max(t)"}]}`)
	t0 := f.now.Add(-30 * time.Minute)
	f.send(d, t0, map[string]any{"temperature": 1.0, "other": 5.0})
	f.drain()
	f.marked(d, "temperature", quality.Good)
	if m, _ := f.db.Latest(f.ctx, d); m["other"].Mark != nil {
		t.Error("a stream without checks has a mark")
	}
	if f.latest(d, "double") != 2.0 || f.latest(d, quality.StreamPercent) != 100.0 || f.latest(d, quality.StreamBad) != 0.0 {
		t.Error("results of a good reading")
	}

	// Nothing is worked out from a bad one.
	f.send(d, t0.Add(time.Minute), map[string]any{"temperature": 727.9})
	f.drain()
	f.marked(d, "temperature", quality.Bad, quality.CheckRange)
	if f.latest(d, "double") != 2.0 || f.latest(d, "hourmax") != 1.0 || f.latest(d, quality.StreamBad) != 1.0 || f.latest(d, quality.StreamPercent) != 0.0 {
		t.Error("a bad reading was used")
	}
	// What is worked out from a suspect one is suspect.
	f.send(d, t0.Add(2*time.Minute), map[string]any{"temperature": 9.0})
	f.drain()
	f.marked(d, "temperature", quality.Suspect, quality.CheckJump)
	f.marked(d, "double", quality.Suspect, quality.CheckInput)
	f.marked(d, "hourmax", quality.Suspect, quality.CheckInput)
	if f.latest(d, "hourmax") != 9.0 || f.latest(d, quality.StreamSuspect) != 1.0 || f.latest(d, quality.StreamBad) != 0.0 {
		t.Error("results of a suspect reading")
	}
	// The same again changes nothing; the third at this level is believed.
	f.send(d, t0.Add(2*time.Minute), map[string]any{"temperature": 9.0})
	f.send(d, t0.Add(3*time.Minute), map[string]any{"temperature": 9.1})
	f.marked(d, "temperature", quality.Suspect, quality.CheckJump)
	f.send(d, t0.Add(4*time.Minute), map[string]any{"temperature": 9.2})
	f.marked(d, "temperature", quality.Good)
	f.drain()
	f.noErrors(store.Calculations)

	from, to := t0.Add(-time.Hour), f.now
	bs, err := f.db.Buckets(f.ctx, d, "temperature", from, to, 24*time.Hour, "max")
	if err != nil {
		t.Fatal(err)
	}
	var n, sus, bad int64
	for _, b := range bs {
		n, sus, bad = n+b.Count, sus+b.Suspect, bad+b.Bad
		if b.Max > 10 {
			t.Error("a chart shows the bad reading")
		}
	}
	if n != 4 || sus != 2 || bad != 1 {
		t.Errorf("buckets count %d, %d suspect, %d bad", n, sus, bad)
	}
	stats, err := f.db.StreamStats(f.ctx, []string{d}, []string{"temperature"}, from, to)
	if err != nil || len(stats) != 1 || *stats[0].Max != 9.2 || stats[0].Count != 4 {
		t.Errorf("report %+v %v", stats, err)
	}
	pts, _, err := f.db.RawPoints(f.ctx, d, "temperature", from, to)
	if err != nil || len(pts) != 4 || !pts[1].Suspect() {
		t.Errorf("raw points %+v %v", pts, err)
	}
	if p, err := f.db.ValueAt(f.ctx, d, "temperature", t0.Add(90*time.Second)); p != nil || err != nil {
		t.Error("the value before a bad one stands in for it")
	}

	// A flow over suspect readings.
	fl, err := f.db.CreateFlow(f.ctx, store.Flow{WorkspaceID: f.ws, Name: "avg", Enabled: true, Spec: json.RawMessage(
		`{"source":{"deviceId":"` + d + `","stream":"temperature"},"aggregate":{"fn":"max","window":"1h"},"output":{"stream":"tmax"}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetFlowWatermark(f.ctx, fl.ID, from.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(2 * time.Hour)
	if fl, err = f.db.GetFlow(f.ctx, fl.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.eng.RunFlow(f.ctx, fl); err != nil {
		t.Fatal(err)
	}
	f.marked(d, "tmax", quality.Suspect, quality.CheckInput)
}

func TestQualityAlarms(t *testing.T) {
	f := newFixture(t, "engine_quality_alarm")
	d := f.device("s1", map[string]string{"kind": "station"})
	f.calc("checks", testChecks)
	r, err := f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: "hot", Enabled: true,
		Spec: json.RawMessage(`{"source":{"deviceId":"` + d + `","stream":"temperature"},"condition":{"op":"gt","value":8}}`)})
	if err != nil {
		t.Fatal(err)
	}
	t0 := f.now.Add(-30 * time.Minute)
	at := t0
	step := func(v float64) *store.Alarm {
		t.Helper()
		f.send(d, at, map[string]any{"temperature": v})
		at = at.Add(time.Minute)
		if err := f.eng.RunAlarmRule(f.ctx, r); err != nil {
			t.Fatal(err)
		}
		open, err := f.db.OpenAlarms(f.ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if a, ok := open[d]; ok {
			return &a
		}
		return nil
	}
	step(1)
	if step(700) != nil {
		t.Error("a bad reading raised an alarm")
	}
	a := step(9)
	if a == nil || !a.Suspect || a.Unsure {
		t.Fatalf("a suspect reading must raise a marked alarm: %+v", a)
	}
	a = step(-300)
	if a == nil || !a.Unsure {
		t.Fatalf("an alarm must stay on while its sensor is bad: %+v", a)
	}
	if step(1) != nil {
		t.Error("the alarm is not over")
	}
}

func TestQualityHolds(t *testing.T) {
	f := newFixture(t, "engine_quality_hold")
	f.now = time.Now().UTC().Truncate(time.Second)
	d := f.device("s1", map[string]string{"kind": "station"})
	f.calc("checks", testChecks)
	t0 := f.now.Add(-30 * time.Minute)
	f.send(d, t0, map[string]any{"temperature": 1.0})
	f.send(d, t0.Add(time.Minute), map[string]any{"temperature": 9.0})
	f.send(d, t0.Add(2*time.Minute), map[string]any{"temperature": 700.0})
	hold := store.QualityHold{Stream: "temperature", Mark: quality.Bad, Note: "being repaired", Since: t0.Add(time.Minute), SetBy: "a", SetAt: f.now}
	if err := f.db.HoldQuality(f.ctx, d, hold); err != nil {
		t.Fatal(err)
	}
	f.marked(d, "temperature", quality.Bad, quality.CheckRange, quality.CheckOperator)
	marks := func() (out []quality.Mark) {
		pts, err := f.db.Points(f.ctx, d, "temperature", t0, f.now, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pts {
			out = append(out, *p.Mark)
		}
		return
	}
	if m := marks(); !slices.Equal(m, []quality.Mark{0, 2, 2}) {
		t.Errorf("held: %v", m)
	}
	f.send(d, t0.Add(3*time.Minute), map[string]any{"temperature": 1.0})
	f.marked(d, "temperature", quality.Bad, quality.CheckOperator)
	if err := f.db.EndQualityHold(f.ctx, d, "temperature", true, "a", f.now); err != nil {
		t.Fatal(err)
	}
	if m := marks(); !slices.Equal(m, []quality.Mark{0, 1, 2, 0}) {
		t.Errorf("undone: %v", m)
	}
	hold.Mark, hold.Note = quality.Good, "checked by hand"
	if err := f.db.HoldQuality(f.ctx, d, hold); err != nil {
		t.Fatal(err)
	}
	if m := marks(); !slices.Equal(m, []quality.Mark{0, 0, 2, 0}) { // no one can make 700 °C possible
		t.Errorf("trusted: %v", m)
	}
	q, err := f.db.Quality(f.ctx, d, f.now)
	if err != nil || q.Calculation == "" || len(q.Holds) != 1 || len(q.Streams) != 1 || q.Streams[0].Day.Bad != 1 || q.Streams[0].Limits == nil {
		t.Errorf("quality %+v %v", q, err)
	}
	log, _, err := f.db.OperatorLog(f.ctx, store.LogQuery{Workspaces: []string{f.ws}, From: f.now.Add(-time.Hour), To: f.now.Add(time.Hour), Kinds: []string{store.LogQuality}, Limit: 10})
	if err != nil || len(log) != 3 {
		t.Errorf("log %+v %v", log, err)
	}

	// The device's own limits.
	if err := f.db.SetQualityLimits(f.ctx, d, json.RawMessage(`{"temperature":{"min":99}}`)); err == nil {
		t.Error("limits that leave nothing were accepted")
	}
	if err := f.db.SetQualityLimits(f.ctx, d, json.RawMessage(`{"temperature":{"max":5}}`)); err != nil {
		t.Fatal(err)
	}
	f.send(d, t0.Add(4*time.Minute), map[string]any{"temperature": 6.0})
	f.marked(d, "temperature", quality.Bad, quality.CheckRange)
	if err := f.db.SetQualityLimits(f.ctx, d, json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	f.send(d, t0.Add(5*time.Minute), map[string]any{"temperature": 6.0})
	f.marked(d, "temperature", quality.Good, quality.CheckJump)
}

func TestQualityNeighbours(t *testing.T) {
	f := newFixture(t, "engine_quality_near")
	labels := map[string]string{"kind": "station"}
	t0 := f.now.Add(-10 * time.Minute)
	for i, name := range []string{"a", "b", "far"} {
		id := f.device(name, labels)
		f.attr(id, "latitude", []string{"45.1", "45.0", "47"}[i])
		f.attr(id, "longitude", "-64")
		f.send(id, t0, map[string]any{"temperature": []float64{1, 2, 30}[i]})
	}
	d := f.device("d", labels)
	f.send(d, t0, map[string]any{"latitude": 45.05, "longitude": -64.0})
	f.calc("checks", testChecks)
	f.send(d, t0.Add(time.Minute), map[string]any{"temperature": 15.0})
	f.marked(d, "temperature", quality.Suspect, quality.CheckNear)
	f.send(d, t0.Add(2*time.Minute), map[string]any{"temperature": 5.0, "pavement1.surface_temperature": 99.0, "road_surface_min": 99.0})
	f.marked(d, "road_surface_min", quality.Bad, quality.CheckDerived)
}

func TestQualityReplay(t *testing.T) {
	f := newFixture(t, "engine_quality_try")
	d := f.device("s1", map[string]string{"kind": "station"})
	for i := range 20 {
		v := 1.0
		if i == 7 {
			v = 12
		}
		f.send(d, f.now.Add(time.Duration(i-30)*time.Minute), map[string]any{"temperature": v})
	}
	c, err := CompileCalc([]byte(testChecks))
	if err != nil {
		t.Fatal(err)
	}
	x, err := f.eng.TryCalc(f.ctx, f.ws, c, d)
	if err != nil || x.Quality == nil || x.Quality.Reports != 20 || len(x.Quality.Streams) != 1 || x.Quality.Streams[0].Suspect != 1 || x.Quality.Streams[0].Checks[0].Check != quality.CheckJump {
		t.Errorf("replay %+v %v", x.Quality, err)
	}
}
