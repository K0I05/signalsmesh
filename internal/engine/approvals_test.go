package engine

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/packs"
	"github.com/K0I05/signalsmesh/internal/store"
)

type approvalFixture struct {
	*fixture
	station, sign, user, auto string
}

const iceSign = `{"source":{"labels":{"kind":"weather"}},"when":"icy","mode":"every","cooldown":"55m","streams":["icy","temp"],
	"inputs":{"icy":{"stream":"icy","maxAge":"10m"},"temp":{"stream":"temp"}},
	"steps":[{"type":"command","command":"write","ttl":"2m","params":{"stream":"message","value":{"text":"ICE {{temp}}"}},
		"to":{"label":"corridor","kind":"device","labels":{"kind":"sign"}},
		"approval":{"within":"15m","note":"{{device.name}} sees ice"}},
		{"type":"set","name":"after","expr":"temp"}]}`

func newApprovals(t *testing.T, name string) *approvalFixture {
	f := &approvalFixture{fixture: newFixture(t, name)}
	f.station = f.device("station", map[string]string{"kind": "weather", "corridor": "102"})
	f.sign = f.device("sign", map[string]string{"kind": "sign", "corridor": "102"})
	f.device("elsewhere", map[string]string{"kind": "sign", "corridor": "7"})
	u, err := f.db.CreateUser(f.ctx, store.User{Email: "op@example.com", Name: "Op"})
	if err != nil {
		t.Fatal(err)
	}
	f.user = u.ID
	f.auto = f.fixture.auto("ice", iceSign)
	return f
}

// step moves time on, reports what the station sees and has the engine work.
func (f *approvalFixture) step(d time.Duration, icy, temp float64) {
	f.t.Helper()
	f.now = f.now.Add(d)
	if err := f.db.WritePoints(f.ctx, f.station, f.now, map[string]any{"icy": icy, "temp": temp}); err != nil {
		f.t.Fatal(err)
	}
	f.drain()
	f.runDue()
}

