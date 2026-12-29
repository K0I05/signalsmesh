package edge

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// signed adds the checksum to a message.
func signed(body string) string { return fmt.Sprintf("%s %04X", body, crcCCITT(body)) }

func TestCS125Checksum(t *testing.T) {
	// The commands and checksums that the maker's manual lists.
	for id, want := range []string{"3A3B", "0D0B", "545B", "636B", "E6FB", "D1CB", "889B", "BFAB", "939A", "A4AA"} {
		if got := cs125Poll(id); got != fmt.Sprintf("POLL:%d:0:%s:\r\n", id, want) {
			t.Errorf("poll %d: %q", id, got)
		}
	}
}

func TestParseCS125(t *testing.T) {
	const quiet = " 0 0 0 0 0 0 0 0 0 0 0 0 0 0"
	for _, c := range []struct {
		what, msg string
		want      map[string]any
	}{
		// Two samples of the manual, with its checksums.
		{"full SYNOP", "5 0 0 12 20880 M 1" + quiet + " 0 0.00 0 24.1 -99 CAFA", map[string]any{
			"sensor_status": 0.0, "sensor_faults": "none", "visibility": 20880.0, "particles": 0.0, "precipitation_rate": 0.0, "temperature": 24.1,
			"weather_code": 0.0, "weather": "clear", "precipitation_type": "none", "precipitation": false}},
		{"generic full", "11 0 0 12 21342 M 1" + quiet + " 0 0.00 0 0 NSW 24.3 -99 9AD6", map[string]any{
			"sensor_status": 0.0, "sensor_faults": "none", "visibility": 21342.0, "particles": 0.0, "precipitation_rate": 0.0, "temperature": 24.3,
			"weather_code": 0.0, "weather_metar": "NSW", "weather": "clear", "precipitation_type": "none", "precipitation": false}},
		{"METAR, no outside sensor, dirty", signed("8 9 2 60 150 M 1 0 1 0 3 0 0 0 0 0 3 0 0 0 0 54 4.5 65 FZRA -99 91"), map[string]any{
			"sensor_status": 2.0, "sensor_faults": "light source lens dirty", "visibility": 150.0, "particles": 54.0, "precipitation_rate": 4.5, "humidity": 91.0,
			"weather_code": 65.0, "weather_metar": "FZRA", "weather": "freezing_rain_moderate", "precipitation_type": "frozen_moderate", "precipitation": true}},
		{"just switched on", signed("4 1 0 60 900 M 0 0 -99 -99 10 -3.5 -99"), map[string]any{
			"sensor_status": 0.0, "visibility": 900.0, "temperature": -3.5, "weather_code": 10.0, "weather": "mist", "precipitation_type": "none", "precipitation": false}},
		{"basic", signed("3 0 0 1000 F 30"), map[string]any{
			"sensor_status": 0.0, "visibility": 305.0, "weather_code": 30.0, "weather": "fog", "precipitation_type": "none", "precipitation": false}},
		{"visibility alone", signed("2 0 3 10 800 M 1 0 0 1 0 0 0 0 0 0 0 0 0"), map[string]any{
			"sensor_status": 3.0, "sensor_faults": "light source too weak", "visibility": 800.0}},
	} {
		got, err := parseCS125(c.msg)
		if err != nil || !maps.Equal(got, c.want) {
			t.Errorf("%s: %v\n got %v\nwant %v", c.what, err, got, c.want)
		}
	}
	for what, msg := range map[string]string{
		"checksum":       "5 0 0 12 2088 M 1" + quiet + " 0 0.00 0 24.1 -99 CAFA",
		"short":          signed("5 0 0 12 20880 M 1 0 0"),
		"other message":  signed("14 0 0 4 2192 M 1 1.66"),
		"unit":           signed("3 0 0 1000 K 30"),
		"not a number":   signed("3 0 0 NaN M 30"),
		"empty":          "",
		"nothing before": " CAFA",
	} {
		if got, err := parseCS125(msg); err == nil {
			t.Errorf("%s was taken: %v", what, got)
		}
	}
}

// fakeCS125 is a line behind a converter: answer makes what comes back for
// each command.
func fakeCS125(t *testing.T, answer func(cmd string, out io.Writer), begin func(out io.Writer)) (string, *atomic.Int32) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var conns atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			if begin != nil {
				go begin(c)
			}
			go func() {
				defer c.Close()
				for r := bufio.NewScanner(c); r.Scan(); {
					answer(r.Text(), c)
				}
			}()
		}
	}()
	return ln.Addr().String(), &conns
}

