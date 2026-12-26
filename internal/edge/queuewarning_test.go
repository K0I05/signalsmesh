package edge

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/ntcip"
)

// corridor is a simulated detector and sign with a queue warning between
// them, and a server that can't be reached.
type corridor struct {
	t     *testing.T
	dev   *ntcip.Server
	cfg   *Config
	agent *Agent
	epoch time.Time
	gone  atomic.Int64 // time passed since epoch
}

func newCorridor(t *testing.T, rule string) *corridor {
	c := &corridor{t: t, dev: &ntcip.Server{}, epoch: time.Now()}
	c.dev.AddSign(5)
	c.dev.SetClock(c.now)
	c.dev.AddZone(1, 20*time.Second)
	c.dev.AddZone(2, 20*time.Second)
	c.dev.SetOutput(1, 1, false)
	c.dev.SetOutput(2, 2, false)
	if err := c.dev.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.dev.Close)
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://127.0.0.1:1
dataDir: %q
ntcip:
  - {name: sign, kind: sign, address: "%[2]s", token: a, writable: true}
  - {name: loops, kind: detector, address: "%[2]s", token: b, every: 20s, outputs: [1, 2]}
queueWarnings:
  - name: km-41
    token: c
    detectors: [{name: loops, zones: [1, 2]}]
    signs: [{name: sign, slow: SLOW, stopped: STOPPED}]
    %[3]s
