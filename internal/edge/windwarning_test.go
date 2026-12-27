package edge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/K0I05/its-simulators/sim/dmssim"
	"github.com/K0I05/signalsmesh/internal/beaconsim"
	"github.com/K0I05/signalsmesh/internal/ntcip"
)

// windSteps runs the decision alone, one period after another.
type windSteps struct {
	t      *testing.T
	cfg    *WindWarning
	st     windState
	at     time.Time
	values map[string]any
	ended  map[string]any
}

func newWindSteps(t *testing.T) *windSteps {
	cfg := &WindWarning{Stations: []string{"a", "b"}, Every: Duration(5 * time.Minute), Threshold: 70, Hold: Duration(30 * time.Minute), BlankAfter: 5}
	return &windSteps{t: t, cfg: cfg, st: windState{Stations: map[string]*windMemory{"a": {}, "b": {}}}, at: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
}

func gustOf(n int64) windReading { return windReading{Wind: ntcip.Wind{Gust: &n}} }

var silent = windReading{err: errors.New("timeout")}

// next is a period, and what must come of it: the signs' text and the beacons.
func (s *windSteps) next(a, b windReading, text string, flash bool) {
	s.t.Helper()
	s.at = s.at.Add(5 * time.Minute)
	s.again(a, b, text, flash)
}

func (s *windSteps) again(a, b windReading, text string, flash bool) {
	s.t.Helper()
	s.values, s.ended = s.cfg.step(&s.st, s.at, []windReading{a, b})
	if got := s.st.Shown; got != (windOutput{text, flash}) {
		s.t.Fatalf("%s: shown %+v, want %q %v", s.at.Format("15:04"), got, text, flash)
	}
	// A restart after any period changes nothing.
	raw, _ := json.Marshal(s.st)
	s.st = windState{}
	if err := json.Unmarshal(raw, &s.st); err != nil {
		s.t.Fatal(err)
	}
}

func (s *windSteps) want(k string, v any) {
	s.t.Helper()
	if got := s.values[k]; got != v {
		s.t.Errorf("%s = %v, want %v", k, got, v)
	}
}

func (s *windSteps) result(start, minutes, maximum any, stations, result string) {
	s.t.Helper()
	if s.ended == nil {
		s.t.Fatal("no event ended")
	}
	if got := fmt.Sprint(s.ended["event.start"], s.ended["event.minutes"], s.ended["event.max_gust"], s.ended["event.stations"], s.ended["event.result"]); got != fmt.Sprint(start, minutes, maximum, stations, result) {
		s.t.Errorf("event %s", got)
	}
}

func TestWindUnits(t *testing.T) {
	for raw, want := range map[int64]int{0: 0, 1: 0, 2: 1, 193: 69, 194: 70, 972: 350} {
		if got := kmh(raw); got != want {
			t.Errorf("%d is %d km/h, want %d", raw, got, want)
		}
	}
}

func TestWindEvent(t *testing.T) {
	s := newWindSteps(t)
	s.next(gustOf(0), gustOf(0), "  0", false)
	s.next(gustOf(22), gustOf(80), " 29", false)
	s.want("governing_station", "b")
	s.next(gustOf(193), gustOf(10), " 69", false) // 69.48
	s.next(gustOf(194), gustOf(10), " 70", true)  // 69.84
	s.want("governing_station", "a")
	s.want("high_wind", true)
	for range 5 { // 25 minutes below
		s.next(gustOf(100), gustOf(50), " 36", true)
	}
	s.next(gustOf(100), gustOf(342), "123", true) // the other station starts the hold anew
	for range 5 {
		s.next(gustOf(100), gustOf(50), " 36", true)
	}
	s.next(gustOf(100), gustOf(50), " 36", false) // 30 minutes after the last
	s.result("2026-03-01T12:20:00Z", 60, 123, "a, b", "ended")
	s.want("wind_state", "clear")
	// At exactly the threshold when the hold is over, it goes on.
	s.next(gustOf(194), silent, " 70", true)
	for range 5 {
		s.next(gustOf(0), gustOf(0), "  0", true)
	}
	s.next(gustOf(0), gustOf(194), " 70", true)
}

func TestWindOneStation(t *testing.T) {
	s := newWindSteps(t)
	average, code := int64(120), int64(ntcip.NoWind)
	low := gustOf(110)
	low.Average = &average
	noAverage := gustOf(110)
	noAverage.Average = &code
	for _, c := range []struct {
		reading windReading
		why     string
	}{{silent, "no answer: timeout"}, {gustOf(65535), "65535"}, {gustOf(973), "out of range"}, {low, "below the average"}, {windReading{}, "no gust reading"}} {
		s.next(c.reading, gustOf(200), " 72", true)
		s.want("degraded", true)
		s.want("system_error", false)
		s.want("station1.valid", false)
		s.want("station2.valid", true)
		if why, _ := s.values["station1.reason"].(string); !strings.Contains(why, c.why) {
			t.Errorf("reason %q, want %q", why, c.why)
		}
	}
	// A bad reading can't raise the value, though it may be the highest.
	s.next(gustOf(5000), gustOf(100), " 36", true)
	s.next(noAverage, gustOf(100), " 40", true)
	s.want("degraded", false)
	// A missing direction leaves the gust usable.
	heading := int64(ntcip.NoHeading)
	r := gustOf(150)
	r.GustDirection = &heading
	s.next(r, gustOf(100), " 54", true)
	if _, ok := s.values["station1.direction"]; ok {
		t.Error("the code for no direction was reported as one")
	}
}

func TestWindNoStation(t *testing.T) {
	s := newWindSteps(t)
	s.next(gustOf(300), gustOf(0), "108", true)
	for i := range 4 {
		s.next(silent, gustOf(65535), "---", true) // beacons as they were
		s.want("system_error", true)
		s.want("fault_periods", i+1)
		s.want("wind_state", "no_data")
	}
	s.next(silent, silent, "", false)
	s.want("blanked", true)
	s.result("2026-03-01T12:05:00Z", 25, 108, "a", "terminated: system error")
	s.next(silent, silent, "", false)
	if s.ended != nil {
		t.Error("ended twice")
	}
	// Back at once, with a new event.
	s.next(silent, gustOf(194), " 70", true)
	s.want("fault_periods", 0)
	s.want("system_error", false)

	// The hold runs out while nothing answers: that alone ends nothing.
	for range 4 {
		s.next(gustOf(0), gustOf(0), "  0", true)
	}
	for range 4 {
		s.next(silent, silent, "---", true)
	}
	s.next(silent, gustOf(100), " 36", false)
	s.result("2026-03-01T12:40:00Z", 45, 70, "b", "ended")

	// Without an event the beacons stay dark behind ---.
	s.next(silent, silent, "---", false)
}

func TestWindAfterAnOutage(t *testing.T) {
	s := newWindSteps(t)
	s.next(gustOf(300), gustOf(0), "108", true)
	s.at = s.at.Add(15 * time.Minute) // two periods missed
	s.again(silent, silent, "---", true)
	s.want("fault_periods", 3)
	s.at = s.at.Add(3 * time.Hour)
	s.again(gustOf(100), gustOf(0), " 36", false)
	// It is over when signs and beacons went dark, not when it was noticed.
	s.result("2026-03-01T12:05:00Z", 25, 108, "a", "terminated: system error")
	s.again(gustOf(300), gustOf(0), "108", true)
	s.at = s.at.Add(3 * time.Hour)
	s.again(gustOf(300), gustOf(0), "108", true) // two events, not one of three hours
	if s.ended == nil || s.st.Event.Start != s.at {
		t.Error("the event went on through the outage")
	}
}

func TestWindMaintenance(t *testing.T) {
	s := newWindSteps(t)
	s.next(gustOf(300), gustOf(0), "108", true)
	s.st.Stations["a"].Off = true
	s.next(gustOf(300), gustOf(100), " 36", true)
	s.want("degraded", false) // on purpose
	s.st.Stations["b"].Off = true
	s.next(gustOf(300), gustOf(300), "", false)
	s.want("system_error", false)
	s.want("wind_state", "off")
	s.result("2026-03-01T12:05:00Z", 10, 108, "a", "terminated: every station was switched off")
}

func TestWindStuck(t *testing.T) {
	s := newWindSteps(t)
	s.cfg.StuckAfter = 6
	for range 6 {
		s.next(gustOf(100), gustOf(0), " 36", false)
	}
	s.want("station2.suspect", true) // still valid
	s.want("station2.valid", true)
	s.next(gustOf(100), gustOf(0), "  0", false)
	s.want("station1.valid", false)
	s.next(gustOf(101), gustOf(0), " 36", false)
}

func TestWindChoices(t *testing.T) {
	s := newWindSteps(t)
	s.cfg.LeaveOutFrozen = true
	for range 6 {
		s.next(gustOf(100), gustOf(0), " 36", false)
	}
	s.want("station2.suspect", true)
	s.want("station2.valid", false)
	s.want("degraded", true)
	s.want("suspect_stations", 1)
	s.next(silent, gustOf(0), "---", false) // a frozen 0 is no reading
	s.next(gustOf(10), gustOf(0), "  4", false)
	s.want("station2.valid", true) // calm everywhere
	for range 6 {
		s.next(gustOf(100), gustOf(0), " 36", false)
	}
	s.next(silent, gustOf(3), "  1", false) // it moves again

	s = newWindSteps(t)
	s.cfg.NeedDirection = true
	none, north := int64(ntcip.NoHeading), int64(0)
	a, b := gustOf(300), gustOf(100)
	a.GustDirection, b.GustDirection = &none, &north
	s.next(a, b, " 36", false)
	s.want("station1.valid", false)
}

// ---- with simulated equipment ----

type windSite struct {
	t        *testing.T
	stations []*ntcip.Server
	signs    []*dmssim.Sign
	beacons  []*beaconsim.Beacon
	cfg      *Config
	agent    *Agent
	now      time.Time
}

const (
	oidGust    = "1.3.6.1.4.1.1206.4.2.5.1.11.41.0"
	oidGustDir = "1.3.6.1.4.1.1206.4.2.5.1.11.43.0"
	oidAverage = "1.3.6.1.4.1.1206.4.2.5.1.11.2.0"
)

func newWindSite(t *testing.T) *windSite {
	s := &windSite{t: t, now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	var ntcips, beacons strings.Builder
	for i := range 2 {
		d := &ntcip.Server{}
		if err := d.Listen("127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		s.stations = append(s.stations, d)
		fmt.Fprintf(&ntcips, "  - {name: ess-%d, kind: weather, address: %q, token: ess%d, timeout: 200ms}\n", i+1, d.Addr(), i)

		sign, err := dmssim.New(dmssim.Config{Width: 30, Height: 10, ValidateTime: time.Millisecond, Version: i + 1})
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go sign.Serve(t.Context(), conn)
		s.signs = append(s.signs, sign)
		fmt.Fprintf(&ntcips, "  - {name: sign-%d, kind: sign, address: %q, token: sign%d, timeout: 300ms, writable: true}\n", i+1, conn.LocalAddr(), i)

		b, err := beaconsim.New(beaconsim.Config{})
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(b.Handler())
		t.Cleanup(srv.Close)
		s.beacons = append(s.beacons, b)
		fmt.Fprintf(&beacons, `  - name: beacon-%d
    token: beacon%d
    writable: true
    timeout: 300ms
    confirmWithin: 300ms
    switchOn: {url: "%[3]s/api/beacon", body: '{"state": "on", "seconds": {{seconds}}}'}
    switchOff: {url: "%[3]s/api/beacon", body: '{"state": "off"}'}
    status: {url: "%[3]s/api/beacon", value: beacon.state}
`, i+1, i, srv.URL)
	}
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://127.0.0.1:1
dataDir: %q
ntcip:
%sbeacons:
%swindWarnings:
  - {name: test-road, token: w, stations: [ess-1, ess-2], signs: [sign-1, sign-2], beacons: [beacon-1, beacon-2]}
`, t.TempDir(), ntcips.String(), beacons.String())))
	if err != nil {
		t.Fatal(err)
	}
	s.cfg = cfg
	s.gust(0, 30)
	s.gust(1, 30)
	s.start()
	t.Cleanup(func() { s.agent.Close() })
	return s
}

func (s *windSite) start() {
	a, err := New(s.cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		s.t.Fatal(err)
	}
	a.SetClock(func() time.Time { return s.now })
	a.winds[0].pause = 0
	s.agent = a
}

func (s *windSite) gust(i, tenths int) {
	s.stations[i].Set(oidGust, tenths)
	s.stations[i].Set(oidGustDir, 270)
	s.stations[i].Set(oidAverage, min(tenths, 20))
}

// pass lets some minutes go by, for the signs too.
func (s *windSite) pass(minutes int) {
	s.now = s.now.Add(time.Duration(minutes) * time.Minute)
	for _, sign := range s.signs {
		if err := sign.Do(dmssim.Action{Do: "skip", Value: minutes}); err != nil {
			s.t.Fatal(err)
		}
	}
	for _, ps := range s.agent.polls {
		if _, ok := ps.src.(Tender); ok {
			s.agent.Tend(ps)
		}
	}
}

// period is the next one, with everything told.
func (s *windSite) period() {
	s.pass(5)
	w := s.agent.winds[0]
	w.resume()
	if !w.due(s.now) {
		s.t.Fatal("not due")
	}
	w.evaluate(s.t.Context())
	s.tend()
}

func (s *windSite) tend() {
	for _, d := range slices.Clone(s.agent.winds[0].devices) {
		s.agent.winds[0].tend(d)
	}
}

func (s *windSite) expect(multi string, flash bool) {
	s.t.Helper()
	for i := range 2 {
		if got := s.signs[i].State().Multi; got != multi {
			s.t.Errorf("sign %d shows %q, want %q", i+1, got, multi)
		}
		if got := s.beacons[i].State().Flashing; got != flash {
			s.t.Errorf("beacon %d flashes: %v", i+1, got)
		}
	}
}

func (s *windSite) command(stream, value string) error {
	return s.agent.winds[0].execute(command{Name: "write", Params: json.RawMessage(fmt.Sprintf(`{"stream": %q, "value": %s}`, stream, value))})
}

// last is the newest report of each stream.
func (s *windSite) last() map[string]any {
	lines, _, err := s.agent.winds[0].qs.q.Peek(10000)
	if err != nil {
		s.t.Fatal(err)
	}
	out := map[string]any{}
	for _, l := range lines {
		var x struct{ Values map[string]any }
		if err := json.Unmarshal(l, &x); err != nil {
			s.t.Fatal(err)
		}
		for k, v := range x.Values {
			out[k] = v
		}
	}
	return out
}

func TestWindSite(t *testing.T) {
	s := newWindSite(t)
	s.period()
	s.expect("[jl4] 11", false)
	s.gust(1, 194)
	s.period()
	s.expect("[jl4] 70", true)
	if left := s.signs[0].State().MinutesLeft; left != 20 {
		t.Errorf("the message lasts %d minutes", left)
	}
	v := s.last()
	for k, want := range map[string]any{"wind_state": "high_wind", "gust": 70.0, "governing_station": "ess-2", "station2.direction": 270.0,
		"signs_confirmed": 2.0, "beacons_confirmed": 2.0, "sign_error": "", "station1.gust": 11.0} {
		if v[k] != want {
			t.Errorf("%s = %v, want %v", k, v[k], want)
		}
	}

	// A restart in the middle of an event.
	s.agent.Close()
	s.start()
	if s.agent.winds[0].due(s.now) {
		t.Error("a restart must not add a period")
	}
	s.gust(1, 30)
	s.period()
	s.expect("[jl4] 11", true)

	// Both stations gone: --- with the beacons kept up past the 20 minutes
	// that they were first told, then dark.
	s.stations[0].Remove(oidGust)
	s.gust(1, 65535)
	for range 4 {
		s.period()
		s.expect("[jl4]---", true)
	}
	s.period()
	s.expect("", false)

	// A station that comes back is seen at once.
	s.gust(0, 250)
	s.period()
	s.expect("[jl4] 90", true)

	// The edge node stops: everything goes dark by itself.
	s.pass(21)
	for i, sign := range s.signs {
		if got := sign.State().Multi; got != "" {
			t.Errorf("sign %d still shows %q", i+1, got)
		}
	}
}

func TestWindSiteFailures(t *testing.T) {
	s := newWindSite(t)
	s.gust(0, 200)
	s.period()
	s.expect("[jl4] 72", true)

	// A sign and a beacon fail; the others don't notice.
	s.signs[0].Do(dmssim.Action{Do: "communications"})
	if err := s.beacons[1].Do(beaconsim.Action{Do: "lamps", Text: beaconsim.LampsOut}); err != nil {
		t.Fatal(err)
	}
	s.gust(0, 100)
	for range 6 {
		s.period()
	}
	if got := s.signs[1].State().Multi; got != "[jl4] 36" {
		t.Errorf("the working sign shows %q", got)
	}
	v := s.last()
	if v["signs_confirmed"] != 1.0 || v["signs_failed"] != 1.0 || !strings.Contains(fmt.Sprint(v["sign_error"]), "sign-1") {
		t.Errorf("signs: %v confirmed, %v failed, %v", v["signs_confirmed"], v["signs_failed"], v["sign_error"])
	}
	if v["beacons_failed"] != 0.0 { // the event is over, and dark is right
		t.Errorf("beacons: %v failed, %v", v["beacons_failed"], v["beacon_error"])
	}
	s.signs[0].Do(dmssim.Action{Do: "communications", On: true})
	s.beacons[1].Do(beaconsim.Action{Do: "lamps", Text: beaconsim.LampsWork})
	s.period()
	s.expect("[jl4] 36", false)
	if v := s.last(); v["signs_failed"] != 0.0 || v["sign_error"] != "" {
		t.Errorf("not recovered: %v", v["sign_error"])
	}

	// A message that someone puts up stays, and is no failure.
	if err := s.agent.polls["sign-1"].src.Write("message", json.RawMessage(`{"text": "SHUT", "minutes": 600}`)); err != nil {
		t.Fatal(err)
	}
	for range 6 {
		s.period()
	}
	if got := s.signs[0].State().Multi; got != "SHUT" {
		t.Errorf("sign 1 shows %q", got)
	}
	if v := s.last(); v["signs_failed"] != 0.0 || v["signs_outranked"] != 1.0 {
		t.Errorf("signs: %v failed, %v outranked", v["signs_failed"], v["signs_outranked"])
	}
	s.agent.polls["sign-1"].src.Write("message", json.RawMessage(`null`))
	s.period()
	s.expect("[jl4] 36", false)
}

func TestWindCommands(t *testing.T) {
	s := newWindSite(t)
	s.gust(0, 300)
	s.period()
	s.expect("[jl4]108", true)
	if err := s.command("paused", "30"); err != nil {
		t.Fatal(err)
	}
	s.tend()
	s.expect("", false)
	s.period()
	s.expect("", false)
	if v := s.last(); v["paused"] != true || v["wind_state"] != "high_wind" {
		t.Errorf("paused %v, state %v", v["paused"], v["wind_state"])
	}
	if err := s.command("paused", "0"); err != nil {
		t.Fatal(err)
	}
	s.tend()
	s.expect("[jl4]108", true)

	if err := s.command("station1.enabled", "false"); err != nil {
		t.Fatal(err)
	}
	s.period()
	s.expect("[jl4] 11", true)
	if v := s.last(); v["station1.enabled"] != false || v["degraded"] != false {
		t.Errorf("enabled %v, degraded %v", v["station1.enabled"], v["degraded"])
	}
	for stream, value := range map[string]string{"station3.enabled": "true", "station1.enabled": "null", "paused": "null", "gust": "1", "station01.enabled": "true"} {
		if err := s.command(stream, value); err == nil {
			t.Errorf("%s: %s was taken", stream, value)
		}
	}
}

func TestWindConfig(t *testing.T) {
	const base = `
server: http://localhost
ntcip:
  - {name: a, kind: weather, address: "10.0.0.1", token: a}
  - {name: s, kind: sign, address: "10.0.0.2", token: s, writable: true}
  - {name: ro, kind: sign, address: "10.0.0.3", token: ro}
  - {name: d, kind: detector, address: "10.0.0.4", token: d}
queueWarnings:
  - {name: q, token: q, detectors: [{name: d, zones: [1]}], signs: [{name: s}], watchOnly: %s}
windWarnings:
  - {name: w, token: w, %s}
`
	for rule, want := range map[string]string{
		"stations: [a], signs: [s]":                                    "",
		"stations: [a], watchOnly: true":                               "",
		"stations: [a], signs: [ro], watchOnly: true":                  "",
		"stations: [a], signs: [s], every: 1m":                         "",
		"stations: [a]":                                                "needs signs",
		"threshold: 80":                                                "", // the rest comes from the server
		"stations: [], signs: [s]":                                     "stations",
		"stations: [s], signs: [s]":                                    "no ntcip weather station",
		"stations: [a, a], signs: [s]":                                 "twice",
		"stations: [a], signs: [ro]":                                   "writable",
		"stations: [a], signs: [s], beacons: [x]":                      "no beacon",
		"stations: [a], signs: [s], minutes: 30":                       "minutes",
		"stations: [a], signs: [s], minutes: 5":                        "minutes",
		"stations: [a], signs: [s], hold: 1m":                          "hold",
		"stations: [a], signs: [s], every: 10s":                        "every",
		"stations: [a], signs: [s], threshold: 400":                    "threshold",
		"stations: [a], signs: [s], minutes: 10, every: 2m, hold: 10m": "",
	} {
		_, err := ParseConfig([]byte(fmt.Sprintf(base, "true", rule)))
		if (want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", rule, err, want)
		}
	}
	if _, err := ParseConfig([]byte(fmt.Sprintf(base, "false", "stations: [a], signs: [s]"))); err == nil || !strings.Contains(err.Error(), "another rule") {
		t.Errorf("a shared sign: %v", err)
	}
	cfg, err := ParseConfig([]byte(fmt.Sprintf(base, "true", "stations: [a], signs: [s]")))
	if err != nil {
		t.Fatal(err)
	}
	if w := cfg.WindWarnings[0]; w.Minutes != 20 || w.Threshold != 70 || w.BlankAfter != 5 || time.Duration(w.Hold) != 30*time.Minute {
		t.Errorf("defaults: %+v", w)
	}
}

// The example configurations must stay valid.
func TestExampleConfigs(t *testing.T) {
	for _, name := range []string{"high-wind", "corridor", "edge"} {
		if _, err := LoadConfig("../../deploy/edge/" + name + ".example.yaml"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// told returns what the rule tells the server about itself.
func (s *windSite) told(rule int) (info struct {
	Settings                 map[string]any
	Changed                  []string
	Problem                  string
	Stations, Signs, Beacons []struct{ Name, UsedBy string }
}) {
	s.t.Helper()
	s.agent.mu.Lock()
	defer s.agent.mu.Unlock()
	if err := json.Unmarshal(s.agent.winds[rule].info.attrs["wind"], &info); err != nil {
		s.t.Fatal(err)
	}
	return info
}

func TestWindSettings(t *testing.T) {
	s := newWindSite(t)
	s.gust(0, 150) // 54
	s.period()
	s.expect("[jl4] 54", false)

	// A lower limit works at once.
	if err := s.command("settings", `{"threshold": 50, "every": "2m", "hold": "10m"}`); err != nil {
		t.Fatal(err)
	}
	w := s.agent.winds[0]
	if !w.due(s.now) {
		t.Fatal("new settings must start a period")
	}
	w.evaluate(t.Context())
	s.tend()
	s.expect("[jl4] 54", true)
	if left := s.signs[0].State().MinutesLeft; left != 8 {
		t.Errorf("the message lasts %d minutes, want 4 periods of 2", left)
	}
	info := s.told(0)
	if info.Settings["threshold"] != 50.0 || info.Settings["every"] != "2m" || info.Settings["token"] != nil || !slices.Equal(info.Changed, []string{"every", "hold", "threshold"}) {
		t.Errorf("told: %+v", info)
	}

	// What can't be is refused as a whole.
	for value, want := range map[string]string{
		`{"threshold": 60, "every": "1h"}`: "every", `{"signs": ["sign-9"]}`: "sign-9", `{"token": "x"}`: "no setting", `{"threshold": "x"}`: "can't be",
		`{"minutes": 60}`: "minutes", `{"stations": []}`: "stations", `7`: "object", `{}`: "object", `{"signs": ["sign-1", "sign-1"]}`: "twice",
	} {
		if err := s.command("settings", value); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", value, err, want)
		}
	}
	if w.cfg.Threshold != 50 {
		t.Error("a refused change was used")
	}

	// A sign and a beacon that are taken out go dark; the others go on.
	if err := s.command("settings", `{"signs": ["sign-2"], "beacons": ["beacon-1"], "stations": ["ess-1"]}`); err != nil {
		t.Fatal(err)
	}
	w.evaluate(t.Context())
	s.tend()
	if a, b := s.signs[0].State().Multi, s.signs[1].State().Multi; a != "" || b != "[jl4] 54" {
		t.Errorf("signs show %q and %q", a, b)
	}
	if a, b := s.beacons[0].State().Flashing, s.beacons[1].State().Flashing; !a || b {
		t.Errorf("beacons flash: %v %v", a, b)
	}
	if len(w.devices) != 2 || s.last()["signs_confirmed"] != 1.0 {
		t.Errorf("%d devices, %v signs", len(w.devices), s.last()["signs_confirmed"])
	}

	// They survive a restart, and the file comes back with null.
	s.agent.Close()
	s.start()
	w = s.agent.winds[0]
	if w.cfg.Threshold != 50 || len(w.devices) != 2 || w.st.Event == nil {
		t.Errorf("after a restart: %+v", w.cfg)
	}
	if err := s.command("settings", `{"threshold": null}`); err != nil || w.cfg.Threshold != 70 || len(w.cfg.Signs) != 1 {
		t.Errorf("threshold %d, %v", w.cfg.Threshold, err)
	}
	if err := s.command("settings", "null"); err != nil || len(w.devices) != 4 || time.Duration(w.cfg.Every) != 5*time.Minute {
		t.Errorf("%v: %+v", err, w.cfg)
	}
}

func TestWindSecondSite(t *testing.T) {
	s := newWindSite(t)
	s.agent.Close()
	// Only a name and a token in the file.
	s.cfg.WindWarnings = nil
	s.cfg.windFile = append(s.cfg.windFile, WindWarning{RuleBase: RuleBase{Name: "bridge", Token: "w2"}})
	s.start()
	first, second := s.agent.winds[0], s.agent.winds[1]
	second.pause = 0
	second.evaluate(t.Context())
	if got := second.status(s.now).State; got != "not_set_up" {
		t.Errorf("state %s", got)
	}
	set := func(w *windRule, value string) error { return s.agent.changeWind(w, json.RawMessage(value)) }
	const want = `{"stations": ["ess-2"], "signs": ["sign-2"], "beacons": ["beacon-2"], "threshold": 40}`
	if err := set(second, want); err == nil || !strings.Contains(err.Error(), "test-road") {
		t.Errorf("a sign of the first site: %v", err)
	}
	s.gust(0, 100)
	s.gust(1, 150)
	s.period()
	if err := set(first, `{"stations": ["ess-1"], "signs": ["sign-1"], "beacons": ["beacon-1"]}`); err != nil {
		t.Fatal(err)
	}
	if err := set(second, want); err == nil {
		t.Error("the sign was given away before the first site let go of it")
	}
	first.evaluate(t.Context())
	s.tend()
	if err := set(second, want); err != nil {
		t.Fatal(err)
	}
	if u := s.told(0).Signs[1]; u.UsedBy != "bridge" {
		t.Errorf("the first site is told %+v", u)
	}
	second.evaluate(t.Context())
	for _, d := range slices.Clone(second.devices) {
		second.tend(d)
	}
	if a, b := s.signs[0].State().Multi, s.signs[1].State().Multi; a != "[jl4] 36" || b != "[jl4] 54" {
		t.Errorf("signs show %q and %q", a, b)
	}
	if a, b := s.beacons[0].State().Flashing, s.beacons[1].State().Flashing; a || !b {
		t.Errorf("beacons flash: %v %v", a, b)
	}

	// A sign that has gone from the file: the file's settings, and a word about it.
	s.agent.Close()
	s.cfg.NTCIP = slices.DeleteFunc(s.cfg.NTCIP, func(d NTCIPDevice) bool { return d.Name == "sign-1" })
	s.cfg.windFile[0].Signs = []string{"sign-2"}
	s.start()
	if p := s.told(0).Problem; !strings.Contains(p, "sign-1") || !s.agent.winds[0].cfg.WatchOnly {
		t.Errorf("problem %q", p)
	}
	if s.agent.winds[1].cfg.Threshold != 40 {
		t.Error("the second site lost its settings")
	}
}

// The rule runs with its workers while its settings change.
func TestWindSettingsRunning(t *testing.T) {
	s := newWindSite(t)
	s.gust(0, 200)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	s.agent.winds[0].run(ctx, &wg)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for range 200 {
			if ok() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("timed out: " + what)
	}
	shows := func(a, b string) func() bool {
		return func() bool { return s.signs[0].State().Multi == a && s.signs[1].State().Multi == b }
	}
	wait("both signs", shows("[jl4] 72", "[jl4] 72"))
	for _, c := range []struct{ value, a, b string }{
		{`{"signs": ["sign-1"]}`, "[jl4] 72", ""},
		{`{"signs": ["sign-2"]}`, "", "[jl4] 72"},
		{`null`, "[jl4] 72", "[jl4] 72"},
		{`{"watchOnly": true}`, "", ""},
	} {
		if err := s.command("settings", c.value); err != nil {
			t.Fatal(err)
		}
		wait(c.value, shows(c.a, c.b))
	}
	wait("the beacons", func() bool { return !s.beacons[0].State().Flashing && !s.beacons[1].State().Flashing })
	cancel()
	wg.Wait()
}
