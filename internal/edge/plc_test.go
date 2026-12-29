package edge

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/K0I05/signalsmesh/internal/modbus"
	"github.com/K0I05/signalsmesh/internal/plc/plctest"
)

const plcYAML = `
server: http://x
plc:
  - name: tank-1
    kind: s7
    address: ADDR
    token: t
    points:
      - {stream: level, address: DB5.DBD0, type: real, scale: 100}
      - {stream: setpoint, address: DB5.DBW4, type: int, scale: 0.1, writable: true, min: 5, max: 80}
      - {stream: pump, address: M0.3, writable: true}
      - {stream: gone, address: DB6.DBW0}
`

func TestPLCSource(t *testing.T) {
	p := plctest.S7(t, 240)
	db := plctest.Area{Code: 0x84, DB: 5}
	p.Set(db, []byte{0x3F, 0, 0, 0, 1, 0xF4})
	p.Set(plctest.Area{Code: 0x83}, []byte{8})
	cfg, err := ParseConfig([]byte(strings.Replace(plcYAML, "ADDR", p.Addr, 1)))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)[0]
	defer src.Close()
	values, errs := src.Read()
	if values["level"] != 50.0 || values["setpoint"] != 50.0 || values["pump"] != true || len(values) != 3 {
		t.Errorf("values: %v", values)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "gone (DB6.DBW0)") {
		t.Errorf("errors: %v", errs)
	}
	if err := src.Write("setpoint", json.RawMessage("62.5")); err != nil {
		t.Fatal(err)
	}
	if got := p.Get(db, 4, 2); got[0] != 2 || got[1] != 0x71 { // 625
		t.Errorf("setpoint is % x", got)
	}
	for stream, v := range map[string]string{"setpoint": "80.1", "level": "1", "nothing": "1", "pump": "1"} {
		if src.Write(stream, json.RawMessage(v)) == nil {
			t.Errorf("wrote %s to %s", v, stream)
		}
	}
	if src.Write("setpoint", json.RawMessage("4.9")) == nil || src.Write("setpoint", json.RawMessage("true")) == nil {
		t.Error("wrote what is not allowed")
	}
	if got := p.Get(db, 4, 2); got[0] != 2 || got[1] != 0x71 {
		t.Errorf("a refused value reached the PLC: % x", got)
	}
}

func TestPLCConfig(t *testing.T) {
	good := strings.Replace(plcYAML, "ADDR", "10.0.0.5", 1)
	cfg, err := ParseConfig([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if d := cfg.PLC[0]; d.Address != "10.0.0.5:102" || d.options.Slot != 1 || d.options.Rack != 0 {
		t.Errorf("defaults: %+v", d)
	}
	for _, x := range [][2]string{
		{"kind: s7", "kind: plc5"}, {"kind: s7", "kind: melsec"}, // which has no usual port
		{"token: t", "token: t\n    slot: 32"}, {"token: t", "token: t\n    rack: 8"}, {"kind: s7", "kind: omron-fins\n    slot: 1"},
		{"DB5.DBD0", "DB5"}, {"type: real", "type: int"}, {"min: 5", "min: 90"}, {"writable: true, min", "min"},
		{"M0.3, writable: true", "M0.3, writable: true, min: 0"}, {"M0.3", "I0.3"}, {"stream: gone", "stream: pump"},
	} {
		if _, err := ParseConfig([]byte(strings.Replace(good, x[0], x[1], 1))); err == nil {
			t.Errorf("accepted %q", x[1])
		}
	}
}

// The other sources keep to the limits as well, and a register without a
// number costs only its own point.
func TestModbusLimits(t *testing.T) {
	var s modbus.Server
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Update(func(s *modbus.Server) { s.Input[0], s.Input[1], s.Input[2] = 0x7FC0, 0, 7 }) // not a number
	cfg, err := ParseConfig([]byte("server: http://x\nmodbus:\n  - name: m\n    address: " + s.Addr() + "\n    token: t\n    points:\n" +
		"      - {stream: broken, table: input, address: 0, type: float32}\n      - {stream: fine, table: input, address: 2}\n" +
		"      - {stream: setpoint, table: holding, address: 1, scale: 0.1, writable: true, min: 10, max: 30}\n"))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)[0]
	defer src.Close()
	values, errs := src.Read()
	if _, ok := values["broken"]; ok || values["fine"] != 7.0 || len(errs) != 1 {
		t.Errorf("read %v, %v", values, errs)
	}
	if src.Write("setpoint", json.RawMessage("30.5")) == nil || src.Write("setpoint", json.RawMessage("9")) == nil {
		t.Error("wrote beyond the limits")
	}
	if err := src.Write("setpoint", json.RawMessage("25")); err != nil {
		t.Error(err)
	}
	s.Update(func(s *modbus.Server) {
		if s.Holding[1] != 250 {
			t.Errorf("setpoint is %d", s.Holding[1])
		}
	})
}
