package engine

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/K0I05/signalsmesh/internal/packs"
	"github.com/K0I05/signalsmesh/internal/store"
)

// The corridor pack has beacons flash for a warning, once someone agrees or
// lets it, and only where there are beacons.
func TestCorridorBeacons(t *testing.T) {
	f := &approvalFixture{fixture: newFixture(t, "engine_beacons")}
	bundle, err := packs.Bundle("highway-corridor")
	if err != nil {
		t.Fatal(err)
	}
	var b struct {
		Calculations, Automations []struct {
			Name string         `json:"name"`
			Spec map[string]any `json:"spec"`
		}
	}
	if err := yaml.Unmarshal(bundle, &b); err != nil {
		t.Fatal(err)
	}
	for _, c := range b.Calculations {
		if c.Name == "Beacons on the road" {
			raw, _ := json.Marshal(c.Spec)
			f.calc(c.Name, string(raw))
		}
	}
	for _, a := range b.Automations {
		if a.Name == "Flash the beacons" {
			raw, _ := json.Marshal(a.Spec)
			f.auto = f.fixture.auto(a.Name, string(raw))
		}
	}
	f.station = f.device("km 39", map[string]string{"kind": "road-weather", "corridor": "102"})
	report := func(id string, after time.Duration, values map[string]any) {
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
	hazard := func(after time.Duration, level float64) {
		t.Helper()
		report(f.station, after, map[string]any{"hazard_level": level})
	}
	hazard(0, 2)
	f.pending(0) // no beacons on this road

	f.sign = f.device("beacon", map[string]string{"kind": "beacon", "corridor": "102"})
	u, err := f.db.CreateUser(f.ctx, store.User{Email: "op@example.com", Name: "Op"})
	if err != nil {
		t.Fatal(err)
	}
	f.user = u.ID
	report(f.sign, time.Second, map[string]any{"wanted": false})
	hazard(time.Second, 2)
	a := f.pending(1)[0]
	if !strings.Contains(string(a.Params), `"reason": "road weather at km 39"`) || len(a.Targets) != 1 {
		t.Errorf("%s %+v", a.Params, a.Targets)
	}
	f.decide(a, true, "")
	live, err := f.db.Live(f.ctx, []string{f.ws}, f.now, 10)
	if err != nil || len(live) != 1 {
		t.Fatal(live, err)
	}
	const off = `{"value": {"on": false, "reason": "road weather at km 39"}, "stream": "beacon"}`
	if l := live[0]; string(l.Undo) != off || l.LastsUntil == nil || l.LastsUntil.Sub(f.now) != time.Hour {
		t.Errorf("%+v %s", l, l.Undo)
	}
	f.sent(1)
	// A warning that drops to an advisory keeps them on; none takes it back.
	hazard(time.Minute, 1)
	f.sent(1)
	hazard(time.Minute, 0)
	if list := f.sent(2); string(list[0].Params) != off {
		t.Errorf("%s", list[0].Params)
	}
	// Without asking, and again before the hour is over.
	if err := f.db.SetAutomatic(f.ctx, f.auto, []string{f.station}, true, "op@example.com", f.now); err != nil {
		t.Fatal(err)
	}
	report(f.sign, time.Second, map[string]any{"wanted": false})
	hazard(time.Second, 2)
	f.sent(3)
	report(f.sign, 54*time.Minute, map[string]any{"wanted": true})
	hazard(2*time.Minute, 2)
	f.sent(4)
	// An operator switches it off: it stays off for as long as they said.
	if live, err = f.db.Live(f.ctx, []string{f.ws}, f.now, 10); err != nil || len(live) != 1 {
		t.Fatal(live, err)
	}
	if _, err := f.db.End(f.ctx, live[0].ID, store.Override{User: "op@example.com", Until: f.now.Add(time.Hour)}, f.now); err != nil {
		t.Fatal(err)
	}
	f.sent(5)
	report(f.sign, time.Minute, map[string]any{"wanted": false})
	hazard(time.Minute, 2)
	f.sent(5)
	f.pending(0)
	f.noErrors(store.Automations)
	f.noErrors(store.Calculations)
}
