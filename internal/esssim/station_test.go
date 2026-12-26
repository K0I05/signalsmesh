package esssim

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

// rig is a station on a local port with an SNMP manager that shares no code
// with it or with SignalsMesh's client, and a clock moved by hand.
type rig struct {
	t *testing.T
	*Station
	addr string
	snmp *gosnmp.GoSNMP

	clockMu sync.Mutex
	ahead   time.Duration
}

func start(t *testing.T, cfg Config) *rig {
	t.Helper()
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, Station: s}
	s.realTime = func() time.Time {
		r.clockMu.Lock()
		defer r.clockMu.Unlock()
		return time.Now().Add(r.ahead)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.Serve(ctx, conn) }()
	t.Cleanup(func() { cancel(); <-done })
	r.addr = conn.LocalAddr().String()
	r.snmp = r.manager(gosnmp.Version1, "public")
	return r
}

func (r *rig) manager(v gosnmp.SnmpVersion, community string) *gosnmp.GoSNMP {
	r.t.Helper()
	a, _ := net.ResolveUDPAddr("udp", r.addr)
	g := &gosnmp.GoSNMP{Target: "127.0.0.1", Port: uint16(a.Port), Version: v, Community: community, Timeout: 300 * time.Millisecond, MaxOids: 60}
	if err := g.Connect(); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { g.Conn.Close() })
	return g
}

func (r *rig) pass(d time.Duration) {
	r.clockMu.Lock()
	r.ahead += d
	r.clockMu.Unlock()
}

func (r *rig) do(a Action) {
	r.t.Helper()
	if err := r.Do(a); err != nil {
		r.t.Fatalf("%+v: %v", a, err)
	}
}

// try reads an object below the node of NTCIP 1204.
func (r *rig) try(oid string) (any, gosnmp.SNMPError) {
	r.t.Helper()
	p, err := r.snmp.Get([]string{ess + "." + oid})
	if err != nil {
		r.t.Fatalf("get %s: %v", oid, err)
	}
	return p.Variables[0].Value, p.Error
}

func (r *rig) num(oid string) int {
	r.t.Helper()
	v, e := r.try(oid)
	if e != gosnmp.NoError {
		r.t.Fatalf("get %s: %v", oid, e)
	}
	return int(gosnmp.ToBigInt(v).Int64())
}

func (r *rig) wantNum(oid string, want int) {
	r.t.Helper()
	if n := r.num(oid); n != want {
		r.t.Errorf("%s is %d, want %d", oid, n, want)
	}
}

func (r *rig) wantAbout(oid string, low, high int) {
	r.t.Helper()
	if n := r.num(oid); n < low || n > high {
		r.t.Errorf("%s is %d, want %d to %d", oid, n, low, high)
	}
}

func (r *rig) put(oid string, v any) gosnmp.SNMPError {
	r.t.Helper()
	pdu := gosnmp.SnmpPDU{Name: ess + "." + oid, Type: gosnmp.Integer, Value: v}
	if _, ok := v.(string); ok {
		pdu.Type = gosnmp.OctetString
	}
	p, err := r.snmp.Set([]gosnmp.SnmpPDU{pdu})
	if err != nil {
		r.t.Fatalf("set %s: %v", oid, err)
	}
	return p.Error
}

func (r *rig) wantPut(oid string, v any, want gosnmp.SNMPError) {
	r.t.Helper()
	if e := r.put(oid, v); e != want {
		r.t.Errorf("setting %s to %v: %v, want %v", oid, v, e, want)
	}
}

func eachVersion(t *testing.T, f func(t *testing.T, version int)) {
	for version := 1; version <= 4; version++ {
		t.Run(fmt.Sprint("version ", version), func(t *testing.T) { f(t, version) })
	}
}