`, t.TempDir(), c.dev.Addr(), rule)))
	if err != nil {
		t.Fatal(err)
	}
	c.cfg = cfg
	c.start()
	t.Cleanup(func() { c.agent.Close() })
	return c
}

func (c *corridor) now() time.Time { return c.epoch.Add(time.Duration(c.gone.Load())) }

func (c *corridor) start() {
	a, err := New(c.cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		c.t.Fatal(err)
	}
	a.SetClock(c.now)
	c.agent = a
}

// pass lets 20 seconds go by, with a sample per zone (speed in km/h;
// negative for a zone that stopped reporting).
func (c *corridor) pass(speeds ...float64) {
	c.gone.Add(int64(20 * time.Second))
	for i, v := range speeds {
		if v >= 0 {
			occupancy := 12.0
			if v < 50 {
				occupancy = 55
			}
			c.dev.Sample(i+1, 8, occupancy, v)
		}
	}
	c.agent.Poll(c.agent.polls["loops"])
	c.tend()
}

func (c *corridor) tend() {
	for _, b := range c.agent.boards {
		c.agent.tend(b)
	}
}

func (c *corridor) expect(state, message string) {
	c.t.Helper()
	if got := c.agent.Status().Rules[0].State; got != state {
		c.t.Errorf("state %q, want %q", got, state)
	}
	if got, _ := c.dev.Showing(); got != message {
		c.t.Errorf("sign shows %q, want %q", got, message)
	}
}

func (c *corridor) pause(value string) error {
	return c.agent.rules[0].execute(command{Name: "write", Params: json.RawMessage(`{"stream": "paused", "value": ` + value + `}`)})
}

func TestQueueWarningWithoutServer(t *testing.T) {
	c := newCorridor(t, "")
	c.expect("unknown", "")
	for range 3 {
		c.pass(100, 100)
	}
	c.expect("clear", "")
	c.pass(100, 50) // one slow sample is not a queue yet
	c.expect("clear", "")
	c.pass(100, 50)
	c.expect("slow", "SLOW")
	c.pass(100, 10)
	c.expect("slow", "SLOW")
	c.pass(100, 10)
	c.expect("stopped", "STOPPED")
	// Well past the 10 minutes a warning lasts, it is still there.
	for range 60 {
		c.pass(100, 10)
	}
	c.expect("stopped", "STOPPED")
	c.pass(100, 75) // between slow and clear: still slow
	c.pass(100, 75)
	c.expect("stopped", "STOPPED")
	c.pass(100, 75)
	c.expect("slow", "SLOW")
	c.pass(100, 100)
	c.pass(100, 100)
	c.expect("slow", "SLOW")
	c.pass(100, 100)
	c.expect("clear", "")

	// All of it waits on disk for the server.
	lines, _, err := c.agent.rules[0].qs.q.Peek(1000)
	if err != nil {
		t.Fatal(err)
	}
	var states []string
	for _, l := range lines {
		var s struct {
			Values struct {
				State string `json:"queue_state"`
				Signs int    `json:"signs_showing"`
			}
		}
		if err := json.Unmarshal(l, &s); err != nil {
			t.Fatal(err)
		}
		if v := fmt.Sprint(s.Values.State, s.Values.Signs); len(states) == 0 || states[len(states)-1] != v {
			states = append(states, v)
		}
	}
	if got := strings.Join(states, " "); got != "unknown0 clear0 slow0 slow1 stopped1 slow1 clear1 clear0" {
		t.Errorf("reported %s", got)
	}
}

func TestQueueWarningEndsWithoutReadings(t *testing.T) {
	c := newCorridor(t, "")
	c.pass(100, 10)
	c.pass(100, 10)
	c.expect("stopped", "STOPPED")
	// Zone 2 goes silent; zone 1 alone must not clear the warning, nor
	// keep it up for good.
	for range 12 { // 4 minutes
		c.pass(100, -1)
	}
	c.expect("unknown", "STOPPED")
	for range 24 {
		c.pass(100, -1)
	}
	c.expect("unknown", "")
	if n := c.agent.Status().Rules[0].SignsShowing; n != 0 {
		t.Errorf("%d signs showing", n)
	}
	// Samples from before the gap do not count towards a new warning.
	c.pass(100, 100)
	c.pass(100, 100)
	c.pass(100, 100)
	c.expect("clear", "")
	c.pass(100, 10)
	for range 12 {
		c.pass(100, -1)
	}
	c.pass(100, 10)
	c.expect("unknown", "")
}

func TestQueueWarningLeavesOperatorsAlone(t *testing.T) {
	c := newCorridor(t, "")
	send := func(v string) {
		t.Helper()
		if err := c.agent.polls["sign"].src.Write("message", json.RawMessage(v)); err != nil {
			t.Fatal(err)
		}
	}
	// A person's message is up already.
	send(`"ROAD CLOSED"`)
	c.pass(100, 10)
	c.pass(100, 10)
	c.expect("stopped", "ROAD CLOSED")
	if st := c.agent.Status().Rules[0]; st.SignsShowing != 0 || !strings.Contains(st.SignError, "higher priority") {
		t.Errorf("status %+v", st)
	}
	// Once it is gone, the warning follows.
	send(`null`)
	c.pass(100, 10)
	c.expect("stopped", "STOPPED")
	// A person takes over the sign; the end of the queue does not blank it.
	send(`"ROAD CLOSED"`)
	for range 4 {
		c.pass(100, 10)
	}
	c.expect("stopped", "ROAD CLOSED")
	for range 5 {
		c.pass(100, 100)
	}
	c.expect("clear", "ROAD CLOSED")
}

func TestQueueWarningPause(t *testing.T) {
	c := newCorridor(t, "")
	c.pass(100, 10)
	c.pass(100, 10)
	c.expect("stopped", "STOPPED")
	for _, bad := range []string{`"x"`, `-1`, `100000`, `null`, `true`} {
		if c.pause(bad) == nil {
			t.Errorf("paused for %s", bad)
		}
	}
	if err := c.pause(`5`); err != nil {
		t.Fatal(err)
	}
	c.tend()
	c.expect("stopped", "")
	// A restart does not end the pause.
	c.agent.Close()
	c.start()
	for range 5 {
		c.pass(100, 10)
	}
	c.expect("stopped", "")
	if c.agent.Status().Rules[0].PausedUntil == nil {
		t.Error("not paused after a restart")
	}
	for range 11 {
		c.pass(100, 10)
	}
	c.expect("stopped", "STOPPED")
	if err := c.pause(`30`); err != nil {
		t.Fatal(err)
	}
	c.tend()
	c.expect("stopped", "")
	if err := c.pause(`false`); err != nil {
		t.Fatal(err)
	}
	c.tend()
	c.expect("stopped", "STOPPED")
}

func TestQueueWarningAfterRestart(t *testing.T) {
	c := newCorridor(t, "")
	c.pass(100, 10)
	c.pass(100, 10)
	c.expect("stopped", "STOPPED")
	c.agent.Close()
	c.start()
	c.pass(100, 100)
	c.expect("unknown", "STOPPED") // too early to tell
	c.pass(100, 100)
	c.pass(100, 100)
	c.expect("clear", "") // its own leftover warning is taken down
}

func TestQueueWarningWatchOnly(t *testing.T) {
	c := newCorridor(t, "watchOnly: true")
	c.pass(100, 10)
	c.pass(100, 10)
	c.expect("stopped", "")
}

func TestQueueWarningJudge(t *testing.T) {
	q := &QueueWarning{SlowBelow: 70, StoppedBelow: 25, ClearAbove: 80}
	type v = map[string]any
	for name, tc := range map[string]struct {
		now    level
		values v
		want   level
		ok     bool
	}{
		"flowing":                    {clear, v{"zone1.speed": 95.0, "zone1.volume": 9.0, "zone1.occupancy": 9.0}, clear, true},
		"slow":                       {clear, v{"zone1.speed": 50.0, "zone1.volume": 9.0, "zone1.occupancy": 25.0}, slow, true},
		"stopped":                    {clear, v{"zone1.speed": 9.0, "zone1.volume": 3.0, "zone1.occupancy": 60.0}, stopped, true},
		"in between, was clear":      {clear, v{"zone1.speed": 75.0, "zone1.occupancy": 15.0}, clear, true},
		"in between, was slow":       {slow, v{"zone1.speed": 75.0, "zone1.occupancy": 15.0}, slow, true},
		"a lone tractor":             {clear, v{"zone1.speed": 20.0, "zone1.volume": 1.0, "zone1.occupancy": 4.0}, clear, true},
		"standing on the detector":   {slow, v{"zone1.volume": 0.0, "zone1.occupancy": 100.0}, stopped, true},
		"empty road":                 {clear, v{"zone1.volume": 0.0, "zone1.occupancy": 0.0}, clear, true},
		"no speeds, dense":           {clear, v{"zone1.volume": 6.0, "zone1.occupancy": 35.0}, slow, true},
		"speed only":                 {clear, v{"zone1.speed": 9.0}, stopped, true},
		"no new sample":              {slow, v{"zone1.status": "ok"}, slow, false},
		"another zone":               {slow, v{"zone2.speed": 100.0}, slow, false},
		"broken":                     {slow, v{"zone1.status": "sensor_failure", "zone1.speed": 100.0, "zone1.occupancy": 0.0}, slow, false},
		"long presence, in a queue":  {stopped, v{"zone1.status": "max_presence"}, stopped, true},
		"long presence, out of none": {clear, v{"zone1.status": "max_presence", "zone1.occupancy": 100.0}, clear, false},
	} {
		if got, ok := q.judge(tc.now, 1, tc.values); ok != tc.ok || ok && got != tc.want {
			t.Errorf("%s: %v %v, want %v %v", name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCheckSigns(t *testing.T) {
	c := newCorridor(t, "")
	check := func() (out error) {
		CheckSigns(c.cfg, func(_, _ string, err error) { out = err })
		return
	}
	if err := check(); err != nil {
		t.Error(err)
	}
	c.cfg.QueueWarnings[0].Signs[0].Stopped = "THIS LINE IS FAR TOO LONG"
	if err := check(); err == nil || !strings.Contains(err.Error(), "THIS LINE") || !strings.Contains(err.Error(), "does not fit") {
		t.Errorf("a message that does not fit: %v", err)
	}
	c.expect("unknown", "")
}

func TestQueueWarningConfigErrors(t *testing.T) {
	for name, rule := range map[string]string{
		"valid":          `{name: q, token: q, detectors: [{name: d, zones: [1]}], signs: [{name: s}]}`,
		"no token":       `{name: q, detectors: [{name: d, zones: [1]}], signs: [{name: s}]}`,
		"shared token":   `{name: q, token: t1, detectors: [{name: d, zones: [1]}], signs: [{name: s}]}`,
		"no zones":       `{name: q, token: q, detectors: [{name: d}], signs: [{name: s}]}`,
		"unread zone":    `{name: q, token: q, detectors: [{name: d, zones: [3]}], signs: [{name: s}]}`,
		"not a detector": `{name: q, token: q, detectors: [{name: s, zones: [1]}], signs: [{name: s}]}`,
		"no signs":       `{name: q, token: q, detectors: [{name: d, zones: [1]}]}`,
		"read-only sign": `{name: q, token: q, detectors: [{name: d, zones: [1]}], signs: [{name: r}]}`,
		"sign twice":     `{name: q, token: q, detectors: [{name: d, zones: [1]}], signs: [{name: s}, {name: s}]}`,
		"speeds":         `{name: q, token: q, slowBelow: 20, stoppedBelow: 30, detectors: [{name: d, zones: [1]}], signs: [{name: s}]}`,
		"stale":          `{name: q, token: q, staleAfter: 30s, detectors: [{name: d, zones: [1]}], signs: [{name: s}]}`,
		"minutes":        `{name: q, token: q, minutes: 600, detectors: [{name: d, zones: [1]}], signs: [{name: s}]}`,
	} {
		_, err := ParseConfig([]byte(`
server: http://localhost
ntcip:
  - {name: s, kind: sign, address: h, token: t1, writable: true}
  - {name: r, kind: sign, address: h, token: t2}
  - {name: d, kind: detector, address: h, token: t3, zones: [1, 2]}
queueWarnings: [` + rule + `]`))
		if (err == nil) != (name == "valid") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
