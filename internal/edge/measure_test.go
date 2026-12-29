package edge

import (
	"encoding/json"
	"log/slog"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/modbus"
)

func TestSignal(t *testing.T) {
	for _, x := range []struct {
		signal string
		raw    float64
		value  float64
		fault  any // nil where there is no such stream
	}{
		{`{"range":[0,10]}`, 12, 5, 0.0},
		{`{"range":[0,10]}`, 3.8, -0.125, 0.0}, // below the range, but no fault
		{`{"range":[0,10]}`, 3.6, math.NaN(), 1.0},
		{`{"range":[0,10]}`, 21, math.NaN(), 2.0},
		{`{"raw":[0,27648],"range":[-20,80]}`, 13824, 30, 0.0},
		{`{"raw":[0,27648],"range":[-20,80]}`, -4864, math.NaN(), 1.0}, // the wire is off
		{`{"raw":[0,27648],"range":[0,100],"root":true}`, 6912, 50, 0.0},
		{`{"raw":[0,27648],"range":[0,100],"root":true}`, -100, 0, 0.0},
		{`{"range":[100,0]}`, 8, 75, 0.0}, // more signal, less value
		{`{"range":[0,10],"faultBelow":3.75}`, 3.7, math.NaN(), 1.0},
		{`{"type":"1-5V","range":[0,10]}`, 0.9, math.NaN(), 1.0},
		{`{"type":"0-10V","raw":[0,1000],"range":[0,50]}`, 0, 0, nil},
		{`{"type":"0-20mA","range":[0,50],"faultAbove":21}`, 22, math.NaN(), 2.0},
	} {
		var s Signal
		if err := json.Unmarshal([]byte(x.signal), &s); err != nil {
			t.Fatal(err)
		}
		m := Measure{Signal: &s}
		if err := m.check("v", map[string]bool{"v": true}, false, false); err != nil {
			t.Fatalf("%s: %v", x.signal, err)
		}
		got := map[string]any{}
		m.put(got, "v", x.raw, 1, 0)
		v, ok := got["v"].(float64)
		if ok == math.IsNaN(x.value) || ok && math.Abs(v-x.value) > 1e-9 || got["v.fault"] != x.fault {
			t.Errorf("%s at %v: %v", x.signal, x.raw, got)
		}
	}
}

func TestMeasureChecks(t *testing.T) {
	const point = "server: http://x\nmodbus:\n  - {name: m, address: h, token: t, points: [{stream: v, table: input, address: 1%s}, {stream: w, table: input, address: 2}]}\n"
	for text, ok := range map[string]bool{
		", signal: {range: [0, 10]}": true, ", cutoff: 0.5, lookup: [[0, 0], [1, 5]], total: {stream: sum, per: h}": true,
		", signal: {range: [0, 10]}, scale: 2": false, ", signal: {raw: [0, 100]}": false, ", signal: {range: [5, 5]}": false,
		", signal: {type: 4-20, range: [0, 1]}": false, ", signal: {range: [0, 1], faultBelow: 5}": false, ", lookup: [[0, 0]]": false,
		", lookup: [[1, 0], [0, 1]]": false, ", total: {stream: w, per: h}": false, ", total: {stream: sum, per: day}": false, ", total: {stream: sum}": false,
		", cutoff: -1": false,
	} {
		if _, err := ParseConfig([]byte(strings.Replace(point, "%s", text, 1))); (err == nil) != ok {
			t.Errorf("%s: %v", text, err)
		}
	}
	const opc = "server: http://x\nopcua:\n  - {name: o, endpoint: 'opc.tcp://h', token: t, subscribe: true, points: [{stream: v, node: 'ns=2;s=a', total: {stream: sum, per: h}}]}\n"
	if _, err := ParseConfig([]byte(opc)); err == nil {
		t.Error("accepted a total of a subscription")
	}
}

// A tank whose level comes as a count and leaves as a volume, and a flow
// that is added up, also over a restart but not over a gap.
func TestTankAndTotal(t *testing.T) {
	var s modbus.Server
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	set := func(level, flow uint16) { s.Update(func(s *modbus.Server) { s.Input[0], s.Input[1] = level, flow }) }
	cfg, err := ParseConfig([]byte("server: http://127.0.0.1:1\ndataDir: " + t.TempDir() + "\nmodbus:\n  - name: tank\n    address: " + s.Addr() + "\n    token: t\n    points:\n" +
		"      - {stream: volume, table: input, address: 0, signal: {raw: [0, 1000], range: [0, 4]}, table: [[0, 0], [1, 2], [3, 14], [4, 16]]}\n"))
	if err == nil {
		t.Fatal("table is the kind of register for Modbus, so this must not parse")
	}
	yaml := "server: http://127.0.0.1:1\ndataDir: " + t.TempDir() + "\nmodbus:\n  - name: tank\n    address: " + s.Addr() + "\n    token: t\n    points:\n" +
		"      - {stream: volume, table: input, address: 0, signal: {raw: [0, 1000], range: [0, 4]}, lookup: [[0, 0], [1, 2], [3, 14], [4, 16]]}\n" +
		"      - {stream: flow, table: input, address: 1, cutoff: 3, total: {stream: flow_total, per: h}}\n"
	if cfg, err = ParseConfig([]byte(yaml)); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	open := func() *Agent {
		a, err := New(cfg, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		a.SetClock(func() time.Time { return now })
		return a
	}
	last := func(a *Agent) map[string]any {
		t.Helper()
		a.PollAll()
		lines, m, err := a.queues["t"].q.Peek(100)
		if err != nil || len(lines) == 0 {
			t.Fatal(err)
		}
		a.queues["t"].q.Ack(m)
		var r struct{ Values map[string]any }
		if err := json.Unmarshal(lines[len(lines)-1], &r); err != nil {
			t.Fatal(err)
		}
		return r.Values
	}
	total := func(a *Agent, want float64) {
		t.Helper()
		if got, _ := last(a)["flow_total"].(float64); math.Abs(got-want) > 1e-9 {
			t.Errorf("total %v, want %v", got, want)
		}
	}
	a := open()
	set(500, 360)
	if v := last(a); v["volume"] != 8.0 || v["volume.fault"] != 0.0 || v["flow"] != 360.0 || v["flow_total"] != 0.0 {
		t.Errorf("read %v", v)
	}
	now = now.Add(10 * time.Second)
	total(a, 1) // 360 an hour for 10 s
	set(500, 720)
	now = now.Add(10 * time.Second)
	total(a, 2.5) // rising from 360 to 720
	a.Close()
	a = open()
	now = now.Add(10 * time.Second)
	total(a, 4.5)
	now = now.Add(time.Hour) // nobody knows
	total(a, 4.5)
	set(500, 2) // less than the cutoff
	now = now.Add(10 * time.Second)
	total(a, 5.5)
	now = now.Add(10 * time.Second)
	total(a, 5.5)
	set(65535, 0)
	if v := last(a); v["volume"] != nil || v["volume.fault"] != 2.0 {
		t.Errorf("a broken sensor gives %v", v)
	}
	a.Close()
}