// Every object of the version is there, under its name and writable or not
// as the standard has it, and nothing else is.
func TestObjects(t *testing.T) {
	eachVersion(t, func(t *testing.T, version int) {
		for _, older := range []bool{false, true} {
			found := map[string]bool{}
			// Between them these two have everything.
			for _, mobile := range []bool{false, true} {
				r := start(t, Config{Version: version, Older: older, Mobile: mobile})
				for _, o := range r.tree {
					oid, below := strings.CutPrefix(formatOID(o.oid), "."+ess+".")
					if !below {
						continue
					}
					name, _, _ := strings.Cut(o.name, ".")
					known := false
					for _, want := range standard {
						at := want.oid
						if !strings.HasSuffix(at, ".0") {
							at = oid[:strings.LastIndexByte(oid, '.')]
						}
						c := want.status[version-1]
						if want.oid != at || at != oid && strings.HasSuffix(want.oid, ".0") || !(c == 'm' || c == 'o' || c == 'd' && older) {
							continue
						}
						known, found[want.name] = true, true
						if name != want.name {
							t.Errorf("%s is called %s", want.name, name)
						}
						if want.write != (o.set != nil) {
							t.Errorf("%s: writable is %v", name, o.set != nil)
						}
					}
					if !known {
						t.Errorf("%s at %s is not in version %d (older: %v)", o.name, oid, version, older)
					}
				}
				// And all of it can be read one after the other.
				n, last := 0, ""
				if err := r.snmp.Walk(devices, func(v gosnmp.SnmpPDU) error { n, last = n+1, v.Name; return nil }); err != nil {
					t.Errorf("after %s: %v", last, err)
				}
				if want := len(r.tree) - 7; n != want {
					t.Errorf("a walk finds %d of %d objects", n, want)
				}
			}
			for _, want := range standard {
				c := want.status[version-1]
				if (c == 'm' || c == 'o' || c == 'd' && older) && !found[want.name] {
					t.Errorf("%s is missing (older: %v)", want.name, older)
				}
			}
		}
	})
}

// The first edition of version 1 has the place and description elsewhere.
func TestFirstEdition(t *testing.T) {
	r := start(t, Config{FirstEdition: true})
	r.wantNum("2.1.2.0", 2)
	r.wantNum("3.1.0", 39679600)
	r.wantNum("3.2.0", -105897200)
	if v, e := r.try("2.1.1.0"); e != gosnmp.NoError || v != "127.0.0.1" {
		t.Errorf("essNtcipNum is %v, %v", v, e)
	}
	if v, _ := r.try("2.1.3.0"); string(v.([]byte)) != "Simulated station, mile 216" {
		t.Errorf("described as %s", v)
	}
	if _, e := r.try("2.2.1.0"); e != gosnmp.NoSuchName {
		t.Errorf("the later place of the latitude: %v", e)
	}
	if _, err := New(Config{FirstEdition: true, Version: 2}); err == nil {
		t.Error("version 2 has a first edition")
	}
}

func TestReadings(t *testing.T) {
	r := start(t, Config{Weather: "clear"})
	for what, v := range map[string]float64{"temperature": -4.2, "humidity": 80, "pressure": 1013.2, "visibility": 1500, "windSpeed": 0, "precipitation": 3.6, "road": -5} {
		r.do(Action{Do: "set", Text: what, Value: v})
	}
	r.wantNum("2.5.2.1.3.1", -42)
	r.wantNum("1.13.3.0", 80)
	r.wantNum("1.7.4.0", 10132)
	r.wantNum("2.8.1.0", 15000)
	r.wantNum("1.13.14.0", 10) // 3.6 mm/h is 1 g/m2/s
	r.wantNum("2.6.5.0", 1)
	r.wantAbout("2.5.4.0", -73, -69) // the dew point of that air is -7.1 °C
	r.pass(time.Hour)
	r.wantAbout("1.13.19.0", 30, 38) // 3.6 mm in an hour
	r.wantNum("2.9.1.0", 2)
	r.wantAbout("2.9.2.1.8.1", -100, 0)
	r.wantNum("2.4.2.0", 0)
	r.wantNum("2.4.1.0", 0) // no wind, no direction
	r.do(Action{Do: "set", Text: "windSpeed", Value: 10})
	r.do(Action{Do: "set", Text: "windDirection", Value: 180})
	r.pass(10 * time.Minute)
	r.wantAbout("1.11.2.0", 80, 125)
	r.wantAbout("1.11.1.0", 165, 195)
	if avg, gust := r.num("1.11.2.0"), r.num("1.11.41.0"); gust < avg {
		t.Errorf("a gust of %d in a wind of %d", gust, avg)
	}
}

// A sensor that fails gives the standard's code for no reading.
func TestNoReading(t *testing.T) {
	r := start(t, Config{Weather: "rain"})
	for _, name := range sensorKinds {
		r.do(Action{Do: "sensor", Text: name})
	}
	r.do(Action{Do: "road", Index: 1, Value: 4})
	r.do(Action{Do: "subsurface", Index: 1, Value: 3})
	for oid, want := range map[string]int{"1.11.1.0": 361, "1.11.2.0": 65535, "2.5.2.1.3.1": 1001, "2.5.4.0": 1001, "1.13.3.0": 101,
		"1.7.4.0": 65535, "2.6.5.0": 3, "2.6.6.0": 2, "1.13.14.0": 65535, "2.8.1.0": 1000001, "2.8.3.0": 2, "2.6.2.0": 3001, "1.14.31.0": 1441,
		"2.12.1.0": 255, "2.9.2.1.7.1": 2, "2.9.2.1.8.1": 1001, "2.9.2.1.10.1": 255, "2.9.2.1.15.1": 4, "2.9.2.1.15.2": 2, "2.9.4.1.5.1": 1001, "2.9.4.1.8.1": 3} {
		r.wantNum(oid, want)
	}
}

