package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

// The message ends with the ice, and there are two signs.
const iceSigns = `{"source":{"labels":{"kind":"weather"}},"when":"icy > 0","mode":"every","cooldown":"55m","streams":["temp"],
	"steps":[{"type":"command","command":"write","ttl":"2m","params":{"stream":"message","value":{"text":"ICE\nSLOW","priority":90}},
		"to":{"label":"corridor","kind":"device","labels":{"kind":"sign"}},"approval":{},"end":{"when":"icy == 0"}},
		{"type":"set","name":"after","expr":"temp"}]}`

const blankIce = `{"value": {"text": "", "priority": 90, "replaces": "ICE\nSLOW"}, "stream": "message"}`

func newOverrides(t *testing.T, name string) (f *approvalFixture, far string) {
	f = newApprovals(t, name)
	if err := f.db.DeleteProcessor(f.ctx, store.Automations, f.auto); err != nil {
		t.Fatal(err)
	}
	f.auto = f.fixture.auto("ice", iceSigns)
	far = f.device("far", map[string]string{"kind": "sign", "corridor": "102"})
	return f, far
}

func (f *approvalFixture) automatic(on bool) {
	f.t.Helper()
	if err := f.db.SetAutomatic(f.ctx, f.auto, []string{f.station}, on, "op@example.com", f.now); err != nil {
		f.t.Fatal(err)
	}
}

func (f *approvalFixture) live(want int) []store.Approval {
	f.t.Helper()
	list, err := f.db.Live(f.ctx, []string{f.ws}, f.now, 10)
	if err != nil || len(list) != want {
		f.t.Fatalf("live: want %d, got %+v %v", want, list, err)
	}
	return list
}

// newest checks how many commands a device got and what the last one was.
func (f *approvalFixture) newest(device string, count int, params string) store.Command {
	f.t.Helper()
	list, err := f.db.Commands(f.ctx, device, 20)
	if err != nil || len(list) != count || !strings.Contains(string(list[0].Params), params) {
		f.t.Fatalf("commands: want %d, the last with %s, got %+v %v", count, params, list, err)
	}
	return list[0]
}

