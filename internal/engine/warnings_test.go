package engine

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/warning"
)

type warned struct {
	*fixture
	system, station, first, second, camera, user string
}

const roadDesign = `{"type":"Road condition warning","parts":[
	{"key":"weather","name":"Weather","labels":{"kind":"road-weather"}},
	{"key":"signs","name":"Signs","labels":{"kind":"message-sign"}},
	{"key":"cameras","name":"Cameras","labels":{"kind":"camera"}}],
	"warning":{"inputs":[{"key":"visibility","name":"Visibility","part":"weather","stream":"visibility","combine":"min"}],
	"levels":[
		{"key":"advisory","name":"Advisory","severity":"advisory","any":[{"of":[{"input":"visibility","op":"lt","value":500}]}]},
		{"key":"warning","name":"Warning","severity":"warning","any":[{"of":[{"input":"visibility","op":"lt","value":200}]}]}],
	"responses":[
		{"key":"caution","levels":["advisory"],"action":"message","part":"signs","text":"FOG AHEAD"},
		{"key":"first","levels":["warning"],"action":"message","part":"signs","labels":{"at":"first"},"text":"FOG {{visibility}} M\nSLOW DOWN"},
		{"key":"second","levels":["warning"],"action":"message","part":"signs","labels":{"at":"second"},"text":"DENSE FOG"},
		{"key":"look","levels":["warning"],"action":"camera","part":"cameras","preset":"Road","endPreset":"Home"},
		{"key":"picture","levels":["advisory","warning"],"action":"snapshot","part":"cameras"}]}}`

func newWarned(t *testing.T, name string) *warned {
	f := &warned{fixture: newFixture(t, name)}
	f.station = f.device("station", map[string]string{"kind": "road-weather", "site": "a"})
	f.first = f.device("sign-1", map[string]string{"kind": "message-sign", "site": "a", "at": "first"})
	f.second = f.device("sign-2", map[string]string{"kind": "message-sign", "site": "a", "at": "second"})
	f.camera = f.device("camera", map[string]string{"kind": "camera", "site": "a"})
	f.device("elsewhere", map[string]string{"kind": "message-sign", "site": "b"})
	u, err := f.db.CreateUser(f.ctx, store.User{Email: "op@example.com", Name: "Op"})
	if err != nil {
		t.Fatal(err)
	}
	f.user = u.ID
	var d model.SystemDesign
	if err := json.Unmarshal([]byte(roadDesign), &d); err != nil {
		t.Fatal(err)
	}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	tpl, err := f.db.CreateSystemTemplate(f.ctx, model.SystemTemplate{Resource: model.Resource{OwnerWorkspace: f.ws, Name: "Road"}, Design: d})
	if err != nil {
		t.Fatal(err)
	}
	y, err := f.db.CreateSystem(f.ctx, model.System{Resource: model.Resource{OwnerWorkspace: f.ws, Name: "Alder Pass"}, TemplateID: &tpl.ID,
		Spec: model.SystemSpec{Site: map[string]string{"site": "a"}, WarningMode: model.WarningOn}})
	if err != nil {
		t.Fatal(err)
	}
	f.system = y.ID
	return f
}

// look moves time on, reports the visibility and has the engine work.
func (f *warned) look(after time.Duration, visibility float64) {
	f.t.Helper()
	f.now = f.now.Add(after)
	f.write(f.station, "visibility", f.now, visibility)
	f.work()
}

func (f *warned) work() {
	f.t.Helper()
	if err := f.eng.RunWarnings(f.ctx); err != nil {
		f.t.Fatal(err)
	}
	f.drain()
	if _, err := f.eng.RunDue(f.ctx); err != nil {
		f.t.Fatal(err)
	}
	st, err := f.db.GetWarningState(f.ctx, f.system)
	if err != nil || st.Problem != "" {
		f.t.Fatal(st.Problem, err)
	}
	f.noErrors(store.Automations)
}

