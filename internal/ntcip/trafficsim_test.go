package ntcip_test

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/ntcip"
	"github.com/K0I05/signalsmesh/internal/trafficsim"
)

// clock is the real one, that tests can move on.
type clock struct {
	mu    sync.Mutex
	ahead time.Duration
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.ahead)
}

func (c *clock) skip(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ahead += d
}

// connect starts a simulated device, which shares no code with this
// package, and a client for it.
func connect(t *testing.T, d trafficsim.Device, err error) (*ntcip.Client, *clock) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{}
	d.SetClock(c.now)
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go d.Serve(t.Context(), conn)
	client := ntcip.NewClient(ntcip.Options{Address: conn.LocalAddr().String(), Timeout: time.Second})
	t.Cleanup(client.Close)
	return client, c
}

func do(t *testing.T, d trafficsim.Device, actions ...trafficsim.Action) {
	t.Helper()
	for _, a := range actions {
		if err := d.Do(a); err != nil {
			t.Fatalf("%+v: %v", a, err)
		}
	}
}

func TestStrictDetector(t *testing.T) {
	eachVersion(t, func(t *testing.T, version int) {
		d, err := trafficsim.NewDetector(trafficsim.Config{Version: version, Lanes: 3, Period: time.Minute, Seed: 7})
		c, clock := connect(t, d, err)
		do(t, d, trafficsim.Action{Do: "flow", N: 2, Value: 0}, trafficsim.Action{Do: "zone", N: 3, Text: "sensor failure"})
		read := func() map[string]any {
			t.Helper()
			v, errs := c.ReadDetector(nil)
			if len(errs) > 0 {
				t.Fatal(errs)
			}
			return v
		}
		if v := read(); v["status"] != "ok" || v["zone1.volume"] != nil {
			t.Errorf("before the first sample is finished: %v", v)
		}
		clock.skip(2*time.Minute + time.Second)
		v := read()
		volume, _ := v["zone1.volume"].(float64)
		speed, _ := v["zone1.speed"].(float64)
		occupancy, _ := v["zone1.occupancy"].(float64)
		if volume < 5 || volume > 32 || v["zone1.flow"] != volume*60 || speed < 90 || speed > 118 || occupancy < 1 || occupancy > 15 || v["zone1.status"] != "ok" {
			t.Errorf("zone 1: %v", v)
		}
		if v["zone2.volume"] != 0.0 || v["zone2.occupancy"] != 0.0 || v["zone2.speed"] != nil {
			t.Errorf("an empty road: %v", v)
		}
		if v["zone3.status"] != "sensor_failure" || v["zone3.volume"] != nil || v["zone3.occupancy"] != nil {
			t.Errorf("a broken zone: %v", v)
		}
		sum := 0.0
		for _, k := range []string{"zone1.class2.volume", "zone1.class3.volume", "zone1.class4.volume", "zone1.class5.volume"} {
			n, _ := v[k].(float64)
			sum += n
		}
		if want := []float64{0, 0, volume}[version]; sum != want {
			t.Errorf("classes add up to %v, not %v: %v", sum, want, v)
		}
		if v = read(); v["zone1.volume"] != nil || v["zone1.status"] == nil {
			t.Errorf("the same sample again: %v", v)
		}
		do(t, d, trafficsim.Action{Do: "traffic", Text: "standing"}, trafficsim.Action{Do: "zone", N: 3, Text: "OK"})
		clock.skip(2 * time.Minute)
		if v = read(); v["zone1.occupancy"] != 100.0 || v["zone1.volume"] != 0.0 || v["zone1.speed"] != nil {
			t.Errorf("standing traffic: %v", v)
		}
		a, err := c.DetectorAttributes()
		info, _ := a["detector"].(ntcip.DetectorInfo)
		if err != nil || info.Version != version || len(info.Zones) != 3 || info.Zones[2].Label != "LANE 3" || info.Zones[0].Seconds != 60 || info.Occupancy != "zone" {
			t.Errorf("attributes: %+v, %v", info, err)
		}
		if version == 2 && (info.Technology != "inductive_loop" || info.Zones[0].Classes[3] != "cars") {
			t.Errorf("attributes: %+v", info)
		}
	})
}

// files serves the station's files, and says where.
func files(t *testing.T, s *trafficsim.Station) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.ServeFTP(t.Context(), l)
	return l.Addr().String()
}

