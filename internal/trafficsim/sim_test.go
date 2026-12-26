package trafficsim

import (
	"bytes"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

// ask is a request the way it comes in, without a network.
func ask(t *testing.T, d *device, op gosnmp.PDUType, vars ...gosnmp.SnmpPDU) *gosnmp.SnmpPacket {
	t.Helper()
	req := &gosnmp.SnmpPacket{Version: gosnmp.Version1, Community: "public", PDUType: op, RequestID: 1, Variables: vars}
	b, err := req.MarshalMsg()
	if err != nil {
		t.Fatal(err)
	}
	out, _ := d.receive(b, "test")
	if out == nil {
		t.Fatalf("no answer: %+v", d.log[len(d.log)-1])
	}
	res, err := decode(out)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

type stopped struct{ t time.Time }

func (s *stopped) now() time.Time { return s.t }

func still(d *device) *stopped {
	s := &stopped{time.Now()}
	d.SetClock(s.now)
	return s
}

func all(t *testing.T) map[string]*device {
	t.Helper()
	out := map[string]*device{}
	for _, v := range []int{1, 2} {
		d, err := NewDetector(Config{Version: v, Seed: 1})
		if err != nil {
			t.Fatal(err)
		}
		r, err := NewRamp(Config{Version: v, Seed: 1})
		if err != nil {
			t.Fatal(err)
		}
		out[map[int]string{1: "detector 1", 2: "detector 2"}[v]] = &d.device
		out[map[int]string{1: "ramp 1", 2: "ramp 2"}[v]] = &r.device
	}
	s, err := NewStation(Config{Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	out["station"] = &s.device
	return out
}

// Every object must come up in a walk, in order, with a value of the type
// and size that its standard gives it.
func TestWalk(t *testing.T) {
	for name, d := range all(t) {
		t.Run(name, func(t *testing.T) {
			still(d)
			seen := map[string]bool{}
			at := ".1.3"
			for {
				res := ask(t, d, gosnmp.GetNextRequest, gosnmp.SnmpPDU{Name: at, Type: gosnmp.Null})
				if res.Error == gosnmp.NoSuchName {
					break
				}
				v := res.Variables[0]
				if res.Error != gosnmp.NoError || v.Name == at {
					t.Fatalf("after %s: %v %+v", at, res.Error, v)
				}
				at = v.Name
				o := d.object(parseOID(v.Name))
				seen[o.col.name] = true
				x, ok := value(o.kind, v)
				if o.kind != gosnmp.TimeTicks && (!ok || !o.col.accepts(x)) && o.name() != "sensorSystemReset.0" {
					t.Errorf("%s is %v, which its type does not allow", o.name(), v.Value)
				}
			}
			for _, c := range d.order {
				if !seen[c.name] && (c.index == "-" || len(d.rows(c.index)) > 0) {
					t.Errorf("%s is missing", c.name)
				}
			}
		})
	}
}

func oid(d *device, name string, at ...uint32) string {
	if len(at) == 0 {
		at = []uint32{0}
	}
	return formatOID(append(d.col(name).oid[:len(d.col(name).oid):len(d.col(name).oid)], at...))
}

func TestWrites(t *testing.T) {
	d := all(t)["detector 1"]
	still(d)
	set := func(name string, kind gosnmp.Asn1BER, v any, at ...uint32) gosnmp.SNMPError {
		t.Helper()
		return ask(t, d, gosnmp.SetRequest, gosnmp.SnmpPDU{Name: oid(d, name, at...), Type: kind, Value: v}).Error
	}
	for _, c := range []struct {
		name string
		kind gosnmp.Asn1BER
		v    any
		want gosnmp.SNMPError
	}{
		{"sensorZoneSamplePeriod", gosnmp.Integer, 60, gosnmp.NoError},
		{"sensorZoneSamplePeriod", gosnmp.Integer, 3601, gosnmp.BadValue},
		{"sensorZoneSamplePeriod", gosnmp.OctetString, []byte{1}, gosnmp.BadValue},
		{"sensorZoneOptions", gosnmp.OctetString, []byte{0, 0}, gosnmp.BadValue},
		{"volumeData", gosnmp.Integer, 5, gosnmp.NoSuchName},
	} {
		if got := set(c.name, c.kind, c.v, 1); got != c.want {
			t.Errorf("%s = %v: %v, not %v", c.name, c.v, got, c.want)
		}
	}
	// One refusal undoes the rest.
	res := ask(t, d, gosnmp.SetRequest, gosnmp.SnmpPDU{Name: oid(d, "sensorZoneSamplePeriod", 1), Type: gosnmp.Integer, Value: 30},
		gosnmp.SnmpPDU{Name: oid(d, "sensorZoneSamplePeriod", 2), Type: gosnmp.Integer, Value: 9999})
	if res.Error != gosnmp.BadValue || res.ErrorIndex != 2 || d.number("sensorZoneSamplePeriod", 1) != 60 {
		t.Errorf("half a request: %v %d, now %d", res.Error, res.ErrorIndex, d.number("sensorZoneSamplePeriod", 1))
	}
}

func TestDetectorOutputs(t *testing.T) {
	d, err := NewDetector(Config{Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	still(&d.device)
	d.Do(Action{Do: "traffic", Text: "none"})
	d.Do(Action{Do: "event", N: 2, On: true})
	d.Do(Action{Do: "traffic", N: 3, Text: "standing"})
	v := ask(t, &d.device, gosnmp.GetRequest, gosnmp.SnmpPDU{Name: oid(&d.device, "outputGroupOutputState", 1), Type: gosnmp.Null}).Variables[0]
	if b, ok := v.Value.([]byte); !ok || v.Type != gosnmp.OctetString || len(b) != 1 || b[0]&^3 != 1<<2|1<<5 {
		t.Errorf("outputs 3 and 6 are on: %+v", v)
	}
	// Fail safe and override, for the empty first two lanes.
	set := func(n uint32, mode int) {
		t.Helper()
		if res := ask(t, &d.device, gosnmp.SetRequest, gosnmp.SnmpPDU{Name: oid(&d.device, "outputFailsafeMode", n), Type: gosnmp.Integer, Value: mode}); res.Error != gosnmp.NoError {
			t.Fatal(res.Error)
		}
	}
	on := func(n int) bool { d.mu.Lock(); defer d.mu.Unlock(); return d.output(n) }
	set(1, 1)
	if on(1) {
		t.Error("fail safe is on without a failure")
	}
	d.Do(Action{Do: "zone", N: 1, Text: "sensor failure"})
	d.Do(Action{Do: "zone", N: 3, Text: "sensor failure"})
	if !on(1) || on(3) {
		t.Errorf("broken zones: output 1, fail safe on, is %t; output 3, fail safe off, is %t", on(1), on(3))
	}
	set(2, 3)
	if !on(2) {
		t.Error("an override does nothing")
	}
	status := ask(t, &d.device, gosnmp.GetRequest, gosnmp.SnmpPDU{Name: oid(&d.device, "outputModeStatus", 1), Type: gosnmp.Null},
		gosnmp.SnmpPDU{Name: oid(&d.device, "outputModeStatus", 2), Type: gosnmp.Null}).Variables
	if a, b := status[0].Value.([]byte), status[1].Value.([]byte); a[0] != 0x80 || b[0] != 0x40 {
		t.Errorf("mode status %x and %x", a, b)
	}
	if set(2, 5); on(2) {
		t.Error("the override goes on")
	}
}

// The file at the end of the standard's annex C.3.1: its first row.
func TestDataFile(t *testing.T) {
	st := &study{counts: [][]int{{9, 0x52, 7}, {7, 0x6a, 3}}}
	if got := hex.EncodeToString(st.packet()); got != "01095207076a03" {
		t.Errorf("one octet a count: %s", got)
	}
	st.counts[1][1] = 0x114
	if got := hex.EncodeToString(st.packet()); got != "02000900520007000701140003" {
		t.Errorf("two octets a count: %s", got)
	}
	for _, oer := range []bool{false, true} {
		s, err := NewStation(Config{Seed: 1, OER: oer})
		if err != nil {
			t.Fatal(err)
		}
		b := s.encoded(s.files[0])
		want := "060b2b0601040189360402090a02017b"
		if oer {
			// The version, the number of parts of the header, then the first two.
			want = "0b2b0601040189360402090a007b" + hex.EncodeToString(b[14:15]) + "0b2b060104018936040209090a2b060104018936040209" + "020505"
		}
		if !strings.Contains(hex.EncodeToString(b[:60]), want) {
			t.Errorf("oer %v: %x", oer, b[:60])
		}
		if !oer && (b[0] != 0x30 || b[1] != 0x82 || int(b[2])<<8|int(b[3]) != len(b)-4) {
			t.Errorf("the length of the file: % x, of %d", b[:4], len(b))
		}
	}
}

func TestRamp(t *testing.T) {
	for _, version := range []int{1, 2} {
		r, err := NewRamp(Config{Version: version, Seed: 3})
		if err != nil {
			t.Fatal(err)
		}
		c := still(&r.device)
		run := func(d time.Duration) *meter {
			c.t = c.t.Add(d)
			r.State()
			return r.meters[0]
		}
		if m := run(time.Minute); m.action != actResponsive || m.interval != inPreGreen || m.queue > 2 {
			t.Fatalf("version %d, light traffic: %+v", version, m)
		}
		r.Do(Action{Do: "traffic", Text: "queue"})
		m := run(3 * time.Minute)
		if m.action != actResponsive || m.interval < inRed || m.interval > inYellow || m.rate < 180 || m.rate > 700 {
			t.Fatalf("version %d, slow traffic: %+v", version, m)
		}
		// The network takes over, and lapses.
		set := func(name string, v int) {
			t.Helper()
			if res := ask(t, &r.device, gosnmp.SetRequest, gosnmp.SnmpPDU{Name: oid(&r.device, name, 1), Type: gosnmp.Integer, Value: v}); res.Error != gosnmp.NoError {
				t.Fatal(name, res.Error)
			}
		}
		set("rmcCommRate", 480)
		set(r.commMode.name, actFixedRate)
		r.Do(Action{Do: "demand", N: 1, Value: 1500})
		before := 0
		if m = run(10 * time.Second); m.source != byComm || m.action != actFixedRate || m.base != 480 {
			t.Fatalf("version %d, commanded: %+v", version, m)
		}
		for range 5 {
			run(20 * time.Second)
			before += m.last.passed
		}
		// 480 an hour is 13 in 100 seconds; the queue may add up to 300 an hour.
		if before < 11 || before > 24 {
			t.Errorf("version %d: %d vehicles in 100 seconds", version, before)
		}
		if m = run(4 * time.Minute); m.comm != actNoComm || m.source != byDefault {
			t.Errorf("version %d, lapsed: %+v", version, m)
		}
		// Emergency green goes past the red at once.
		r.Do(Action{Do: "manual", N: 1, Text: "emergency green"})
		if m = run(time.Second); m.implSource != byManual || m.interval != map[int]int{1: inShutWarning, 2: inPostGreen}[version] {
			t.Errorf("version %d, emergency: %+v", version, m)
		}
		r.Do(Action{Do: "manual", N: 1, Text: "dark"})
		if m = run(time.Minute); m.interval != inDark {
			t.Errorf("version %d, dark: %+v", version, m)
		}
		// It has to stay without metering for a while.
		r.Do(Action{Do: "manual", N: 1, Text: "fixed rate"})
		if m = run(2 * time.Second); m.action != actHoldNormal {
			t.Errorf("version %d, too soon: %+v", version, m)
		}
		if m = run(2 * time.Minute); m.action != actFixedRate || m.interval < inStartAlert {
			t.Errorf("version %d, metering again: %+v", version, m)
		}
	}
}

// With NTCIP_MIBS naming a folder with the MIBs, compare the objects: they
// may not be part of this repository.
func TestObjectsMatchMIBs(t *testing.T) {
	dir := os.Getenv("NTCIP_MIBS")
	if dir == "" {
		t.Skip("NTCIP_MIBS is not set")
	}
	for file, d := range map[string]*device{"1209v0118.mib": all(t)["detector 1"], "1209V0217b.mib": all(t)["detector 2"], "1207v0117.mib": all(t)["ramp 1"], "1206v0122.mib": all(t)["station"]} {
		b, err := os.ReadFile(dir + "/" + file)
		if err != nil {
			t.Fatal(err)
		}
		words := bytes.Fields(b)
		known := map[string]bool{}
		for _, c := range d.order {
			known[c.name] = true
		}
		n := 0
		for i, w := range words {
			if string(w) != "OBJECT-TYPE" || i == 0 || words[i-1][0] < 'a' || words[i-1][0] > 'z' {
				continue
			}
			def := string(bytes.Join(words[i:min(i+400, len(words))], []byte(" ")))
			_, access, _ := strings.Cut(def, "ACCESS ")
			if !strings.HasPrefix(access, "read-") {
				continue
			}
			n++
			c := d.columns[string(words[i-1])]
			if c == nil {
				t.Errorf("%s: %s is missing", file, words[i-1])
			} else if c.writable != strings.HasPrefix(access, "read-write") {
				t.Errorf("%s: %s: %.12s", file, c.name, access)
			}
		}
		if n < 40 {
			t.Errorf("%s: only %d objects found", file, n)
		}
	}
}