func (f *warned) pending() map[string]store.Approval {
	f.t.Helper()
	list, err := f.db.Approvals(f.ctx, []string{f.ws}, true, f.now, 50)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]store.Approval{}
	for _, a := range list {
		out[strings.TrimPrefix(a.AutomationName, "Alder Pass: ")] = a
	}
	return out
}

func (f *warned) automatic() {
	f.t.Helper()
	list, err := f.db.ResponsesOf(f.ctx, f.system)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, p := range list {
		if err := f.db.SetAutomatic(f.ctx, p.ID, []string{f.system}, true, "op@example.com", f.now); err != nil {
			f.t.Fatal(err)
		}
	}
}

// gets checks the commands a device got since the last time, the oldest first,
// and answers them.
func (f *warned) gets(device, status string, want ...string) {
	f.t.Helper()
	list, err := f.db.Commands(f.ctx, device, 50)
	if err != nil {
		f.t.Fatal(err)
	}
	var got []string
	for i := len(list) - 1; i >= 0; i-- {
		if c := list[i]; c.Status == "queued" {
			var p struct {
				Value  map[string]any
				Preset string
			}
			_ = json.Unmarshal(c.Params, &p)
			text, _ := p.Value["text"].(string)
			if old, ok := p.Value["replaces"].(string); ok {
				text = "not " + old
			}
			got = append(got, strings.TrimSpace(c.Name+" "+p.Preset+text))
			if _, err := f.db.FinishCommand(f.ctx, device, c.ID, status == "succeeded", nil, ""); err != nil {
				f.t.Fatal(err)
			}
		}
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		f.t.Fatalf("commands: %q, want %q", got, want)
	}
}

func TestWarningAsksThenSends(t *testing.T) {
	f := newWarned(t, "warning_asks")
	f.look(0, 5000)
	if v := f.latest(f.system, warning.StreamLevel); v != 0.0 || len(f.pending()) != 0 {
		t.Fatal(v, f.pending())
	}
	// Each sign has words of its own, and the picture needs no yes.
	f.look(time.Minute, 120)
	p := f.pending()
	if len(p) != 3 || !strings.Contains(string(p["FOG … M SLOW DOWN"].Params), `FOG 120 M\nSLOW DOWN`) || len(p["DENSE FOG"].Targets) != 1 ||
		p["DENSE FOG"].Targets[0].ID != f.second || !strings.Contains(string(p["DENSE FOG"].Values), `"visibility": 120`) {
		t.Fatalf("%+v", p)
	}
	f.gets(f.camera, "succeeded", "snapshot")
	a := p["DENSE FOG"]
	if _, err := f.db.Decide(f.ctx, a.ID, store.Decision{Approve: true, Params: a.Params, UserID: f.user, UserName: "op"}, f.now); err != nil {
		t.Fatal(err)
	}
	f.gets(f.second, "succeeded", "write DENSE FOG")
	f.gets(f.first, "succeeded")
	// It is over: what was approved comes down and the rest is no longer asked.
	f.look(time.Minute, 5000)
	if len(f.pending()) != 0 {
		t.Fatal(f.pending())
	}
	f.gets(f.second, "succeeded", "write not DENSE FOG")
	f.gets(f.first, "succeeded")
}