func TestStrictCounter(t *testing.T) {
	for _, oer := range []bool{false, true} {
		t.Run(map[bool]string{false: "BER", true: "OER"}[oer], func(t *testing.T) {
			s, err := trafficsim.NewStation(trafficsim.Config{Lanes: 3, Seed: 5, OER: oer, FTPUser: "count", FTPPass: "er"})
			c, _ := connect(t, s, err)
			access := ntcip.FileAccess{Address: files(t, s), Username: "count", Password: "er", Timeout: 5 * time.Second}

			v, errs := c.ReadStation()
			if len(errs) > 0 || v["battery_voltage"] != 12.8 || v["study1.status"] != "recording" || v["clock_error"].(float64) > 2 {
				t.Errorf("%v, %v", v, errs)
			}
			a, err := c.StationAttributes()
			info, _ := a["counter"].(ntcip.StationInfo)
			if err != nil || len(info.Studies) != 2 || info.Studies[0].Type != "binned" || info.Studies[0].Seconds != 900 ||
				len(info.Studies[1].Bins) != 5 || info.Studies[1].Bins[1] != (ntcip.StationBin{Name: "speed2", From: 50, Below: 70}) {
				t.Errorf("%+v, %v", info, err)
			}

			var state ntcip.StationState
			var all []ntcip.Reading
			for range 10 {
				got, next, more, errs := c.ReadCounts(access, state, 6*time.Hour)
				if len(errs) > 0 {
					t.Fatal(errs)
				}
				all, state = append(all, got...), next
				if !more {
					break
				}
			}
			if len(all) < 2*23 || len(all) > 2*25 {
				t.Errorf("%d readings for six hours", len(all))
			}
			compare(t, s, all, 3)
			if got, _, _, errs := c.ReadCounts(access, state, 6*time.Hour); len(got) > 0 || len(errs) > 0 {
				t.Errorf("read again: %v, %v", got, errs)
			}
		})
	}
}

// compare checks readings against what the simulator says it counted.
func compare(t *testing.T, s *trafficsim.Station, all []ntcip.Reading, lanes int) {
	t.Helper()
	for _, r := range all {
		study, bins, kind := 1, 4, "class"
		if _, ok := r.Values["study2.array1.volume"]; ok {
			study, bins, kind = 2, 5, "speed"
		}
		data := s.Counted(study, r.Time.Add(-15*time.Minute))
		for lane := range lanes {
			sum := 0.0
			for b := range bins {
				want := 0.0
				if len(data) > 0 {
					size := int(data[0])
					for _, o := range data[1+(lane*bins+b)*size : 1+(lane*bins+b+1)*size] {
						want = want*256 + float64(o)
					}
				}
				sum += want
				if k := fmt.Sprintf("study%d.array%d.%s%d.volume", study, lane+1, kind, b+1); r.Values[k] != want {
					t.Errorf("%s %s: %v, not %v", r.Time, k, r.Values[k], want)
				}
			}
			if k := fmt.Sprintf("study%d.array%d.volume", study, lane+1); r.Values[k] != sum {
				t.Errorf("%s %s: %v, not %v", r.Time, k, r.Values[k], sum)
			}
		}
	}
}

func TestStationFailures(t *testing.T) {
	s, err := trafficsim.NewStation(trafficsim.Config{Lanes: 2, Seed: 5, FTPUser: "count", FTPPass: "er"})
	c, clock := connect(t, s, err)
	access := ntcip.FileAccess{Address: files(t, s), Username: "count", Password: "er", Timeout: 5 * time.Second}
	read := func(state ntcip.StationState) ([]ntcip.Reading, ntcip.StationState, string) {
		t.Helper()
		var all []ntcip.Reading
		for {
			got, next, more, errs := c.ReadCounts(access, state, time.Hour)
			all, state = append(all, got...), next
			if !more {
				return all, state, fmt.Sprint(errs)
			}
		}
	}
	_, state, msg := read(ntcip.StationState{})
	if msg != "[]" {
		t.Fatal(msg)
	}
	// Without FTP nothing is lost.
	do(t, s, trafficsim.Action{Do: "ftp"})
	if got, _, msg := read(ntcip.StationState{}); len(got) > 0 || msg == "[]" {
		t.Errorf("without FTP: %v, %s", got, msg)
	}
	do(t, s, trafficsim.Action{Do: "ftp", On: true})
	// A wrong password.
	access.Password = "wrong"
	if got, _, msg := read(ntcip.StationState{}); len(got) > 0 || msg == "[]" {
		t.Errorf("a wrong password: %v, %s", got, msg)
	}
	access.Password = "er"
	// A clock that is an hour ahead: its counts stay where they are.
	clock.skip(time.Hour)
	if got, next, msg := read(state); len(got) > 0 || msg == "[]" || len(next.Files) != len(state.Files) {
		t.Errorf("a wrong clock: %v, %s", got, msg)
	}
	clock.skip(-time.Hour)
	do(t, s, trafficsim.Action{Do: "battery", Value: 110})
	if v, _ := c.ReadStation(); v["battery_voltage"] != 11.0 {
		t.Errorf("battery: %v", v)
	}
}

