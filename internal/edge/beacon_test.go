package edge

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/beaconsim"
)

const beaconJSON = `
beacons:
  - name: beacon
    token: a
    writable: true
    confirmWithin: 300ms
    timeout: 300ms
    username: admin
    password: ${SM_TEST_BEACON}
    switchOn: {url: "%[1]s/api/beacon", body: '{"state": "on", "seconds": {{seconds}}}'}
    switchOff: {url: "%[1]s/api/beacon", body: '{"state": "off"}'}
    status: {url: "%[1]s/api/beacon", value: beacon.state, streams: {battery_voltage: power.battery}}
`

const beaconRelay = `
beacons:
  - name: beacon
    token: a
    writable: true
    confirmWithin: 300ms
    headers: {Authorization: "Bearer ${SM_TEST_BEACON}"}
    switchOn: {url: "%[1]s/state.xml?relay1=1"}
    switchOff: {url: "%[1]s/state.xml?relay1=0"}
    status: {url: "%[1]s/state.xml", pattern: "<relay1>(.*?)</relay1>", flashing: [1], dark: [0]}
`

type beaconFixture struct {
	t   *testing.T
	sim *beaconsim.Beacon
	src *beaconSource
	cfg *Config
	now time.Time
}

func newBeacon(t *testing.T, signIn, config string) *beaconFixture {
	t.Helper()
	t.Setenv("SM_TEST_BEACON", "secret-word")
	sim, err := beaconsim.New(beaconsim.Config{SignIn: signIn, Username: "admin", Password: "secret-word"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(sim.Handler())
	t.Cleanup(srv.Close)
	cfg, err := ParseConfig([]byte("server: http://localhost\ndataDir: " + t.TempDir() + fmt.Sprintf(config, srv.URL)))
	if err != nil {
		t.Fatal(err)
	}
	f := &beaconFixture{t: t, sim: sim, cfg: cfg, now: time.Now()}
	f.open()
	return f
}

// open starts the edge node's side anew.
func (f *beaconFixture) open() {
	f.src = OpenSources(f.cfg)[0].(*beaconSource)
	f.src.now = func() time.Time { return f.now }
}

func (f *beaconFixture) do(a beaconsim.Action) {
	f.t.Helper()
	if err := f.sim.Do(a); err != nil {
		f.t.Fatal(err)
	}
}

func (f *beaconFixture) write(value, wantErr string) {
	f.t.Helper()
	err := f.src.Write("beacon", json.RawMessage(value))
	if wantErr == "" && err != nil || wantErr != "" && (err == nil || !strings.Contains(err.Error(), wantErr)) {
		f.t.Fatalf("%s: got %v, want %q", value, err, wantErr)
	}
	if err != nil && strings.Contains(err.Error(), "secret-word") {
		f.t.Errorf("the message gives the password away: %v", err)
	}
}

func (f *beaconFixture) reads(want map[string]any) {
	f.t.Helper()
	values, errs := f.src.Read()
	for k, v := range want {
		if values[k] != v {
			f.t.Errorf("%s = %v, want %v (%v)", k, values[k], v, errs)
		}
	}
}

func (f *beaconFixture) flashes(want bool) {
	f.t.Helper()
	if s := f.sim.State(); s.Flashing != want {
		f.t.Fatalf("flashing: %v, want %v", s.Flashing, want)
	}
}

func (f *beaconFixture) tend(did bool) error {
	f.t.Helper()
	got, err := f.src.Tend()
	if got != did {
		f.t.Fatalf("tended: %v, want %v (%v)", got, did, err)
	}
	return err
}

func TestBeaconSignIns(t *testing.T) {
	for signIn, config := range map[string]string{"none": beaconJSON, "basic": beaconJSON, "digest": beaconJSON, "bearer": beaconRelay} {
		f := newBeacon(t, signIn, config)
		f.reads(map[string]any{"flashing": false, "answering": true, "wanted": false, "reasons": "", "minutes_left": 0, "fault": false})
		f.write(`{"on": true, "minutes": 10, "reason": "wind"}`, "")
		f.flashes(true)
		f.reads(map[string]any{"flashing": true, "wanted": true, "reasons": "wind", "minutes_left": 10, "fault": false})
		if config == beaconJSON {
			f.reads(map[string]any{"battery_voltage": 12.9})
			if s := f.sim.State(); s.SecondsLeft < 595 || s.SecondsLeft > 600 {
				t.Errorf("the beacon was not told when to go off: %+v", s)
			}
		}
		f.write(`false`, "")
		f.flashes(false)
	}
	f := newBeacon(t, "digest", strings.Replace(beaconJSON, "${SM_TEST_BEACON}", "wrong", 1))
	f.write(`true`, "refused the sign-in")
	f.reads(map[string]any{"wanted": false, "answering": false})
}

func TestBeaconReasons(t *testing.T) {
	f := newBeacon(t, "none", beaconJSON)
	f.write(`{"on": true, "minutes": 30, "reason": "wind"}`, "")
	f.write(`{"on": true, "minutes": 10, "reason": "crew"}`, "")
	f.reads(map[string]any{"reasons": "crew, wind", "minutes_left": 30})
	// The same again only moves its end.
	f.now = f.now.Add(5 * time.Minute)
	f.write(`{"on": true, "minutes": 30, "reason": "wind"}`, "")
	f.reads(map[string]any{"reasons": "crew, wind", "minutes_left": 30})
	// One that is over leaves the others.
	f.now = f.now.Add(5 * time.Minute)
	f.tend(true)
	f.reads(map[string]any{"reasons": "wind", "flashing": true})
	f.write(`{"on": false, "reason": "crew"}`, "")
	f.flashes(true)
	f.write(`{"on": false, "reason": "wind"}`, "")
	f.flashes(false)
	// Off without a reason ends all of them.
	f.write(`{"on": true, "reason": "wind"}`, "")
	f.write(`{"on": true, "reason": "crew"}`, "")
	f.write(`{"on": false}`, "")
	f.flashes(false)
	f.reads(map[string]any{"reasons": "", "wanted": false})
	for _, bad := range []string{`null`, `{}`, `"on"`, `{"on": true, "minutes": 0}`, `{"on": true, "minutes": 1441}`, `{"on": false, "minutes": 5}`, `{"on": true, "reason": "a, b"}`, `{"on": true, "for": 5}`} {
		if err := f.src.Write("beacon", json.RawMessage(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	f.flashes(false)
}

// Its end comes after a restart, and it is tried until it works.
func TestBeaconEnds(t *testing.T) {
	f := newBeacon(t, "bearer", beaconRelay) // which has no timer of its own
	f.write(`{"on": true, "minutes": 10}`, "")
	f.open()
	f.tend(false)
	f.reads(map[string]any{"minutes_left": 10, "reasons": "command"})
	f.now = f.now.Add(10 * time.Minute)
	f.do(beaconsim.Action{Do: "refuses", On: true})
	if err := f.tend(true); err == nil {
		t.Error("no error while the beacon refuses")
	}
	f.flashes(true)
	f.tend(false) // not again at once
	f.open()      // nor forgotten
	f.do(beaconsim.Action{Do: "refuses"})
	f.reads(map[string]any{"wanted": false, "flashing": true, "fault": true})
	if err := f.tend(true); err != nil {
		t.Error(err)
	}
	f.flashes(false)
	f.tend(false)
	// Someone at the beacon switches it on: that is theirs, and no fault.
	f.do(beaconsim.Action{Do: "switch", On: true})
	f.tend(false)
	f.reads(map[string]any{"wanted": false, "flashing": true, "fault": false})
}

func TestBeaconTrouble(t *testing.T) {
	f := newBeacon(t, "none", beaconJSON)
	// It says no: nothing is left behind that could switch it on or off later.
	f.do(beaconsim.Action{Do: "refuses", On: true})
	f.write(`true`, "503")
	f.reads(map[string]any{"wanted": false, "answering": false})
	f.do(beaconsim.Action{Do: "refuses"})
	f.tend(false)
	// It does not answer. It may have heard, so it is switched off in the end.
	f.do(beaconsim.Action{Do: "answers", On: false})
	f.write(`{"on": true, "minutes": 5}`, "did not answer in time")
	f.do(beaconsim.Action{Do: "answers", On: true})
	f.reads(map[string]any{"wanted": true, "flashing": false, "fault": true})
	f.do(beaconsim.Action{Do: "switch", On: true})
	f.now = f.now.Add(5 * time.Minute)
	if err := f.tend(true); err != nil {
		t.Error(err)
	}
	f.flashes(false)
	// It says yes and stays dark.
	f.do(beaconsim.Action{Do: "lamps", Text: beaconsim.LampsOut})
	f.write(`true`, "not flashing")
	f.reads(map[string]any{"wanted": true, "fault": true})
	// It can't be switched off now, and is as soon as that works.
	f.do(beaconsim.Action{Do: "lamps", Text: beaconsim.LampsWork})
	f.do(beaconsim.Action{Do: "ignores", On: true})
	f.write(`false`, "keeps trying")
	f.flashes(true)
	f.do(beaconsim.Action{Do: "ignores"})
	f.now = f.now.Add(beaconRetry)
	f.tend(true)
	f.flashes(false)
	// Switching it on again calls off the switching off.
	f.do(beaconsim.Action{Do: "lamps", Text: beaconsim.LampsStuck})
	f.write(`false`, "still flashes")
	f.do(beaconsim.Action{Do: "lamps", Text: beaconsim.LampsWork})
	f.write(`true`, "")
	f.now = f.now.Add(time.Minute)
	f.tend(false)
	f.flashes(true)
}

func TestBeaconUnreachable(t *testing.T) {
	f := newBeacon(t, "none", beaconJSON)
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	f.src.dev.SwitchOn.URL = dead.URL + "/?key=secret-word"
	f.write(`true`, "can't reach the beacon")
	f.reads(map[string]any{"wanted": false})
}

func TestBeaconConfig(t *testing.T) {
	good := `{name: b, token: t, writable: true, switchOn: {url: "http://b/on?s={{seconds}}"}, switchOff: {url: "http://b/off"}, status: {url: "http://b/", value: on}}`
	parse := func(s string) error {
		_, err := ParseConfig([]byte("server: http://x\nbeacons:\n  - " + s))
		return err
	}
	if err := parse(good); err != nil {
		t.Fatal(err)
	}
	for _, r := range [][2]string{
		{"token: t, ", ""},
		{`switchOff: {url: "http://b/off"}, `, ""},
		{"http://b/off", "ftp://b/off"},
		{"http://b/off", "http://me:pw@b/off"},
		{"http://b/off", "http://b/${SM_TEST_UNSET}"},
		{"value: on", "pattern: on"},
		{"value: on", "value: on, pattern: (on)"},
		{"value: on", "value: x, flashing: [on], dark: [true]"},
		{"value: on", "value: x, streams: {flashing: y}"},
		{"token: t", "token: t, method: GET"},
	} {
		if err := parse(strings.Replace(good, r[0], r[1], 1)); err == nil {
			t.Errorf("accepted with %q for %q", r[1], r[0])
		}
	}
	if err := parse(`{name: b, token: t, status: {url: "http://b/", value: on}}`); err != nil {
		t.Errorf("one to watch only: %v", err)
	}
}

// A command whose result got lost comes again. It must not be carried out
// twice: the beacon may have been switched off since.
func TestCommandOnce(t *testing.T) {
	f := newBeacon(t, "none", beaconJSON)
	down, results := true, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			io.WriteString(w, `{"items": [{"id": "1", "name": "write", "params": {"stream": "beacon", "value": true}}]}`)
		case down:
			w.WriteHeader(http.StatusBadGateway)
		default:
			if b, _ := io.ReadAll(r.Body); string(b) == `{"ok":true}` {
				results++
			}
		}
	}))
	defer server.Close()
	f.cfg.Server = server.URL
	a, err := New(f.cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ps := a.polls["beacon"]
	a.commandsFor(t.Context(), a.target(ps))
	f.flashes(true)
	f.do(beaconsim.Action{Do: "switch"})
	down = false
	a.commandsFor(t.Context(), a.target(ps))
	f.flashes(false)
	if results != 1 || len(a.unreported.results) != 0 {
		t.Errorf("%d results, %v", results, a.unreported.results)
	}
}