func TestWarningGoesByItself(t *testing.T) {
	f := newWarned(t, "warning_auto")
	f.look(0, 5000)
	f.automatic()
	f.look(time.Minute, 400)
	f.gets(f.first, "succeeded", "write FOG AHEAD")
	f.gets(f.second, "succeeded", "write FOG AHEAD")
	// The stronger message replaces the other, which is not taken down before.
	f.look(time.Minute, 150)
	f.gets(f.first, "failed", "write FOG 150 M\nSLOW DOWN")
	f.gets(f.second, "succeeded", "write DENSE FOG")
	f.gets(f.camera, "succeeded", "snapshot", "ptz Road")
	// The first sign refused: it is tried again after a while.
	f.look(2*time.Minute, 140)
	f.gets(f.first, "succeeded")
	f.look(4*time.Minute, 130)
	f.gets(f.first, "succeeded", "write FOG 130 M\nSLOW DOWN")
	f.look(6*time.Minute, 130)
	f.gets(f.first, "succeeded")
	f.gets(f.second, "succeeded")

	// Back to the advisory: the warning comes down, then the advisory goes up.
	f.look(time.Minute, 400)
	f.gets(f.second, "succeeded", "write not DENSE FOG", "write FOG AHEAD")
	f.gets(f.camera, "succeeded", "ptz Home")

	// A person says that there is no fog, for a while.
	m := warning.Manual{Level: warning.None, Until: f.now.Add(10 * time.Minute), By: "op", SetAt: f.now}
	if err := f.db.SetWarningLevel(f.ctx, f.system, &m, f.now); err != nil {
		t.Fatal(err)
	}
	f.look(time.Minute, 400)
	if v := f.latest(f.system, warning.StreamName); v != warning.None {
		t.Fatal(v)
	}
	list, _ := f.db.Live(f.ctx, []string{f.ws}, f.now, 10)
	if len(list) != 0 {
		t.Fatalf("still live: %+v", list)
	}
	f.look(10*time.Minute, 400)
	if v := f.latest(f.system, warning.StreamName); v != "Advisory" {
		t.Fatal(v)
	}
	ch, err := f.db.LevelChanges(f.ctx, f.system, f.now.Add(-time.Hour), f.now, 10)
	if err != nil || len(ch) != 6 || ch[0].Name != "Advisory" || ch[3].Name != "Warning" {
		t.Fatalf("%+v %v", ch, err)
	}

	// The station goes silent. Its last reading counts for 15 minutes, and
	// then as it was for another 15.
	f.now = f.now.Add(14 * time.Minute)
	f.work()
	f.now = f.now.Add(6 * time.Minute)
	f.work()
	if v := f.latest(f.system, warning.StreamMissing); v != 1.0 || f.latest(f.system, warning.StreamName) != "Advisory" {
		t.Fatal(v)
	}
	f.now = f.now.Add(20 * time.Minute)
	f.work()
	if v := f.latest(f.system, warning.StreamName); v != warning.None {
		t.Fatal(v)
	}
}

// Questions that ran out while the server stood still are asked again.
func TestWarningAsksAgainAfterAStop(t *testing.T) {
	f := newWarned(t, "warning_stop")
	f.look(0, 5000)
	f.look(time.Minute, 120)
	first := f.pending()["DENSE FOG"].ID
	if first == "" {
		t.Fatal(f.pending())
	}
	f.now = f.now.Add(40 * time.Minute)
	if _, err := f.eng.RunDue(f.ctx); err != nil { // before anything new came in
		t.Fatal(err)
	}
	if p := f.pending(); len(p) != 0 {
		t.Fatal(p)
	}
	for range 3 {
		f.look(time.Minute, 120)
	}
	p := f.pending()
	if len(p) != 2 || p["DENSE FOG"].ID == first {
		t.Fatalf("%+v", p)
	}
	// No to it is an answer: that one is not asked again.
	if _, err := f.db.Decide(f.ctx, p["DENSE FOG"].ID, store.Decision{UserID: f.user, UserName: "op", Reason: "clear on the camera"}, f.now); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		f.look(time.Minute, 120)
	}
	if p := f.pending(); p["DENSE FOG"].ID != "" {
		t.Fatalf("%+v", p)
	}
}