func TestStationFileGrows(t *testing.T) {
	s, err := trafficsim.NewStation(trafficsim.Config{Lanes: 1, Seed: 5, Period: time.Minute})
	c, clock := connect(t, s, err)
	access := ntcip.FileAccess{Address: files(t, s), Timeout: 5 * time.Second}
	var state ntcip.StationState
	last := map[bool]time.Time{}
	read := func() (n int) {
		t.Helper()
		for {
			got, next, more, errs := c.ReadCounts(access, state, time.Hour)
			if len(errs) > 0 {
				t.Fatal(errs)
			}
			for _, r := range got {
				_, classes := r.Values["study1.array1.volume"]
				if before := last[classes]; !before.IsZero() && r.Time.Sub(before) != time.Minute {
					t.Errorf("%s comes after %s", r.Time, before)
				}
				last[classes] = r.Time
			}
			n += len(got)
			if state = next; !more {
				return n
			}
		}
	}
	read()
	clock.skip(4 * time.Minute)
	if n := read(); n < 8 || n > 10 {
		t.Errorf("%d readings in 4 minutes", n)
	}
}

func TestStrictRamp(t *testing.T) {
	eachVersion(t, func(t *testing.T, version int) {
		r, err := trafficsim.NewRamp(trafficsim.Config{Version: version, Lanes: 2, Seed: 3})
		c, clock := connect(t, r, err)
		read := func() map[string]any {
			t.Helper()
			v, errs := c.ReadRamp()
			if len(errs) > 0 {
				t.Fatal(errs)
			}
			return v
		}
		command := func(text string) error {
			t.Helper()
			m, err := ntcip.ParseMeterCommand([]byte(text))
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = c.CommandMeter(m)
			return err
		}
		a, err := c.RampAttributes()
		info, _ := a["ramp"].(ntcip.RampInfo)
		if err != nil || info.Version != version || info.Plans != 2 || info.Refresh != 300 || len(info.Lanes) != 2 || info.Lanes[1] != (ntcip.MeterLane{Number: 2, MinRate: 180, MaxRate: 1200}) {
			t.Errorf("%+v, %v", info, err)
		}
		do(t, r, trafficsim.Action{Do: "traffic", Text: "light"}, trafficsim.Action{Do: "detector", N: 2})
		clock.skip(2 * time.Minute)
		v := read()
		flow, _ := v["mainline.flow"].(float64)
		if flow < 50 || flow > 1500 || v["lane1.metering"] != false || v["lane1.source"] != "default" || v["lane1.action"] != "traffic_responsive" || v["lane1.rate"] != 0.0 ||
			v["mainline1.status"] != "working" || v["mainline2.status"] != "partial_failure" || v["lane1.demand_detector"] != "ok" || v["lane1.queue"] != false {
			t.Errorf("on a quiet road: %v", v)
		}
		if _, ok := v["lane1.cycles"]; ok != (version == 2) {
			t.Errorf("cycles in version %d: %v", version, v["lane1.cycles"])
		}

		if err := command(`{"lane": 1, "action": "fixed_rate", "rate": 600, "vehiclesPerGreen": 2}`); err != nil {
			t.Fatal(err)
		}
		clock.skip(time.Minute)
		if v = read(); v["lane1.metering"] != true || v["lane1.source"] != "communications" || v["lane1.action"] != "fixed_rate" || v["lane1.rate"] != 600.0 ||
			v["lane1.vehicles_per_green"] != 2.0 || v["lane2.metering"] != false || v["lane2.source"] != "default" {
			t.Errorf("metering lane 1: %v", v)
		}
		for text, want := range map[string]string{
			`{"action": "fixed_rate", "rate": 100}`:            "180 to 1200",
			`{"action": "fixed_rate", "rate": 1300}`:           "180 to 1200",
			`{"action": "traffic_responsive", "plan": 3}`:      "plans 1 to 2",
			`{"lane": 3, "action": "fixed_rate", "rate": 600}`: "no lane 3",
		} {
			if err := command(text); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v", text, err)
			}
		}

		// Renewed it stays, and without that the meter goes back to its own ways.
		m, _ := ntcip.ParseMeterCommand([]byte(`{"action": "fixed_rate", "rate": 600, "vehiclesPerGreen": 2}`))
		clock.skip(4 * time.Minute)
		if err := c.RenewMeter(m, 1); err != nil {
			t.Fatal(err)
		}
		clock.skip(4 * time.Minute)
		if v = read(); v["lane1.source"] != "communications" {
			t.Errorf("renewed: %v", v)
		}
		clock.skip(2 * time.Minute)
		if v = read(); v["lane1.source"] != "default" {
			t.Errorf("lapsed: %v", v)
		}
		if err := c.RenewMeter(m, 1); err != nil {
			t.Errorf("renewing after it lapsed: %v", err)
		}
		if clock.skip(time.Second); read()["lane1.action"] != "hold_non_meter" { // for a minute, having just stopped
			t.Errorf("right after it lapsed: %v", read())
		}
		clock.skip(90 * time.Second)
		if v = read(); v["lane1.source"] != "communications" {
			t.Errorf("renewed after it lapsed: %v", v)
		}

		// A command from elsewhere is left alone.
		if err := command(`{"lane": 1, "action": "rest_in_green"}`); err != nil {
			t.Fatal(err)
		}
		if err := c.RenewMeter(m, 1); !errors.Is(err, ntcip.ErrOvertaken) {
			t.Errorf("renewing what was replaced: %v", err)
		}
		if err := c.ReleaseMeter(m, 1); !errors.Is(err, ntcip.ErrOvertaken) {
			t.Errorf("ending what was replaced: %v", err)
		}
		if err := command(`{"action": "release"}`); err != nil {
			t.Fatal(err)
		}
		clock.skip(90 * time.Second)
		if v = read(); v["lane1.source"] != "default" {
			t.Errorf("released: %v", v)
		}

		// What is set by hand at the cabinet comes first.
		do(t, r, trafficsim.Action{Do: "manual", N: 2, Text: "rest in green"})
		if err := command(`{"action": "fixed_rate", "rate": 600}`); err == nil || !strings.Contains(err.Error(), "lane 2 stays under manual control") {
			t.Errorf("against manual control: %v", err)
		}
		clock.skip(90 * time.Second)
		if v = read(); v["lane1.source"] != "default" || v["lane2.source"] != "manual" {
			t.Errorf("after a refused command: %v", v)
		}
	})
}