func (f *approvalFixture) takeDown(a store.Approval, d time.Duration) store.Approval {
	f.t.Helper()
	a, err := f.db.End(f.ctx, a.ID, store.Override{UserID: &f.user, User: "op@example.com", Reason: "plough is out", Until: f.now.Add(d)}, f.now)
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

func TestAutomatic(t *testing.T) {
	f, far := newOverrides(t, "engine_auto_send")
	// It asks until someone allows it to go ahead, also what waits by then.
	f.step(0, 1, -1)
	f.pending(1)
	f.sent(0)
	f.automatic(true)
	f.pending(0)
	f.step(time.Minute, 1, -2)
	a := f.live(1)[0]
	if a.Status != "sent" || a.DecidedByName != "" || len(a.Commands) != 2 || a.LastsUntil == nil || a.LastsUntil.Sub(f.now) != time.Hour || string(a.Undo) != blankIce {
		t.Errorf("%+v %s", a, a.Undo)
	}
	if c := f.newest(far, 1, "ICE"); c.CreatedBy != nil {
		t.Errorf("%+v", c)
	}
	if st, log := f.lastRun(); st != "done" || !strings.Contains(log, "sent without asking") || !strings.Contains(log, "after = -2") {
		t.Errorf("%s %s", st, log)
	}
	// Once per cooldown; the next one takes the place of the last.
	f.step(time.Minute, 1, -3)
	f.sent(1)
	f.step(55*time.Minute, 1, -3)
	f.sent(2)
	if b := f.live(1)[0]; b.ID == a.ID {
		t.Error("the first one is still live")
	}
	// The ice is gone: the message goes too, from both signs, once.
	f.step(time.Minute, 0, 2)
	f.live(0)
	f.newest(f.sign, 3, blankIce)
	f.newest(far, 3, blankIce)
	f.step(time.Minute, 0, 3)
	f.sent(3)
	// It is back at once with the ice, and asks again when told to.
	f.step(time.Minute, 1, -1)
	f.sent(4)
	f.automatic(false)
	f.step(56*time.Minute, 1, -1)
	f.pending(1)
	f.sent(4)
	f.noErrors(store.Automations)
}

func TestOverride(t *testing.T) {
	f, far := newOverrides(t, "engine_override")
	f.automatic(true)
	f.step(0, 1, -1)
	a := f.takeDown(f.live(1)[0], 2*time.Hour)
	if a.EndedBy != "op@example.com" || a.EndReason != "plough is out" || len(a.EndCommands) != 2 || a.Commands[0].Status != "cancelled" {
		t.Errorf("%+v", a)
	}
	if c := f.newest(f.sign, 2, blankIce); c.CreatedBy == nil || *c.CreatedBy != f.user {
		t.Errorf("%+v", c)
	}
	f.live(0)
	if _, err := f.db.End(f.ctx, a.ID, store.Override{User: "x"}, f.now); err == nil {
		t.Error("ended twice")
	}
	// No reading brings it back before the time is over, not even a new spell of ice.
	for range 3 {
		f.step(30*time.Minute, 1, -4)
	}
	f.step(time.Minute, 0, 1)
	f.step(time.Minute, 1, -4)
	f.pending(0)
	f.sent(2)
	if st, log := f.lastRun(); st != "done" || !strings.Contains(log, "op@example.com keeps automatic commands off") || strings.Contains(log, "after") {
		t.Errorf("%s %s", st, log)
	}
	f.step(29*time.Minute, 1, -5)
	f.sent(3)
	f.live(1)

	// A second automation asks about the sign on hold, and goes ahead with the other.
	f.takeDown(f.live(1)[0], time.Hour)
	if _, err := f.db.ReleaseHold(f.ctx, far, f.now); err != nil {
		t.Fatal(err)
	}
	f.step(time.Minute, 1, -5) // released: back on that one
	f.newest(far, 5, "ICE")
	f.sent(4)
	worse := f.fixture.auto("worse", strings.ReplaceAll(iceSigns, "ICE", "CLOSED"))
	if err := f.db.SetAutomatic(f.ctx, worse, []string{f.station}, true, "op@example.com", f.now); err != nil {
		t.Fatal(err)
	}
	f.step(time.Minute, 1, -6)
	f.newest(far, 6, "CLOSED")
	f.sent(4)
	p := f.pending(1)[0]
	if len(p.Targets) != 1 || p.Targets[0].ID != f.sign {
		t.Errorf("%+v", p.Targets)
	}
	// Approving it counts, hold or not.
	f.decide(p, true, "")
	f.newest(f.sign, 5, "CLOSED")
	// With the hold over, the first one goes up again within its cooldown.
	f.step(time.Hour, 1, -7)
	f.newest(f.sign, 7, "")
	f.noErrors(store.Automations)
}

func TestReplaceAndHold(t *testing.T) {
	f, _ := newOverrides(t, "engine_replace")
	// What a person approved can be overridden and ends just the same.
	f.step(0, 1, -1)
	f.decide(f.pending(1)[0], true, `{"stream":"message","value":{"text":"ICY","minutes":30}}`)
	f.runDue()
	a := f.live(1)[0]
	if string(a.Undo) != `{"value": {"text": "", "replaces": "ICY"}, "stream": "message"}` || a.LastsUntil.Sub(f.now) != 30*time.Minute {
		t.Errorf("%s %v", a.Undo, a.LastsUntil)
	}
	own := []byte(`{"stream":"message","value":"EXIT 12 CLOSED"}`)
	if _, err := f.db.End(f.ctx, a.ID, store.Override{Params: own, UserID: &f.user, User: "op@example.com", Until: f.now.Add(time.Hour)}, f.now); err != nil {
		t.Fatal(err)
	}
	f.newest(f.sign, 2, "EXIT 12")
	// Asking stops too, for as long as the hold lasts, and its release ends that.
	f.step(56*time.Minute, 1, -1)
	f.pending(0)
	if ok, err := f.db.ReleaseHold(f.ctx, f.sign, f.now); !ok || err != nil {
		t.Fatal(ok, err)
	}
	f.step(time.Minute, 1, -1)
	if p := f.pending(1)[0]; len(p.Targets) != 1 {
		t.Errorf("%+v", p.Targets)
	}
	// A plain command of an automation stays off a device on hold.
	h, err := f.db.HoldDevice(f.ctx, store.Hold{DeviceID: f.sign, Until: f.now.Add(time.Hour), SetBy: "op@example.com", SetAt: f.now})
	if err != nil || h.DeviceName != "sign" {
		t.Fatal(h, err)
	}
	f.auto = f.fixture.auto("plain", `{"source":{"labels":{"kind":"weather"}},"when":"icy > 0","steps":[{"type":"command","command":"write",
		"params":{"x":1},"to":{"resourceId":"`+f.sign+`","kind":"device"}}]}`)
	f.step(time.Minute, 1, -1)
	if st, log := f.lastRun(); st != "done" || !strings.Contains(log, "nothing sent: op@example.com keeps") {
		t.Errorf("%s %s", st, log)
	}
	f.sent(2)
	f.noErrors(store.Automations)
}

func TestEndSpec(t *testing.T) {
	head := `{"source":{"labels":{"k":"x"}},"when":"a","steps":[{"type":"command","command":"write","params":{"stream":"`
	for step, ok := range map[string]bool{
		`message"},"approval":{},"end":{"when":"a == 0"}}`:                  true,
		`pattern"},"approval":{},"end":{"params":{"stream":"pattern"}}}`:    true,
		`message"},"end":{"when":"a == 0"}}`:                                false, // no approval
		`message"},"approval":{},"end":{}}`:                                 false,
		`message"},"approval":{},"end":{"when":"a +"}}`:                     false,
		`message"},"approval":{},"end":{"when":"ts > 5"}}`:                  false, // nothing would start it
		`pattern"},"approval":{},"end":{"when":"a == 0"}}`:                  false, // no way back
		`message"},"approval":{},"end":{"when":"a == 0","params":"{{b +"}}`: false,
	} {
		if _, err := CompileAutomation([]byte(head + step + `]}`)); (err == nil) != ok {
			t.Errorf("%s: %v", step, err)
		}
	}
}