func TestWrites(t *testing.T) {
	r := start(t, Config{Version: 1, WriteCommunity: "secret"})
	reader := r.snmp
	r.snmp = r.manager(gosnmp.Version1, "secret")
	r.wantPut("2.1.2.0", "Summit", gosnmp.NoError)
	if v, _ := r.try("2.1.2.0"); string(v.([]byte)) != "Summit" {
		t.Errorf("described as %s", v)
	}
	r.wantPut("2.9.2.1.5.1", 102, gosnmp.BadValue)
	r.wantPut("2.9.2.1.5.1", "x", gosnmp.BadValue)
	r.wantPut("2.9.2.1.5.1", 40, gosnmp.NoError)
	r.wantNum("2.9.2.1.5.1", 40)
	r.wantPut("2.5.2.1.3.1", 40, gosnmp.NoSuchName) // SNMP version 1 has no better word for read-only
	r.wantPut("2.4.8.1.2.1", 40, gosnmp.NoSuchName)
	if _, err := reader.Set([]gosnmp.SnmpPDU{{Name: ess + ".2.1.2.0", Type: gosnmp.OctetString, Value: "x"}}); err == nil {
		t.Error("the read community can write")
	}
}

// Rain on a road below zero turns to ice, and to water where salt is.
func TestRoadFreezes(t *testing.T) {
	r := start(t, Config{Version: 4, Weather: "freezing rain"})
	r.pass(time.Hour)
	st := r.State()
	if len(st.Road) != 2 || st.Road[1].Ice <= 0 || st.Falls != "freezing rain" {
		t.Errorf("after an hour of freezing rain: %+v", st.Road)
	}
	if c := r.num("2.9.2.1.22.2"); c != 12 {
		t.Errorf("the bridge has surface condition %d", c)
	}
	r.do(Action{Do: "weather", Text: "heat"})
	r.pass(5 * time.Hour)
	if st := r.State(); st.Road[1].Ice > 0 || st.Road[1].Condition != "dry" {
		t.Errorf("after five hours of heat: %+v", st.Road)
	}
}

// So it does at any time of day, also when the sun had warmed the road.
func TestRoadFreezesByDay(t *testing.T) {
	r := start(t, Config{Version: 4, Weather: "clear"})
	for range 8 {
		r.pass(2 * time.Hour)
		r.State()
		r.do(Action{Do: "weather", Text: "freezing rain"})
		r.pass(time.Hour)
		if st := r.State(); st.Road[1].Ice <= 0.04 {
			t.Errorf("at %s, after an hour of freezing rain: %+v", r.utc().Format("15:04"), st.Road[1])
		}
		r.do(Action{Do: "weather", Text: "heat"})
		r.pass(5 * time.Hour)
		r.State()
		r.do(Action{Do: "weather", Text: "clear"})
		r.pass(time.Hour)
	}
}

func TestSprayer(t *testing.T) {
	for version, at := range map[int][2]string{2: {"2.11.6.0", "2.11.7.0"}, 3: {"2.11.18.0", "2.11.19.0"}, 4: {"2.11.18.0", "2.11.19.0"}} {
		r := start(t, Config{Version: version, Weather: "clear"})
		mode, command := at[0], at[1]
		r.wantNum(mode, modeManual)
		r.wantPut(command, 3, gosnmp.NoError)
		r.wantNum(command, active)
		r.wantNum("2.11.8.0", active)
		r.pass(6 * time.Second)
		r.wantNum(command, inactive)
		for oid, want := range map[string]int{"2.11.8.0": inactive, "2.11.10.0": 1, "2.11.12.0": 1, "2.11.13.0": 1, "2.11.16.0": 2} {
			r.wantNum(oid, want)
		}
		r.wantPut(mode, 1, gosnmp.NoError)
		r.wantPut(command, 3, gosnmp.NoError)
		r.wantNum("2.11.12.0", 1) // off: nothing happens
		r.wantPut(mode, 4, gosnmp.BadValue)
		r.do(Action{Do: "tank", Value: 5})
		r.wantNum("2.11.16.0", 4)
		// By itself, once the road is about to freeze.
		r.do(Action{Do: "tank", Value: 100})
		r.wantPut(mode, 3, gosnmp.NoError)
		r.do(Action{Do: "weather", Text: "freezing rain"})
		r.pass(time.Hour)
		r.State()
		if n := r.num("2.11.12.0"); n < 2 {
			t.Errorf("version %d: %d sprayings in automatic mode", version, n)
		}
	}
	r := start(t, Config{})
	if _, e := r.try("2.11.6.0"); e != gosnmp.NoSuchName {
		t.Errorf("a version 1 sprayer: %v", e)
	}
}