func TestMeterCommandErrors(t *testing.T) {
	for _, text := range []string{`{}`, `7`, `{"action": "stop"}`, `{"action": "fixed_rate"}`, `{"action": "dark", "minutes": 0}`, `{"action": "dark", "minutes": 1441}`,
		`{"action": "dark", "lane": -1}`, `{"action": "traffic_responsive", "plan": 0}`, `{"action": "dark", "vehiclesPerGreen": 0}`} {
		if _, err := ntcip.ParseMeterCommand([]byte(text)); err == nil {
			t.Errorf("%s was taken", text)
		}
	}
}

func TestStrictDetectorOutputs(t *testing.T) {
	eachVersion(t, func(t *testing.T, version int) {
		d, err := trafficsim.NewDetector(trafficsim.Config{Version: version, Lanes: 2, Seed: 7})
		c, _ := connect(t, d, err)
		do(t, d, trafficsim.Action{Do: "traffic", Text: "none"})
		read := func() map[string]any {
			t.Helper()
			v, errs := c.ReadOutputs([]int{1, 2, 3, 4})
			if len(errs) > 0 {
				t.Fatal(errs)
			}
			return v
		}
		if v := read(); v["output3"] != false || v["output4"] != false {
			t.Errorf("without incidents: %v", v)
		}
		do(t, d, trafficsim.Action{Do: "event", N: 2, On: true}, trafficsim.Action{Do: "zone", N: 1, Text: "sensor failure"})
		v := read()
		if v["output1"] != false || v["output3"] != false || v["output4"] != true {
			t.Errorf("a wrong-way driver, and a broken zone: %v", v)
		}
		if want := []any{nil, nil, "sensor_failure"}[version]; v["output1.status"] != want {
			t.Errorf("the status of a broken zone's output: %v, not %v", v["output1.status"], want)
		}
	})
}
