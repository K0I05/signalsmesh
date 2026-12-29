package edge

import (
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/dnp3/dnp3test"
)

const dnp3YAML = `
server: http://x
dataDir: DIR
dnp3:
  - name: station-4
    address: ADDR
    outstation: 10
    token: t
    points:
      - {stream: level, point: "ai:0", scale: 0.1, total: {stream: sum, per: h}}
      - {stream: door, point: "binary-input:8"}
      - {stream: setpoint, point: "ao:0", writable: true, max: 80, type: int16, scale: 0.1}
      - {stream: pump, point: "bo:0", writable: true}
      - {stream: breaker, point: "bo:1", writable: true, control: trip-close, pulse: 250ms}
      - {stream: reset, point: "bo:3", writable: true, control: pulse}
`

func dnp3Agent(t *testing.T) (*dnp3test.Outstation, *Agent, *pollState) {
	s := dnp3test.New(t)
	cfg, err := ParseConfig([]byte(strings.NewReplacer("ADDR", s.Addr, "DIR", t.TempDir()).Replace(dnp3YAML)))
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ps := a.polls["station-4"]
	t.Cleanup(ps.src.Close)
	return s, a, ps
}

func buffered(t *testing.T, a *Agent) []string {
	qs, err := a.queue("t", "station-4")
	if err != nil {
		t.Fatal(err)
	}
	lines, _, err := qs.q.Peek(100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range lines {
		out = append(out, string(l))
	}
	return out
}

func TestDNP3Poll(t *testing.T) {
	s, a, ps := dnp3Agent(t)
	now := time.Date(2026, 12, 29, 3, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	// The door, at a time that is right and one in the future; the level,
	// without a time; and a point that nobody asked for.
	s.On("01 3c0206 3c0306 3c0406", "confirm 00 00 02 02 28 0300 0800 81 80f9fe679d01 0800 01 000000000002 0900 81 80f9fe679d01 2002 28 0100 0000 01 f401", "00 00")
	s.On("01 3c0106", "00 00 1e 02 00 00 00 01 f401 01 02 00 08 08 00")
	a.Poll(ps)
	got := buffered(t, a)
	if len(got) != 4 || !strings.Contains(got[0], `"door":true`) || strings.Contains(got[0], "03:00:00") || !strings.Contains(got[1], `"door":false`) ||
		!strings.Contains(got[2], `"level":50`) || !strings.Contains(got[3], `"level":50`) || strings.Contains(got[3], "door") {
		t.Errorf("buffered:\n%s", strings.Join(got, "\n"))
	}
	if !strings.Contains(ps.lastErr, "door (binary-input:8): the RTU says that it is offline") || !strings.Contains(ps.lastErr, "pump (bo:0): the RTU has no such point") {
		t.Errorf("errors: %s", ps.lastErr)
	}
}

func TestDNP3Write(t *testing.T) {
	s, _, ps := dnp3Agent(t)
	expect := func(objects string) {
		s.On("03"+objects, "00 00"+objects)
		s.On("04"+objects, "00 00"+objects)
	}
	for _, w := range []struct{ stream, value, objects string }{
		{"setpoint", "12.5", "2902 28 0100 0000 7d00 00"},
		{"pump", "true", "0c01 28 0100 0000 03 01 00000000 00000000 00"},
		{"pump", "false", "0c01 28 0100 0000 04 01 00000000 00000000 00"},
		{"breaker", "true", "0c01 28 0100 0100 41 01 fa000000 00000000 00"},
		{"breaker", "false", "0c01 28 0100 0100 81 01 fa000000 00000000 00"},
		{"reset", "true", "0c01 28 0100 0300 01 01 e8030000 00000000 00"},
	} {
		expect(w.objects)
		if err := ps.src.Write(w.stream, json.RawMessage(w.value)); err != nil {
			t.Errorf("%s = %s: %v", w.stream, w.value, err)
		}
	}
	s.Asked()
	for _, w := range [][2]string{{"setpoint", "80.1"}, {"setpoint", "true"}, {"setpoint", "null"}, {"pump", "1"}, {"pump", "null"}, {"reset", "false"}, {"level", "1"}, {"door", "true"}} {
		if ps.src.Write(w[0], json.RawMessage(w[1])) == nil {
			t.Errorf("wrote %s to %s", w[1], w[0])
		}
	}
	if asked := s.Asked(); len(asked) != 0 {
		t.Errorf("a refused value reached the RTU: %v", asked)
	}
}

func TestDNP3Config(t *testing.T) {
	head := "server: http://x\ndnp3:\n  - {name: a, address: h, token: t, "
	cfg, err := ParseConfig([]byte(head + `outstation: 0, points: [{stream: x, point: "ai:0"}]}`))
	if err != nil || cfg.DNP3[0].Address != "h:20000" || *cfg.DNP3[0].Master != 1 {
		t.Errorf("%v", err)
	}
	for why, rest := range map[string]string{
		"outstation is required": `points: [{stream: x, point: "ai:0"}]}`,
		"two different numbers":  `outstation: 1, points: [{stream: x, point: "ai:0"}]}`,
		"no points":              `outstation: 10}`,
		"unknown point":          `outstation: 10, points: [{stream: x, point: "ai"}]}`,
		"can be writable":        `outstation: 10, points: [{stream: x, point: "ai:0", writable: true}]}`,
		"control must be":        `outstation: 10, points: [{stream: x, point: "bo:0", writable: true, control: toggle}]}`,
		"control and pulse are":  `outstation: 10, points: [{stream: x, point: "bo:0", pulse: 1s}]}`,
		"are for numbers":        `outstation: 10, points: [{stream: x, point: "bi:0", scale: 2}]}`,
		"type must be":           `outstation: 10, points: [{stream: x, point: "ao:0", writable: true, type: real}]}`,
	} {
		if _, err := ParseConfig([]byte(head + rest)); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("want %q, got %v", why, err)
		}
	}
}