func TestPictures(t *testing.T) {
	r := start(t, Config{Version: 3})
	r.wantPut("2.14.2.1.6.1", "cam/1.jpg", gosnmp.GenErr)
	r.wantPut("2.14.2.1.6.1", "cam<camera>_<sequence>.jpg", gosnmp.NoError)
	r.wantPut("2.14.2.1.4.1", 2, gosnmp.NoError)
	r.wantNum("2.14.2.1.4.1", 2)
	r.pass(3 * time.Second)
	r.wantNum("2.14.2.1.4.1", 1)
	if got := r.State().Cameras[0].Latest; got != "/snapshots/1/cam001_000.jpg" {
		t.Errorf("the picture is %s", got)
	}
	r.do(Action{Do: "camera", Index: 2})
	r.wantPut("2.14.2.1.4.2", 2, gosnmp.NoError)
	r.pass(3 * time.Second)
	r.wantNum("2.14.2.1.5.2", 2)
}

func TestMobile(t *testing.T) {
	r := start(t, Config{Mobile: true})
	r.wantNum("2.1.1.0", 4)
	lat := r.num("2.2.1.0")
	r.wantAbout("2.2.3.0", 50, 70)
	r.pass(time.Minute)
	if r.num("2.2.1.0") == lat || r.num("2.2.5.0") < 800 {
		t.Error("the truck stands still")
	}
}

func TestBasic(t *testing.T) {
	r := start(t, Config{Basic: true})
	r.num("2.5.2.1.3.1")
	for _, oid := range []string{"2.12.1.0", "2.6.1.0", "2.9.2.1.9.1", "2.8.1.0"} {
		if v, e := r.try(oid); oid != "2.8.1.0" && e != gosnmp.NoSuchName {
			t.Errorf("a basic station has %s: %v", oid, v)
		}
	}
}

func TestFaults(t *testing.T) {
	r := start(t, Config{Version: 2})
	r.do(Action{Do: "door", On: true})
	r.do(Action{Do: "linePower"})
	r.wantNum("2.15.1.0", 1)
	r.wantNum("2.15.3.0", 0)
	r.pass(time.Hour)
	r.wantAbout("2.15.2.0", 90, 97)
	silent := func(why string) {
		t.Helper()
		if _, err := r.snmp.Get([]string{ess + ".2.1.1.0"}); err == nil {
			t.Errorf("answers when %s", why)
		}
	}
	r.do(Action{Do: "communications"})
	silent("cut off")
	r.do(Action{Do: "communications", On: true})
	r.do(Action{Do: "power"})
	silent("switched off")
	r.do(Action{Do: "power", On: true})
	silent("starting")
	r.pass(4 * time.Second)
	r.wantNum("2.1.1.0", 2)
	r.do(Action{Do: "loss", Value: 100})
	silent("everything gets lost")
	for _, a := range []Action{{Do: "road", Index: 3, Value: 2}, {Do: "road", Index: 1, Value: 7}, {Do: "weather", Text: "hail"}, {Do: "sensor", Text: "smell"}, {Do: "set", Text: "windSpeed", Value: 900}, {Do: "dance"}} {
		if r.Do(a) == nil {
			t.Errorf("%+v was taken", a)
		}
	}
}

func TestConfig(t *testing.T) {
	for _, c := range []Config{{Version: 5}, {Wind: 2}, {Road: 40}, {Weather: "hail"}, {Latitude: 91}, {MaxPacket: 100}} {
		if _, err := New(c); err == nil {
			t.Errorf("%+v was taken", c)
		}
	}
	r := start(t, Config{Wind: -1, Road: -1, Subsurface: -1, Temperature: -1, NoSprayer: true, Version: 3})
	r.wantNum("2.4.7.0", 0)
	r.wantNum("2.9.1.0", 0)
	r.pass(time.Hour)
	r.State()
}
