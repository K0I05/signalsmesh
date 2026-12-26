package engine

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

func TestDecodePlan(t *testing.T) {
	for _, c := range []struct{ spec, want string }{
		{`{}`, "at least one"},
		{`{"tasks":[" "]}`, "task 1"},
		{`{"tasks":["x"],"kinds":["Big Crash"]}`, "lower-case"},
		{`{"tasks":["x"],"from":"huge"}`, "minor, intermediate"},
		{`{"tasks":["x"],"extra":1}`, "extra"},
		{`{"contacts":[{"name":""}]}`, "contact 1"},
		{`{"contacts":[{"name":"Police","email":"nowhere"}]}`, "not an email"},
		{`{"actions":[{"title":"x","command":"write"}]}`, "which devices"},
		{`{"actions":[{"command":"write","to":{"label":"corridor"}}]}`, "title"},
		{`{"actions":[{"title":"x","command":"write","to":{"label":"corridor","kind":"asset"}}]}`, "devices"},
		{`{"actions":[{"title":"x","command":"ota_update","to":{"label":"corridor"}}]}`, "rollout"},
		{`{"actions":[{"title":"x","command":"write","to":{"label":"corridor"},"params":{"a":"{{secret}}"}}]}`, "unknown name"},
		{`{"actions":[{"title":"x","command":"write","to":{"label":"corridor"},"ttl":"1s"}]}`, "ttl"},
	} {
		if _, err := DecodePlan(json.RawMessage(c.spec)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q, got %v", c.spec, c.want, err)
		}
	}
	p, err := DecodePlan(json.RawMessage(`{"kinds":["crash"],"from":"intermediate","tasks":["Call the tow truck"]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		kind, severity string
		fits           bool
	}{{"crash", "minor", false}, {"crash", "intermediate", true}, {"crash", "major", true}, {"debris", "major", false}} {
		if p.Fits(store.Incident{Kind: c.kind, Severity: c.severity}) != c.fits {
			t.Errorf("%+v", c)
		}
	}
	if !(PlanSpec{}).Fits(store.Incident{Kind: "other", Severity: "minor"}) {
		t.Error("a plan for anything does not fit")
	}
}

type nearby struct {
	devices []model.Resource
	attrs   map[string][]store.Attribute
}

func (n nearby) Device(_ context.Context, id string) (*model.Resource, error) {
	i := slices.IndexFunc(n.devices, func(d model.Resource) bool { return d.ID == id })
	if i < 0 {
		return nil, nil
	}
	return &n.devices[i], nil
}

func (n nearby) Devices(_ context.Context, labels map[string]string) (out []model.Resource, err error) {
	for _, d := range n.devices {
		ok := true
		for k, v := range labels {
			ok = ok && d.Labels[k] == v
		}
		if ok {
			out = append(out, d)
		}
	}
	return out, nil
}

func (n nearby) Attributes(_ context.Context, d model.Resource) ([]store.Attribute, error) {
	return n.attrs[d.ID], nil
}

func TestPropose(t *testing.T) {
	near := nearby{devices: []model.Resource{
		{ID: "s1", Name: "Sign 1", Labels: map[string]string{"kind": "sign", "corridor": "102"}},
		{ID: "s2", Name: "Sign 2", Labels: map[string]string{"kind": "sign", "corridor": "102"}},
		{ID: "t1", Name: "Signal 1", Labels: map[string]string{"kind": "signal", "corridor": "102"}},
		{ID: "t2", Name: "Signal 2", Labels: map[string]string{"kind": "signal", "corridor": "102"}},
	}, attrs: map[string][]store.Attribute{"t1": {
		{Scope: store.ScopeServer, Key: "incident_pattern", Value: json.RawMessage(`7`)},
		{Scope: store.ScopeClient, Key: "incident_pattern", Value: json.RawMessage(`99`)}}}}
	p, err := DecodePlan(json.RawMessage(`{"actions":[
		{"title":"Warn","command":"write","to":{"label":"corridor","labels":{"kind":"sign"}},"params":{"stream":"message","value":{"text":"CRASH\n{{incident.lanes}}"}}},
		{"title":"Timing","command":"write","to":{"label":"corridor","labels":{"kind":"signal"}},"params":{"stream":"pattern","value":{"pattern":"{{attributes.incident_pattern}}"}}},
		{"title":"Look","command":"ptz","to":{"label":"camera"},"params":{}},
		{"title":"Look","command":"ptz","to":{"label":"corridor","labels":{"kind":"camera"}}},
		{"title":"One","command":"write","to":{"resourceId":"s2"},"params":{"text":"{{device.name}} #{{incident.number}}"}},
		{"title":"One","command":"write","to":{"resourceId":"gone"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	list, err := p.Propose(t.Context(), store.Incident{Number: 4, Lanes: "LEFT LANE CLOSED", Labels: map[string]string{"corridor": "102"}}, near)
	if err != nil || len(list) != 8 {
		t.Fatalf("%+v %v", list, err)
	}
	for i, want := range []struct{ device, params, problem string }{
		{"s1", `"text":"CRASH\nLEFT LANE CLOSED"`, ""},
		{"s2", `"text":"CRASH\nLEFT LANE CLOSED"`, ""},
		{"t1", `"pattern":7`, ""},
		{"t2", "", "attributes.incident_pattern is not set"},
		{"", "", "no label camera"},
		{"", "", "no device has the labels corridor=102, kind=camera"},
		{"s2", `Sign 2 #4`, ""},
		{"", "", "out of reach"},
	} {
		a, id := list[i], ""
		if a.Device != nil {
			id = a.Device.ID
		}
		if id != want.device || !strings.Contains(string(a.Params), want.params) || !strings.Contains(a.Problem, want.problem) || want.problem == "" && a.Problem != "" {
			t.Errorf("%d: want %+v, got %s %s %q", i, want, id, a.Params, a.Problem)
		}
	}
	// Without the lanes there is a gap in the message, so it is not sent.
	list, err = p.Propose(t.Context(), store.Incident{Labels: map[string]string{"corridor": "102"}}, near)
	if err != nil || !strings.Contains(list[0].Problem, "incident.lanes is not set") {
		t.Errorf("%+v %v", list[0], err)
	}
}

const crash = `{"stream":"message","value":{"text":"CRASH","priority":128}}`
const noCrash = `{"value": {"text": "", "priority": 128, "replaces": "CRASH"}, "stream": "message"}`

func (f *approvalFixture) incident(title string) store.Incident {
	f.t.Helper()
	i, err := f.db.CreateIncident(f.ctx, store.Incident{WorkspaceID: f.ws, Title: title, Kind: "crash", Severity: "minor", CreatedAt: f.now, StartedAt: f.now, CreatedBy: "op@example.com"})
	if err != nil {
		f.t.Fatal(err)
	}
	return i
}

func (f *approvalFixture) respond(i store.Incident, params string, devices ...string) {
	f.t.Helper()
	r := store.Response{User: "op@example.com", UserID: f.user}
	for _, d := range devices {
		r.Actions = append(r.Actions, store.IncidentAction{Title: "Warn", DeviceID: &d, DeviceName: "sign", Command: "write", Params: json.RawMessage(params), TTL: time.Minute})
	}
	if err := f.db.Respond(f.ctx, i.ID, r, f.now); err != nil {
		f.t.Fatal(err)
	}
}

// answer has a device carry out all that waits for it.
func (f *approvalFixture) answer(device string, ok bool) {
	f.t.Helper()
	list, err := f.db.TakeCommands(f.ctx, device, 0)
	for _, c := range list {
		if err == nil {
			_, err = f.db.FinishCommand(f.ctx, device, c.ID, ok, nil, map[bool]string{false: "no"}[ok])
		}
	}
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *approvalFixture) keepUp(d time.Duration) {
	f.t.Helper()
	f.now = f.now.Add(d)
	if err := f.db.KeepUp(f.ctx, f.now, Unattended); err != nil {
		f.t.Fatal(err)
	}
}

func (f *approvalFixture) actions(i store.Incident, want int) []store.IncidentAction {
	f.t.Helper()
	list, err := f.db.IncidentActions(f.ctx, i.ID)
	if err != nil || len(list) != want {
		f.t.Fatalf("actions: want %d, got %+v %v", want, list, err)
	}
	return list
}

func (f *approvalFixture) log(i store.Incident) string {
	f.t.Helper()
	list, err := f.db.IncidentLog(f.ctx, i.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range list {
		b.WriteString(e.By + ": " + e.Text + "\n")
	}
	return b.String()
}

// What an incident sent stays for as long as it is open, and goes with it.
func TestIncidentKeepsUp(t *testing.T) {
	f, far := newOverrides(t, "engine_incident_keep")
	i := f.incident("Crash")
	f.respond(i, crash, f.sign, far)
	a := f.actions(i, 2)[0]
	if a.LastsUntil == nil || a.LastsUntil.Sub(f.now) != time.Hour || string(a.Undo) != noCrash || a.Sent.Status != "queued" {
		t.Fatalf("%+v %s", a, a.Undo)
	}
	f.answer(f.sign, true)
	f.answer(far, true)
	f.keepUp(45 * time.Minute)
	f.newest(f.sign, 1, "CRASH")
	f.keepUp(6 * time.Minute) // 9 minutes before the end
	if c := f.newest(f.sign, 2, `"replaces": "CRASH"`); *c.CreatedBy != f.user || !strings.Contains(string(c.Params), `"text": "CRASH"`) {
		t.Errorf("%+v %s", c, c.Params)
	}
	f.keepUp(time.Minute) // not again while that is on its way
	f.newest(f.sign, 2, "CRASH")
	if a := f.actions(i, 2)[0]; a.Renewals != 1 || a.LastsUntil.Sub(f.now) != 59*time.Minute || a.EndedAt != nil {
		t.Errorf("%+v", a)
	}
	// A failed renewal is tried again.
	f.answer(f.sign, false)
	f.answer(far, true)
	f.keepUp(2 * time.Minute)
	f.newest(f.sign, 3, "CRASH")
	f.newest(far, 2, "CRASH")
	f.answer(f.sign, true)

	// Closing takes it all back.
	closed, ended, err := f.db.CloseIncident(f.ctx, i.ID, store.OutcomeResolved, "All clear", "op@example.com", f.user, f.now)
	if err != nil || len(ended) != 2 || closed.ClosedAt == nil || closed.Active != 0 {
		t.Fatalf("%+v %+v %v", closed, ended, err)
	}
	f.newest(f.sign, 4, noCrash)
	f.newest(far, 3, noCrash)
	f.keepUp(time.Hour)
	f.newest(f.sign, 4, noCrash)
	if log := f.log(i); !strings.Contains(log, "op@example.com: Closed. All clear") || strings.Count(log, "taken back on") != 2 {
		t.Error(log)
	}
	if _, err := f.db.EndActions(f.ctx, i.ID, nil, "x", f.user, "", f.now); !errors.Is(err, store.ErrNotFound) {
		t.Error("changed after closing:", err)
	}
	if again, err := f.db.ReopenIncident(f.ctx, i.ID, "op@example.com", f.now); err != nil || again.ClosedAt != nil || again.Active != 0 {
		t.Errorf("%+v %v", again, err)
	}
}

// An incident that everyone forgot does not hold signs for ever.
func TestIncidentForgotten(t *testing.T) {
	f, _ := newOverrides(t, "engine_incident_forgotten")
	i := f.incident("Crash")
	f.respond(i, crash, f.sign)
	f.answer(f.sign, true)
	for range 40 {
		f.keepUp(25 * time.Minute)
		f.answer(f.sign, true)
	}
	a := f.actions(i, 1)[0]
	if a.EndedAt == nil || a.EndReason != "its time was up" || a.EndedAt.Sub(a.CreatedAt) < Unattended || a.EndedAt.Sub(a.CreatedAt) > Unattended+2*time.Hour {
		t.Errorf("%+v", a)
	}
	if log := f.log(i); !strings.Contains(log, "\n: Warn: no longer on sign, its time was up") {
		t.Error(log)
	}
}

func TestIncidentActionsEnd(t *testing.T) {
	f, far := newOverrides(t, "engine_incident_end")
	first, second := f.incident("Crash"), f.incident("Debris")
	if first.Number != 1 || second.Number != 2 {
		t.Error(first.Number, second.Number)
	}
	// The second one takes the sign over, and says so in both logs.
	f.respond(first, crash, f.sign, far)
	f.answer(f.sign, true)
	f.respond(second, `{"stream":"message","value":{"text":"DEBRIS"}}`, f.sign)
	if a := f.actions(first, 2); a[0].EndedAt == nil || a[1].EndedAt != nil || !strings.Contains(a[0].EndReason, "incident 2") {
		t.Errorf("%+v", a)
	}
	if !strings.Contains(f.log(first), "replaced for incident 2") {
		t.Error(f.log(first))
	}
	f.answer(f.sign, true)
	if _, _, err := f.db.CloseIncident(f.ctx, first.ID, store.OutcomeResolved, "", "op@example.com", f.user, f.now); err != nil {
		t.Fatal(err)
	}
	f.newest(f.sign, 2, "DEBRIS") // closing the first leaves the second's alone
	// Someone writes to the sign from its own page: that stands.
	if _, err := f.db.CreateCommand(f.ctx, store.Command{ResourceID: f.sign, Name: "write", Params: json.RawMessage(`{"stream":"message","value":"HELLO"}`)}, time.Minute); err != nil {
		t.Fatal(err)
	}
	f.keepUp(55 * time.Minute)
	if a := f.actions(second, 1)[0]; a.EndedAt != nil {
		t.Errorf("ended before the sign took it: %+v", a)
	}
	f.answer(f.sign, true)
	f.keepUp(time.Second)
	if a := f.actions(second, 1)[0]; a.EndedAt == nil || !strings.Contains(a.EndReason, "something else") {
		t.Errorf("%+v", a)
	}
	f.newest(f.sign, 3, "HELLO")
	// One that is refused is over, and nothing is taken back.
	f.respond(second, `{"stream":"message","value":{"text":"DEBRIS"}}`, f.sign)
	f.answer(f.sign, false)
	f.keepUp(time.Second)
	if a := f.actions(second, 2)[1]; a.EndedAt == nil || a.EndReason != "the device refused it" {
		t.Errorf("%+v", a)
	}
	if ended, err := f.db.EndActions(f.ctx, second.ID, nil, "op", f.user, "", f.now); err != nil || len(ended) != 0 {
		t.Errorf("%+v %v", ended, err)
	}
	f.newest(f.sign, 4, "DEBRIS")
}

// Automations ask before they send anything to a device that an incident uses.
func TestIncidentHolds(t *testing.T) {
	f, far := newOverrides(t, "engine_incident_holds")
	f.automatic(true)
	i := f.incident("Crash")
	f.respond(i, crash, far)
	holds, err := f.db.Holds(f.ctx, []string{f.sign, far}, f.now)
	if err != nil || len(holds) != 1 || holds[far].Incident == nil || holds[far].Incident.Number != 1 || holds[far].Reason != "it is used for incident 1" {
		t.Fatalf("%+v %v", holds, err)
	}
	f.step(0, 1, -1)
	// The free sign gets it at once; it asks about the other.
	if a := f.pending(1)[0]; len(a.Targets) != 1 || a.Targets[0].ID != far {
		t.Errorf("%+v", a.Targets)
	}
	f.sent(1)
	f.newest(far, 1, "CRASH")
	// Done with it: what is still needed goes out by itself again.
	f.step(time.Minute, 0, 1)
	f.pending(0)
	if _, err := f.db.EndActions(f.ctx, i.ID, nil, "op@example.com", f.user, "", f.now); err != nil {
		t.Fatal(err)
	}
	f.newest(far, 2, noCrash)
	f.step(time.Hour, 1, -1)
	f.pending(0)
	f.newest(far, 3, "ICE")
	f.newest(f.sign, 3, "ICE")
	f.noErrors(store.Automations)
}

// A warning that an incident took a sign from is back after it, without
// waiting for the cooldown, if it is still needed.
func TestIncidentGivesBack(t *testing.T) {
	f, far := newOverrides(t, "engine_incident_back")
	f.automatic(true)
	f.step(0, 1, -1)
	f.answer(f.sign, true)
	f.answer(far, true)
	f.newest(f.sign, 1, "ICE")
	i := f.incident("Crash")
	f.now = f.now.Add(time.Minute)
	f.respond(i, crash, f.sign, far)
	f.answer(f.sign, true)
	f.answer(far, true)
	f.step(time.Minute, 1, -1)
	f.newest(f.sign, 2, "CRASH")
	if _, _, err := f.db.CloseIncident(f.ctx, i.ID, store.OutcomeResolved, "", "op@example.com", f.user, f.now); err != nil {
		t.Fatal(err)
	}
	f.newest(f.sign, 3, noCrash)
	f.step(time.Minute, 1, -1)
	f.newest(f.sign, 4, "ICE")
	f.newest(far, 4, "ICE")
	f.live(1)
	f.step(time.Minute, 1, -1) // once
	f.newest(f.sign, 4, "ICE")

	// Something else that the incident did there does not repeat the message.
	i = f.incident("Look")
	if err := f.db.Respond(f.ctx, i.ID, store.Response{User: "op@example.com", UserID: f.user, Actions: []store.IncidentAction{{Title: "Dim", DeviceID: &f.sign, DeviceName: "sign",
		Command: "write", Params: json.RawMessage(`{"stream":"brightness","value":5}`), Undo: json.RawMessage(`{"stream":"brightness","value":null}`), TTL: time.Minute}}}, f.now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.EndActions(f.ctx, i.ID, nil, "op@example.com", f.user, "", f.now); err != nil {
		t.Fatal(err)
	}
	f.step(time.Minute, 1, -1)
	f.newest(far, 4, "ICE")

	// Also when nobody closes the incident, and its message just ran out.
	i = f.incident("Forgotten")
	f.respond(i, strings.Replace(crash, `"text"`, `"minutes":5,"text"`, 1), f.sign)
	f.keepUp(6 * time.Minute)
	f.step(time.Minute, 1, -1)
	f.newest(f.sign, 8, "ICE")

	// But not when the ice is gone by then.
	i = f.incident("Debris")
	f.respond(i, crash, f.sign)
	f.step(time.Minute, 0, 2)
	if _, _, err := f.db.CloseIncident(f.ctx, i.ID, store.OutcomeResolved, "", "op@example.com", f.user, f.now); err != nil {
		t.Fatal(err)
	}
	f.newest(f.sign, 11, "")
	f.step(time.Minute, 0, 2)
	f.newest(f.sign, 11, "")
	f.live(0)
	f.noErrors(store.Automations)
}

func TestIncidentAllOrNothing(t *testing.T) {
	f, far := newOverrides(t, "engine_incident_all")
	i := f.incident("Crash")
	bad := "00000000-0000-0000-0000-000000000000"
	err := f.db.Respond(f.ctx, i.ID, store.Response{User: "op", UserID: f.user, Actions: []store.IncidentAction{
		{Title: "a", DeviceID: &far, Command: "write", Params: json.RawMessage(crash), TTL: time.Minute},
		{Title: "b", DeviceID: &bad, Command: "write", Params: json.RawMessage(crash), TTL: time.Minute}}}, f.now)
	if err == nil {
		t.Fatal("sent to a device that does not exist")
	}
	f.actions(i, 0)
	if list, err := f.db.Commands(f.ctx, far, 5); err != nil || len(list) != 0 {
		t.Errorf("%+v %v", list, err)
	}
}
