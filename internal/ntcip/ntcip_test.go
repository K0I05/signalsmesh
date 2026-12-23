package ntcip

import (
	"strings"
	"testing"
	"time"
)

func device(t *testing.T, version string) (*Server, *Client) {
	t.Helper()
	s := &Server{WriteCommunity: "secret"}
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	c := NewClient(Options{Address: s.Addr(), Version: version, WriteCommunity: "secret", Timeout: 500 * time.Millisecond})
	t.Cleanup(func() { c.Close(); s.Close() })
	return s, c
}

// The example in the definition of MessageIDCode in NTCIP 1203.
func TestMessageCRC(t *testing.T) {
	if crc := messageCRC([]byte("[jp3]TEST [fl]Flashing[/fl]"), 0, 0); crc != 0x95f9 {
		t.Fatalf("crc = %04x", crc)
	}
}

func TestMULTI(t *testing.T) {
	for text, multi := range map[string]string{
		"QUEUE AHEAD\nSLOW DOWN":     "QUEUE AHEAD[nl]SLOW DOWN",
		"CRASH\nAT EXIT 4\n\nDETOUR": "CRASH[nl]AT EXIT 4[np]DETOUR",
		"LANE [2] CLOSED":            "LANE [[2]] CLOSED",
		"":                           "",
	} {
		if got := MULTI(text); got != multi {
			t.Errorf("MULTI(%q) = %q", text, got)
		}
		if got := PlainText(multi); got != text {
			t.Errorf("PlainText(%q) = %q", multi, got)
		}
	}
	if got := PlainText("[jl3][fo1]ICE[nl2]AHEAD[fl]![/fl]"); got != "ICE\nAHEAD!" {
		t.Errorf("tags: %q", got)
	}
}

func TestSign(t *testing.T) {
	for _, version := range []string{"1", "2c"} {
		t.Run("v"+version, func(t *testing.T) {
			s, c := device(t, version)
			s.AddSign(5)
			v, errs := c.ReadSign()
			if len(errs) > 0 || v["message"] != "" || v["control_mode"] != "central" || v["minutes_left"] != 0.0 || v["error"] != false {
				t.Fatalf("blank sign: %v %v", v, errs)
			}
			m, err := ParseMessage([]byte(`{"text": "QUEUE AHEAD\nSLOW DOWN", "minutes": 30, "beacon": true}`))
			if err != nil {
				t.Fatal(err)
			}
			if err := c.ShowMessage(m, 0); err != nil {
				t.Fatal(err)
			}
			if multi, beacon := s.Showing(); multi != "QUEUE AHEAD[nl]SLOW DOWN" || !beacon {
				t.Fatalf("showing %q %v", multi, beacon)
			}
			v, errs = c.ReadSign()
			if len(errs) > 0 || v["message"] != "QUEUE AHEAD\nSLOW DOWN" || v["minutes_left"] != 30.0 {
				t.Fatalf("after: %v %v", v, errs)
			}
			// A lower priority does not replace it.
			low, _ := ParseMessage([]byte(`{"text": "DRIVE SAFELY", "priority": 5}`))
			if err := c.ShowMessage(low, 0); err == nil || !strings.Contains(err.Error(), "higher priority") {
				t.Fatalf("low priority: %v", err)
			}
			// Accents go out as one byte each; the beacon goes off again.
			fr, _ := ParseMessage([]byte(`"CHAUSSÉE GLISSANTE"`))
			if err := c.ShowMessage(fr, 0); err != nil {
				t.Fatal(err)
			}
			if multi, beacon := s.Showing(); multi != "CHAUSS\xc9E GLISSANTE" || beacon {
				t.Fatalf("showing %q %v", multi, beacon)
			}
			if v, _ = c.ReadSign(); v["message"] != "CHAUSSÉE GLISSANTE" {
				t.Fatalf("read back %q", v["message"])
			}
			blank, _ := ParseMessage([]byte(`null`))
			if err := c.ShowMessage(blank, 0); err != nil {
				t.Fatal(err)
			}
			if multi, _ := s.Showing(); multi != "" {
				t.Fatalf("not blank: %q", multi)
			}
		})
	}
}