func (f *approvalFixture) runDue() {
	f.t.Helper()
	if _, err := f.eng.RunDue(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

func (f *approvalFixture) pending(want int) []store.Approval {
	f.t.Helper()
	list, err := f.db.Approvals(f.ctx, []string{f.ws}, true, f.now, 10)
	if err != nil || len(list) != want {
		f.t.Fatalf("pending: want %d, got %+v %v", want, list, err)
	}
	return list
}

func (f *approvalFixture) sent(want int) []store.Command {
	f.t.Helper()
	list, err := f.db.Commands(f.ctx, f.sign, 10)
	if err != nil || len(list) != want {
		f.t.Fatalf("commands: want %d, got %+v %v", want, list, err)
	}
	return list
}

func (f *approvalFixture) decide(a store.Approval, approve bool, params string) {
	f.t.Helper()
	p := a.Params
	if params != "" {
		p = json.RawMessage(params)
	}
	if _, err := f.db.Decide(f.ctx, a.ID, store.Decision{Approve: approve, Params: p, UserID: f.user, UserName: "op@example.com"}, f.now); err != nil {
		f.t.Fatal(err)
	}
}

// lastRun returns the newest run's status and log as text.
func (f *approvalFixture) lastRun() (string, string) {
	f.t.Helper()
	runs, err := f.db.RunLog(f.ctx, f.auto, 1)
	if err != nil || len(runs) == 0 {
		f.t.Fatal(runs, err)
	}
	return runs[0].Status, string(runs[0].Log)
}

func TestApprovalSends(t *testing.T) {
	f := newApprovals(t, "engine_appr_send")
	f.step(0, 0, 3)
	f.pending(0)
	f.step(time.Minute, 1, -1)
	a := f.pending(1)[0]
	if a.Note != "station sees ice" || len(a.Targets) != 1 || a.Targets[0].Name != "sign" || !strings.Contains(string(a.Params), "ICE -1") || !strings.Contains(string(a.Values), `"icy": 1`) {
		t.Errorf("%+v %s %s", a, a.Params, a.Values)
	}
	f.sent(0) // nothing goes out before the answer
	// More readings neither ask again nor change what is asked.
	f.step(time.Minute, 1, -2)
	if b := f.pending(1)[0]; b.ID != a.ID {
		t.Error("asked twice")
	}
	f.sent(0)
	f.decide(a, true, `{"stream":"message","value":{"text":"ICY ROAD"}}`)
	cmd := f.sent(1)[0]
	if !strings.Contains(string(cmd.Params), "ICY ROAD") || cmd.CreatedBy == nil || *cmd.CreatedBy != f.user || cmd.ExpiresAt.Sub(cmd.CreatedAt) != 2*time.Minute {
		t.Errorf("%+v %s", cmd, cmd.Params)
	}
	f.runDue()
	if st, log := f.lastRun(); st != "done" || !strings.Contains(log, "approved by op@example.com, who changed it") || !strings.Contains(log, "after = -2") {
		t.Errorf("%s %s", st, log)
	}
	f.sent(1) // the run does not send it a second time
	// Answering twice does nothing.
	if _, err := f.db.Decide(f.ctx, a.ID, store.Decision{Approve: true, Params: a.Params, UserID: f.user}, f.now); !errors.Is(err, store.ErrNotFound) {
		t.Error(err)
	}
	// Quiet during the cooldown, asked again after it.
	f.step(10*time.Minute, 1, -3)
	f.pending(0)
	f.step(50*time.Minute, 1, -4)
	f.decide(f.pending(1)[0], true, "")
	// Asked again at once when it ended and is back, but not after a no.
	f.step(time.Minute, 0, 1)
	f.step(time.Minute, 1, -1)
	f.decide(f.pending(1)[0], false, "")
	f.step(time.Minute, 0, 1)
	f.step(time.Minute, 1, -1)
	f.pending(0)
	f.step(55*time.Minute, 1, -2)
	f.pending(1)
	f.noErrors(store.Automations)
}

func TestApprovalWithdrawn(t *testing.T) {
	f := newApprovals(t, "engine_appr_withdraw")
	f.step(0, 1, -1)
	a := f.pending(1)[0]
	f.step(time.Minute, 0, 1)
	f.pending(0)
	if _, err := f.db.Decide(f.ctx, a.ID, store.Decision{Approve: true, Params: a.Params, UserID: f.user}, f.now); !errors.Is(err, store.ErrNotFound) {
		t.Error("a withdrawn command was approved", err)
	}
	f.runDue()
	if st, log := f.lastRun(); st != "done" || !strings.Contains(log, "no longer needed: the condition ended") || strings.Contains(log, "after") {
		t.Errorf("%s %s", st, log)
	}
	// It comes back at once, not after the cooldown.
	f.step(time.Minute, 1, -1)
	a = f.pending(1)[0]

	// The condition may end before the run got to ask.
	f.decide(a, false, "")
	f.runDue()
	if st, log := f.lastRun(); st != "done" || !strings.Contains(log, "turned down by op@example.com") || strings.Contains(log, "after") {
		t.Errorf("%s %s", st, log)
	}
	f.sent(0)
	f.now = f.now.Add(time.Hour)
	for _, icy := range []float64{1, 0} {
		f.now = f.now.Add(time.Second)
		if err := f.db.WritePoints(f.ctx, f.station, f.now, map[string]any{"icy": icy, "temp": icy}); err != nil {
			t.Fatal(err)
		}
	}
	f.drain()
	f.runDue()
	f.pending(0)
	if st, log := f.lastRun(); st != "done" || !strings.Contains(log, "the condition ended") {
		t.Errorf("%s %s", st, log)
	}

	// Pausing, changing or deleting the automation takes its questions back.
	f.step(time.Minute, 1, -1)
	f.pending(1)
	p, _ := f.db.GetProcessor(f.ctx, store.Automations, f.auto)
	p.Enabled = false
	if _, err := f.db.UpdateProcessor(f.ctx, store.Automations, p); err != nil {
		t.Fatal(err)
	}
	f.pending(0)
	p.Enabled = true
	if _, err := f.db.UpdateProcessor(f.ctx, store.Automations, p); err != nil {
		t.Fatal(err)
	}
	f.runDue()
	f.step(time.Minute, 1, -5)
	a = f.pending(1)[0]
	if err := f.db.DeleteProcessor(f.ctx, store.Automations, f.auto); err != nil {
		t.Fatal(err)
	}
	f.pending(0)
	if a, err := f.db.GetApproval(f.ctx, a.ID); err != nil || a.Status != "withdrawn" || a.AutomationName != "ice" {
		t.Errorf("the record is gone: %+v %v", a, err)
	}
}

func TestApprovalUnanswered(t *testing.T) {
	f := newApprovals(t, "engine_appr_expire")
	f.step(0, 1, -1)
	a := f.pending(1)[0]
	f.step(14*time.Minute, 1, -6)
	// Time is up while the ice is still there: asked anew, with the values of now.
	f.now = f.now.Add(time.Minute)
	if _, err := f.db.Decide(f.ctx, a.ID, store.Decision{Approve: true, Params: a.Params, UserID: f.user}, f.now); !errors.Is(err, store.ErrNotFound) {
		t.Error("answered too late", err)
	}
	f.runDue()
	b := f.pending(1)[0]
	if b.ID == a.ID || !strings.Contains(string(b.Params), "ICE -6") {
		t.Errorf("%+v", b)
	}
	// No news from the station: what it saw no longer counts.
	f.now = f.now.Add(16 * time.Minute)
	f.runDue()
	f.pending(0)
	if st, log := f.lastRun(); st != "done" || strings.Count(log, "nobody answered in time") != 2 {
		t.Errorf("%s %s", st, log)
	}
	f.sent(0)
	f.noErrors(store.Automations)
}

func TestApprovalSpec(t *testing.T) {
	head := `{"source":{"labels":{"k":"x"}},"when":"a","steps":[`
	for name, step := range map[string]string{
		"not a command": `{"type":"email","emails":["a@b.c"],"subject":"x","approval":{}}`,
		"too short":     `{"type":"command","command":"x","approval":{"within":"5s"}}`,
		"too long":      `{"type":"command","command":"x","approval":{"within":"25h"}}`,
		"bad note":      `{"type":"command","command":"x","approval":{"note":"{{a +}}"}}`,
	} {
		if _, err := CompileAutomation([]byte(head + step + `]}`)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	a, err := CompileAutomation([]byte(head + `{"type":"command","command":"x","approval":{}}]}`))
	if err != nil || a.spec.Steps[0].Approval.Within.D() != 15*time.Minute {
		t.Error(a, err)
	}
}

// TestCorridorPack runs the starter pack on a road with two signs and one
// segment.
func TestCorridorPack(t *testing.T) {
	f := &approvalFixture{fixture: newFixture(t, "engine_corridor")}
	bundle, err := packs.Bundle("highway-corridor")
	if err != nil {
		t.Fatal(err)
	}
	var b struct {
		Calculations, Automations, ResponsePlans []struct {
			Name string         `json:"name"`
			Spec map[string]any `json:"spec"`
		}
	}
	if err := yaml.Unmarshal(bundle, &b); err != nil || len(b.Automations) != 8 {
		t.Fatal(b, err)
	}
	spec := func(m map[string]any) string { raw, _ := json.Marshal(m); return string(raw) }
	for _, c := range b.Calculations {
		f.calc(c.Name, spec(c.Spec))
	}
	autos := map[string]string{}
	for _, a := range b.Automations {
		autos[a.Name] = f.fixture.auto(a.Name, spec(a.Spec))
	}
	on := func(name, kind string) string {
		return f.device(name, map[string]string{"kind": kind, "corridor": "102"})
	}
	plan := func(name string, i store.Incident) string {
		t.Helper()
		for _, p := range b.ResponsePlans {
			spec, err := DecodePlan(json.RawMessage(spec(p.Spec)))
			if err != nil {
				t.Fatal(p.Name, err)
			}
			if p.Name != name {
				continue
			}
			i.Labels = map[string]string{"corridor": "102"}
			sign := model.Resource{ID: "s", Labels: map[string]string{"kind": "message-sign", "corridor": "102"}}
			list, err := spec.Propose(f.ctx, i, nearby{devices: []model.Resource{sign}})
			if err != nil || !spec.Fits(i) {
				t.Fatal(name, spec, err)
			}
			return string(list[0].Params)
		}
		t.Fatal("no plan", name)
		return ""
	}
	for _, c := range []struct {
		plan, want string
		i          store.Incident
	}{
		{"Crash", `"CRASH AHEAD\nUSE CAUTION"`, store.Incident{Kind: "crash", Severity: "minor"}},
		{"Crash", `"CRASH AHEAD\nLEFT LANE CLOSED"`, store.Incident{Kind: "crash", Severity: "minor", Lanes: "Left lane closed"}},
		{"Stopped vehicle or debris", `"DEBRIS ON ROAD\nUSE CAUTION"`, store.Incident{Kind: "debris", Severity: "minor"}},
		{"Road closed", `"ROAD CLOSED\nUSE OTHER ROUTE"`, store.Incident{Kind: "crash", Severity: "major"}},
		{"Wrong-way driver", "", store.Incident{Kind: "wrong-way", Severity: "minor"}},
	} {
		if got := plan(c.plan, c.i); !strings.Contains(got, c.want) {
			t.Errorf("%s: want %s, got %s", c.plan, c.want, got)
		}
	}
	near, far := on("near", "message-sign"), on("far", "message-sign")
	warning, signal := on("queue", "traffic-warning"), on("signal", "traffic-signal")
	f.device("other", map[string]string{"kind": "message-sign", "corridor": "7"})
	station := f.device("weather", map[string]string{"kind": "road-weather", "corridor": "102", "segment": "east"})
	road := f.asset("East", map[string]string{"kind": "road-segment", "corridor": "102", "segment": "east"})
	u, err := f.db.CreateUser(f.ctx, store.User{Email: "op@example.com", Name: "Op"})
	if err != nil {
		t.Fatal(err)
	}
	f.user, f.sign = u.ID, near
	put := func(id string, after time.Duration, values map[string]any) {
		t.Helper()
		f.now = f.now.Add(after)
		if err := f.db.WritePoints(f.ctx, id, f.now, values); err != nil {
			t.Fatal(err)
		}
		f.drain()
		f.now = f.now.Add(11 * time.Second) // rollups wait a little
		f.drain()
		f.runDue()
	}
	shows := func(text string, left float64) {
		t.Helper()
		put(near, 10*time.Second, map[string]any{"message": text, "minutes_left": left})
		put(far, time.Second, map[string]any{"message": text, "minutes_left": left})
	}
	weather := func(icy float64, temp, visibility, gust float64) {
		t.Helper()
		put(station, 30*time.Second, map[string]any{"road_icy": icy, "road_surface_min": temp, "temperature": temp, "visibility": visibility, "wind_gust": gust})
	}
	asks := func(want string) store.Approval {
		t.Helper()
		a := f.pending(1)[0]
		if !strings.Contains(string(a.Params), want) {
			t.Fatalf("want %s, got %s", want, a.Params)
		}
		return a
	}

	// lasting reports the same weather once a minute.
	lasting := func(minutes int, icy float64, temp, visibility, gust float64) {
		t.Helper()
		for range minutes {
			weather(icy, temp, visibility, gust)
		}
	}
	level := func(id, stream string, want float64) {
		t.Helper()
		if v := f.latest(id, stream); v != want {
			t.Fatalf("%s: want %v, got %v", stream, want, v)
		}
	}

	shows("", 0)
	weather(0, 3, 9000, 5)
	f.pending(0)
	level(road, "hazard_level", 0)
	weather(1, -2, 9000, 5)
	a := asks("ICE ON ROAD")
	if len(a.Targets) != 2 || !strings.Contains(string(a.Params), `"priority": 90`) {
		t.Errorf("%+v %s", a.Targets, a.Params)
	}
	level(road, "surface_level", 2)
	level(road, "hazard_level", 2)
	level(road, "wind_level", 0)
	f.decide(a, true, "")
	shows("ICE ON ROAD\nREDUCE SPEED", 60)
	weather(1, -3, 9000, 5)
	f.pending(0)

	// Another warning takes the signs. Once it is over they are blank, and
	// the weather message is proposed again without waiting for the hour.
	put(warning, time.Second, map[string]any{"queue": true, "queue_state": "slow"})
	f.pending(0) // no timing plan was chosen
	for _, text := range []string{"SLOW TRAFFIC\nAHEAD\nPREPARE TO STOP", "STOPPED VEHICLE\nAHEAD\nUSE CAUTION", "SLOW TRAFFIC\nREDUCE SPEED"} {
		shows(text, 4)
		weather(1, -4, 9000, 5)
		f.pending(0)
		shows("", 0)
		weather(1, -4, 9000, 5)
		f.decide(asks("ICE ON ROAD"), true, "")
		shows("ICE ON ROAD\nREDUCE SPEED", 60)
	}

	// Before the message ends, the next one is proposed.
	shows("ICE ON ROAD\nREDUCE SPEED", 4)
	weather(1, -4, 9000, 5)
	asks("ICE ON ROAD")
	// A thaw has to last before the warning is over; then nobody has to answer.
	weather(0, 2, 9000, 5)
	f.pending(1)
	level(road, "hazard_level", 2)
	lasting(24, 0, 2, 9000, 5)
	f.pending(0)
	level(road, "hazard_level", 0)
	shows("", 0)

	weather(0, 2, 80, 5)
	f.pending(0) // one reading is not fog yet
	lasting(9, 0, 2, 80, 5)
	shows("", 0)
	weather(0, 2, 80, 5)
	asks("FOG AHEAD\\nREDUCE SPEED")
	lasting(24, 0, 2, 9000, 5)
	f.pending(0)

	// Gusts: an advisory first, which a warning takes over at once.
	shows("", 0)
	weather(0, 2, 9000, 17)
	a = asks("TALL VEHICLES")
	f.decide(a, true, "")
	if !strings.Contains(string(a.Params), `"priority": 80`) {
		t.Errorf("%s", a.Params)
	}
	shows("STRONG WINDS\nTALL VEHICLES\nUSE CAUTION", 60)
	weather(0, 2, 9000, 28)
	asks("STRONG WINDS\\nREDUCE SPEED")
	// Between the limits the warning stays, and a new gust starts the wait again.
	lasting(30, 0, 2, 9000, 22)
	level(road, "wind_level", 2)
	lasting(15, 0, 2, 9000, 18)
	weather(0, 2, 9000, 23)
	lasting(15, 0, 2, 9000, 18)
	level(road, "wind_level", 2)
	lasting(9, 0, 2, 9000, 18)
	level(road, "wind_level", 1)
	lasting(24, 0, 2, 9000, 5)
	level(road, "wind_level", 0)
	f.pending(0)

	// Without asking: the advisory, the warning in its place, and a blank sign
	// once the wind is over.
	for _, name := range []string{"Wind advisory", "Strong gusts"} {
		if err := f.db.SetAutomatic(f.ctx, autos[name], []string{station}, true, "op@example.com", f.now); err != nil {
			t.Fatal(err)
		}
	}
	last := func(want string) {
		t.Helper()
		f.pending(0)
		if list, err := f.db.Commands(f.ctx, near, 1); err != nil || !strings.Contains(string(list[0].Params), want) {
			t.Fatalf("want %s, got %+v %v", want, list, err)
		}
	}
	shows("", 0)
	weather(0, 2, 9000, 17)
	last("TALL VEHICLES")
	shows("STRONG WINDS\nTALL VEHICLES\nUSE CAUTION", 60)
	weather(0, 2, 9000, 28)
	last("STRONG WINDS\\nREDUCE SPEED")
	shows("STRONG WINDS\nREDUCE SPEED", 60)
	lasting(24, 0, 2, 9000, 5)
	if list, err := f.db.Commands(f.ctx, near, 2); err != nil || !strings.Contains(string(list[0].Params)+string(list[1].Params), `"replaces": "STRONG WINDS\nREDUCE SPEED"`) {
		t.Fatalf("not taken down: %+v %v", list, err)
	}
	if live, err := f.db.Live(f.ctx, []string{f.ws}, f.now, 10); err != nil || len(live) != 0 {
		t.Errorf("still live: %+v %v", live, err)
	}

	put(warning, time.Second, map[string]any{"queue": false})
	if err := f.db.SetAttributes(f.ctx, warning, store.ScopeServer, map[string]json.RawMessage{"signal_plan": json.RawMessage("3")}); err != nil {
		t.Fatal(err)
	}
	put(warning, time.Second, map[string]any{"queue": true})
	a = asks(`"pattern": 3`)
	if len(a.Targets) != 1 || a.Targets[0].ID != signal {
		t.Errorf("%+v", a.Targets)
	}
	f.noErrors(store.Automations)
	f.noErrors(store.Calculations)
}