// A level that a person sets while the reading is missing puts no hole on a
// sign: the line with the value stays away.
func TestWarningWithoutReading(t *testing.T) {
	f := newWarned(t, "warning_hole")
	f.look(0, 5000)
	f.automatic()
	f.now = f.now.Add(time.Hour)
	m := warning.Manual{Level: "warning", Until: f.now.Add(time.Hour), By: "op", SetAt: f.now}
	if err := f.db.SetWarningLevel(f.ctx, f.system, &m, f.now); err != nil {
		t.Fatal(err)
	}
	f.work()
	f.gets(f.first, "succeeded", "write SLOW DOWN")
	f.gets(f.second, "succeeded", "write DENSE FOG")
}

func TestWarningChangesAndEnds(t *testing.T) {
	f := newWarned(t, "warning_changes")
	f.look(0, 5000)
	f.automatic()
	f.look(time.Minute, 400)
	f.gets(f.first, "succeeded", "write FOG AHEAD")
	f.gets(f.second, "succeeded", "write FOG AHEAD")
	y, err := f.db.GetSystem(f.ctx, f.system)
	if err != nil {
		t.Fatal(err)
	}
	own, _ := f.db.WarnedSystem(f.ctx, f.system)
	w := *own.Design.Warning
	w.Responses = append([]warning.Response{}, w.Responses...)

	// Logic of its own: other words for one sign only.
	w.Responses[0].Text, w.Responses[0].Devices = "PATCHY FOG", []string{f.second}
	y.Spec.Warning = &w
	if err := y.Spec.Validate(own.Design); err != nil {
		t.Fatal(err)
	}
	if y, err = f.db.UpdateSystem(f.ctx, y); err != nil {
		t.Fatal(err)
	}
	f.look(time.Minute, 400)
	f.gets(f.first, "succeeded", "write not FOG AHEAD")
	f.gets(f.second, "succeeded", "write not FOG AHEAD", "write PATCHY FOG")

	// Only watching: nothing stays up and nothing goes out.
	y.Spec.WarningMode = model.WarningWatch
	if y, err = f.db.UpdateSystem(f.ctx, y); err != nil {
		t.Fatal(err)
	}
	f.look(time.Minute, 100)
	f.gets(f.second, "succeeded", "write not PATCHY FOG")
	if v := f.latest(f.system, warning.StreamLevel); v != 2.0 || len(f.pending()) != 0 {
		t.Fatal(v)
	}
	y.Spec.WarningMode = model.WarningOn
	if y, err = f.db.UpdateSystem(f.ctx, y); err != nil {
		t.Fatal(err)
	}
	f.look(time.Minute, 100)
	f.gets(f.second, "succeeded", "write DENSE FOG")

	// Off: it comes down and leaves nothing behind.
	y.Spec.WarningMode = model.WarningOff
	if _, err = f.db.UpdateSystem(f.ctx, y); err != nil {
		t.Fatal(err)
	}
	f.look(time.Minute, 100)
	f.gets(f.second, "succeeded", "write not DENSE FOG")
	if left, _ := f.db.ResponsesOf(f.ctx, f.system); len(left) != 0 {
		t.Fatal(left)
	}
	if left, _ := f.db.WarnedSystems(f.ctx, 0, 1); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestTryWarning(t *testing.T) {
	f := newWarned(t, "warning_try")
	for i := range 120 {
		v := 5000.0
		if i >= 60 && i < 90 {
			v = 300
		}
		f.write(f.station, "visibility", f.now.Add(time.Duration(i-120)*time.Minute), v)
	}
	y, err := f.db.WarnedSystem(f.ctx, f.system)
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.eng.TryWarning(f.ctx, y, y.Design.Warning, 2*time.Hour, map[string]any{"visibility": 150.0})
	if err != nil || r.Now.Level != 2 || len(r.Spans) != 3 || r.Spans[1].Name != "Advisory" || r.Spans[1].To.Sub(r.Spans[1].From) != 30*time.Minute {
		t.Fatalf("%+v %v", r, err)
	}
	if list, _ := f.db.ResponsesOf(f.ctx, f.system); len(list) != 0 {
		t.Fatal("trying it must change nothing")
	}
}