func TestSignRefusals(t *testing.T) {
	s, c := device(t, "1")
	s.AddSign(3)
	show := func(json string, slot int) error {
		m, err := ParseMessage([]byte(json))
		if err != nil {
			t.Fatal(err)
		}
		return c.ShowMessage(m, slot)
	}
	want := func(err error, part string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("want %q, got %v", part, err)
		}
	}
	want(show(`"THIS LINE IS FAR TOO LONG FOR THE SIGN"`, 0), "does not fit")
	want(show(`{"multi": "[zz9]HELLO"}`, 0), "unsupported tag")
	if multi, _ := s.Showing(); multi != "" {
		t.Errorf("a refused message is showing: %q", multi)
	}

	// Someone else's stored message is not overwritten by default.
	s.mu.Lock()
	s.putRow(memChangeable, 3, "AMBER ALERT", "city", 0, 0, 200, rowValid)
	s.mu.Unlock()
	want(show(`"HELLO"`, 0), "AMBER ALERT")
	if err := show(`"HELLO"`, 2); err != nil {
		t.Error(err)
	}

	s.Set(controlMode, 2)
	want(show(`"HELLO AGAIN"`, 2), "local control")
	s.Set(controlMode, 4)

	c.opts.WriteCommunity = "wrong"
	want(show(`"NOPE"`, 2), "write community")

	for _, bad := range []string{`5`, `{"txt": "x"}`, `{"text": "a", "multi": "b"}`, `{"text": "a", "priority": 256}`,
		`{"text": "a", "minutes": -1}`, `"日本"`} {
		if _, err := ParseMessage([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestSignMessageEnds(t *testing.T) {
	s, c := device(t, "1")
	s.AddSign(3)
	now := time.Now()
	s.sign.now = func() time.Time { return now }
	m, _ := ParseMessage([]byte(`{"text": "ICE", "minutes": 5}`))
	if err := c.ShowMessage(m, 0); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	now = now.Add(6 * time.Minute)
	s.mu.Unlock()
	v, _ := c.ReadSign()
	if v["message"] != "" || v["message_source"] != "end_of_duration" {
		t.Fatalf("%v", v)
	}
}

func TestDetector(t *testing.T) {
	for _, version := range []string{"1", "2c"} {
		t.Run("v"+version, func(t *testing.T) {
			s, c := device(t, version)
			s.AddZone(1, 20*time.Second)
			s.AddZone(2, 20*time.Second)
			s.Sample(1, 12, 14.5, 88.2)
			s.Sample(2, 0, 0, 0)
			v, errs := c.ReadDetector(nil)
			if len(errs) > 0 || v["zone1.volume"] != 12.0 || v["zone1.flow"] != 2160.0 || v["zone1.occupancy"] != 14.5 ||
				v["zone1.speed"] != 88.2 || v["zone1.status"] != "ok" || v["zone2.volume"] != 0.0 {
				t.Fatalf("%v %v", v, errs)
			}
			if _, ok := v["zone2.speed"]; ok {
				t.Error("a zone nobody drove over has no speed")
			}
			// The same sample is not counted twice.
			v, _ = c.ReadDetector(nil)
			if _, ok := v["zone1.volume"]; ok || v["zone1.status"] != "ok" {
				t.Fatalf("again: %v", v)
			}
			s.Sample(1, missingCount, 0, 0)
			s.Set(zoneStatus+".1", 10)
			v, _ = c.ReadDetector([]int{1})
			if _, ok := v["zone1.volume"]; ok || v["zone1.status"] != "sensor_failure" || v["zone2.status"] != nil {
				t.Fatalf("failed zone: %v", v)
			}
			if _, errs = c.ReadDetector([]int{7}); len(errs) != 1 {
				t.Fatalf("zone 7: %v", errs)
			}
		})
	}
}

func TestOldDetector(t *testing.T) {
	s, c := device(t, "1")
	s.Set(zonePeriod+".1", 60)
	s.Set(zoneStatus+".1", 2)
	for o, n := range map[string]int{oldEnd: 1000, oldVolume: 30, oldOcc: 95, oldSpeed: 1012, oldState: 2} {
		s.Set(o+".1", n)
	}
	v, errs := c.ReadDetector(nil)
	if len(errs) > 0 || v["zone1.volume"] != 30.0 || v["zone1.speed"] != 101.2 || v["zone1.occupancy"] != 9.5 {
		t.Fatalf("%v %v", v, errs)
	}
}

func TestWeather(t *testing.T) {
	for _, version := range []string{"1", "2c"} {
		t.Run("v"+version, func(t *testing.T) {
			s, c := device(t, version)
			s.SetWeather(Station{WindSpeed: 5.4, WindDirection: 270, WindGust: 9.1, Temperature: -3.2, Dewpoint: -4,
				Humidity: 93, Pressure: 1008.4, Visibility: 800, PrecipitationRate: 1.8, Precipitation: 7,
				SurfaceTemperature: -1.5, FreezePoint: -0.4, WaterDepth: 0.3, Condition: 12})
			v, errs := c.ReadWeather()
			if len(errs) > 0 {
				t.Fatal(errs)
			}
			for k, want := range map[string]any{"wind_speed": 5.4, "wind_direction": 270.0, "wind_gust": 9.1,
				"temperature": -3.2, "dewpoint": -4.0, "humidity": 93.0, "pressure": 1008.4, "visibility": 800.0,
				"precipitation": true, "precipitation_rate": 1.8, "precipitation_type": "snow_slight",
				"pavement1.surface_temperature": -1.5, "pavement1.freeze_point": -0.4, "pavement1.water_depth": 0.3,
				"pavement1.condition": "ice"} {
				if v[k] != want {
					t.Errorf("%s = %v, want %v", k, v[k], want)
				}
			}
			// Error codes are left out, and light, variable wind has no direction.
			s.Set(essTemp+".2.1.3.1", 1001)
			s.Set(essPressure+".7.1", 65535)
			s.Set(essWind+".7.1", 0)
			v, _ = c.ReadWeather()
			for _, k := range []string{"temperature", "pressure", "wind_direction"} {
				if x, ok := v[k]; ok {
					t.Errorf("%s = %v, want nothing", k, x)
				}
			}
		})
	}
}

// Stations from before the sensor tables have single objects.
func TestOldWeather(t *testing.T) {
	s, c := device(t, "1")
	s.Set(ess+".2.4.2.0", 31)
	s.Set(ess+".2.4.1.0", 90)
	s.Set(oldPrecip+".3.0", 55)
	s.Set(oldHeight+".4.0", 10132)
	s.Set(ess+".2.9.1.0", 1)
	s.Set(pavementOld+".1", 7)
	v, errs := c.ReadWeather()
	if len(errs) > 0 || v["wind_speed"] != 3.1 || v["wind_direction"] != 90.0 || v["humidity"] != 55.0 ||
		v["pressure"] != 1013.2 || v["pavement1.condition"] != "ice_warning" {
		t.Fatalf("%v %v", v, errs)
	}
}

func TestWrongKindAndNoAnswer(t *testing.T) {
	s, c := device(t, "1")
	s.AddZone(1, time.Minute)
	if _, errs := c.ReadSign(); len(errs) != 1 || !strings.Contains(errs[0].Error(), "not a message sign") {
		t.Errorf("%v", errs)
	}
	if _, errs := c.ReadWeather(); len(errs) != 1 || !strings.Contains(errs[0].Error(), "no weather") {
		t.Errorf("%v", errs)
	}
	off := NewClient(Options{Address: "127.0.0.1:9", Timeout: 100 * time.Millisecond})
	defer off.Close()
	if _, errs := off.ReadSign(); len(errs) != 1 {
		t.Errorf("no device: %v", errs)
	}
}

func TestOptions(t *testing.T) {
	good := []Options{{Address: "10.0.0.1"}, {Address: "sign.example:1161", Version: "2c", Community: "x"},
		{Address: "fd00::1"}, {Address: "h", Version: "3", Username: "u"},
		{Address: "h", Version: "3", Username: "u", AuthProtocol: "sha256", AuthPassword: "longenough", PrivPassword: "longenough"}}
	for _, o := range good {
		if err := o.Check(); err != nil {
			t.Errorf("%+v: %v", o, err)
		}
	}
	bad := []Options{{}, {Address: "h:0"}, {Address: "h", Version: "4"}, {Address: "h", Username: "u"},
		{Address: "h", Version: "3"}, {Address: "h", Version: "3", Username: "u", Community: "x"},
		{Address: "h", Version: "3", Username: "u", PrivPassword: "longenough"},
		{Address: "h", Version: "3", Username: "u", AuthPassword: "short"},
		{Address: "h", Version: "3", Username: "u", AuthProtocol: "ROT13", AuthPassword: "longenough"}}
	for _, o := range bad {
		if o.Check() == nil {
			t.Errorf("accepted %+v", o)
		}
	}
}
