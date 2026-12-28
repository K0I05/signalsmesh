package engine

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func (f *approvalFixture) tag(device string) store.Tag {
	f.t.Helper()
	t, _, err := f.db.AddTag(f.ctx, store.Tag{DeviceID: device, Kind: store.TagStop, Note: "Being repaired", SetBy: "op@example.com", SetAt: f.now})
	if err != nil {
		f.t.Fatal(err)
	}
	return t
}

// Automatic commands leave out a tagged sign, and taking down what the other
// one shows must not stop the engine.
func TestTaggedSign(t *testing.T) {
	f, far := newOverrides(t, "engine_tagged")
	f.automatic(true)
	tag := f.tag(far)
	f.step(time.Minute, 1, -5)
	a := f.live(1)[0]
	if len(a.Targets) != 1 || a.Targets[0].ID != f.sign {
		t.Errorf("%+v", a.Targets)
	}
	if list, _ := f.db.Commands(f.ctx, far, 5); len(list) != 0 {
		t.Errorf("sent to a tagged sign: %+v", list)
	}
	near := f.tag(f.sign)
	f.step(time.Minute, 0, 5) // the end is due, but the sign takes nothing
	f.live(1)
	if err := f.db.RemoveTag(f.ctx, near, "", "op@example.com", f.now); err != nil {
		t.Fatal(err)
	}
	if err := f.db.RemoveTag(f.ctx, tag, "", "op@example.com", f.now); err != nil {
		t.Fatal(err)
	}
	f.step(time.Minute, 0, 5)
	f.live(0)
	if list, _ := f.db.Commands(f.ctx, far, 5); len(list) != 0 {
		t.Errorf("removing a tag sent something: %+v", list)
	}
}

// A sign tagged while a message waits for a yes is left out.
func TestTaggedBeforeApproval(t *testing.T) {
	f, far := newOverrides(t, "engine_tagged_later")
	f.step(time.Minute, 1, -5)
	a := f.pending(1)[0]
	f.tag(far)
	f.decide(a, true, "")
	if a = f.live(1)[0]; len(a.Targets) != 1 || a.Targets[0].ID != f.sign {
		t.Errorf("%+v", a.Targets)
	}
}

func TestIncidentWithTag(t *testing.T) {
	f, far := newOverrides(t, "engine_tagged_incident")
	i := f.incident("Crash")
	f.respond(i, crash, f.sign, far)
	f.answer(f.sign, true)
	f.answer(far, true)
	f.tag(far)
	f.keepUp(51 * time.Minute) // renewing must not fail for the other sign
	if !strings.Contains(string(f.newest(f.sign, 2, "CRASH").Params), "CRASH") {
		t.Error("not renewed")
	}
}

type heard []string

func (h *heard) Notify(_ context.Context, _ AlarmNotify, ev Event) error {
	*h = append(*h, ev.Kind)
	return nil
}

func TestShelvedAlarmIsQuiet(t *testing.T) {
	f := newFixture(t, "engine_shelved")
	id := f.device("freezer", map[string]string{"kind": "freezer"})
	rule, err := f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: "Warm", Enabled: true,
		Spec: []byte(`{"source":{"labels":{"kind":"freezer"},"stream":"temp"},"condition":{"op":"gt","value":-15},"severity":"major","notify":{"webhook":"https://example.com/x"}}`)})
	if err != nil {
		t.Fatal(err)
	}
	var told heard
	f.eng.Notify = &told
	step := func(v float64) {
		t.Helper()
		f.now = f.now.Add(time.Minute)
		f.write(id, "temp", f.now, v)
		if err := f.eng.EndShelves(f.ctx); err != nil {
			t.Fatal(err)
		}
		if err := f.eng.RunAlarms(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	want := func(kinds string) {
		t.Helper()
		if got := strings.Join(told, " "); got != kinds {
			t.Fatalf("told %q, want %q", got, kinds)
		}
	}
	step(-5)
	want("raised")
	open, _ := f.db.OpenAlarms(f.ctx, rule.ID)
	if _, err := f.db.ShelveAlarm(f.ctx, open[id], f.now.Add(5*time.Minute), "Known", "op@example.com", f.now); err != nil {
		t.Fatal(err)
	}
	step(-20) // people were told that this one came up, so they hear that it is over
	want("raised cleared")
	step(-5) // a new one, during the shelf
	step(-5)
	want("raised cleared")
	step(-5)
	step(-5)
	step(-5) // the time is up
	want("raised cleared raised")
	step(-5)
	want("raised cleared raised")
}

// An alarm that comes just when its shelf ends is told to people once, also
// when several servers look.
func TestShelfEndsAsAnAlarmComes(t *testing.T) {
	f := newFixture(t, "engine_shelf_end")
	id := f.device("freezer", nil)
	rule, err := f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: "Warm", Enabled: true,
		Spec: []byte(`{"source":{"labels":{"kind":"freezer"},"stream":"temp"},"condition":{"op":"gt","value":-15},"severity":"major","notify":{"webhook":"https://example.com/x"}}`)})
	if err != nil {
		t.Fatal(err)
	}
	first, err := f.db.RaiseAlarm(f.ctx, rule, id, "major", f.now, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ShelveAlarm(f.ctx, first, f.now.Add(time.Minute), "Known", "op@example.com", f.now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ClearAlarm(f.ctx, first.ID, f.now); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(2 * time.Minute)
	err = f.db.InTx(f.ctx, func(tx *store.Store) error {
		a, err := tx.RaiseAlarm(f.ctx, rule, id, "major", f.now, nil, false)
		if err != nil {
			return err
		}
		if hushed, err := tx.Hushed(f.ctx, a); err != nil || !hushed {
			t.Errorf("hushed %v, %v", hushed, err)
		}
		return f.eng.EndShelves(f.ctx) // of another server, which can't see the alarm yet
	})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := f.eng.EndShelves(f.ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	ns, err := f.db.TakeNotices(f.ctx, f.now, time.Minute, 10)
	if err != nil || len(ns) != 1 {
		t.Errorf("%d notices, %v; want 1", len(ns), err)
	}
}