func oneSensor(t *testing.T, spec string) *Config {
	t.Helper()
	if err := CheckDevice("sensors", "s", json.RawMessage(spec)); err != nil {
		t.Fatal(err)
	}
	c, err := oneDevice(&Config{Server: "http://server", DataDir: t.TempDir()}, "sensors", "s", "tok", json.RawMessage(spec))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSensorPolled(t *testing.T) {
	addr, conns := fakeCS125(t, func(cmd string, out io.Writer) {
		for id, v := range map[int]string{0: "1200", 3: "90"} {
			if cmd == strings.TrimSpace(cs125Poll(id)) {
				msg := "\x02" + signed(fmt.Sprintf("3 %d 0 %s M 30", id, v)) + "\x03\r\n"
				io.WriteString(out, msg[:9]) // in two pieces
				time.Sleep(5 * time.Millisecond)
				io.WriteString(out, msg[9:])
			}
		}
	}, nil)
	read := func(id int) (map[string]any, []error) {
		s := OpenSources(oneSensor(t, fmt.Sprintf(`{"kind":"cs125","address":%q,"id":%d,"timeout":"200ms"}`, addr, id)))[0]
		t.Cleanup(s.Close)
		return s.Read()
	}
	for id, want := range map[int]float64{0: 1200, 3: 90} {
		if v, errs := read(id); len(errs) > 0 || v["visibility"] != want {
			t.Errorf("sensor %d: %v %v", id, v, errs)
		}
	}
	if n := conns.Load(); n != 1 {
		t.Errorf("%d connections for one line", n)
	}
	if _, errs := read(5); len(errs) != 1 || !strings.Contains(errs[0].Error(), "no answer from the sensor with the ID 5") {
		t.Error(errs)
	}
	// The line works again after that.
	if v, errs := read(0); len(errs) > 0 || v["visibility"] != 1200.0 {
		t.Error(v, errs)
	}
}

func TestSensorSendsByItself(t *testing.T) {
	addr, _ := fakeCS125(t, func(string, io.Writer) {}, func(out io.Writer) {
		io.WriteString(out, "0 M 30 AB12\x03\r\n") // the end of one that began before
		for i := range 50 {
			time.Sleep(20 * time.Millisecond)
			fmt.Fprintf(out, "\x02%s\x03\r\n", signed(fmt.Sprintf("3 0 0 %d M 30", 100+i)))
		}
	})
	// Without listen it asks in vain, and takes what came meanwhile.
	for _, spec := range []string{`{"kind":"cs125","address":%q,"timeout":"300ms","listen":true}`, `{"kind":"cs125","address":%q,"timeout":"300ms"}`} {
		s := OpenSources(oneSensor(t, fmt.Sprintf(spec, addr)))[0]
		var last any
		for range 3 {
			v, errs := s.Read()
			if len(errs) > 0 || v["visibility"] == nil || v["visibility"] == last {
				t.Errorf("%s: %v %v", spec, v, errs)
			}
			last = v["visibility"]
		}
		s.Close()
	}
}

func TestSensorWrongSpeed(t *testing.T) {
	addr, _ := fakeCS125(t, func(_ string, out io.Writer) { io.WriteString(out, "\xf8\x80x\xfe") }, nil)
	s := OpenSources(oneSensor(t, fmt.Sprintf(`{"kind":"cs125","address":%q,"timeout":"100ms"}`, addr)))[0]
	defer s.Close()
	if _, errs := s.Read(); len(errs) != 1 || !strings.Contains(errs[0].Error(), "speed of the line") {
		t.Error(errs)
	}
}

func TestSensorConfig(t *testing.T) {
	for spec, want := range map[string]string{
		`{"kind":"cs125"}`: "needs port",
		`{"kind":"cs125","port":"COM3","address":"a:1"}`:                  "needs port",
		`{"kind":"pwd22","port":"COM3"}`:                                  "kind must be",
		`{"kind":"cs125","port":"/etc/passwd"}`:                           "port must be like",
		`{"kind":"cs125","port":"/dev/tty/../sda"}`:                       "port must be like",
		`{"kind":"cs125","port":"COM3","baud":300}`:                       "baud must be",
		`{"kind":"cs125","address":"10.0.0.5:4001","baud":9600}`:          "speed of its own",
		`{"kind":"cs125","address":"10.0.0.5"}`:                           "host:port",
		`{"kind":"cs125","port":"/dev/ttyUSB0","id":10}`:                  "id must be",
		`{"kind":"cs125","port":"/dev/serial/by-id/usb-FTDI_A1-if00"}`:    "",
		`{"kind":"cs125","port":"/dev/ttyUSB0","baud":9600,"every":"1m"}`: "",
	} {
		err := CheckDevice("sensors", "s", json.RawMessage(spec))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v", spec, err)
		}
	}
	two := "server: http://s\nsensors:\n- {name: a, kind: cs125, port: COM3, token: x}\n- {name: b, kind: cs125, port: COM3, token: y%s}\n"
	for more, want := range map[string]string{"": "has the id 0 too", ", id: 1, baud: 9600": "another speed", ", id: 1": ""} {
		_, err := ParseConfig([]byte(fmt.Sprintf(two, more)))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: %v", more, err)
		}
	}
}
