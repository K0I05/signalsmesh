package edge

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const fileWithAll = `
server: http://s
token: smd_n
app: {}
dataDir: %s
modbus:
  - {name: boiler, address: "x:502", token: smd_boiler, every: 5s, points: [{Stream: level, table: holding, address: 1, total: {stream: sum, per: h}}]}
cameras:
  - {name: gate, url: "http://c/x.jpg", username: u, Password: "${CAM}", token: smd_gate}
  - {name: yard, url: "http://a:pw1@c/x.jpg", token: smd_yard}
  - {name: dock, url: "http://c/x.jpg?user=a&pwd=pw2", token: smd_dock}
  - {name: door, onvif: "a:pw3@c", token: smd_door}
beacons:
  - name: flash
    token: smd_flash
    writable: true
    headers: {X-Key: "k-${CAM}"}
    switchOn: {url: "http://b/on", body: '{"password": "pw4"}'}
    switchOff: {url: "http://b/off"}
ntcip:
  - {name: sign, kind: sign, address: "10.0.0.1", token: smd_sign, community: pw5, writable: true}
  - {name: det, kind: detector, address: "10.0.0.2", token: smd_det}
queueWarnings:
  - name: queue
    token: smd_q
    detectors: [{name: det, zones: [1]}]
    signs: [{name: sign, slow: S, stopped: T}]
`

func TestFileDevices(t *testing.T) {
	t.Setenv("CAM", "se$cret")
	c, err := ParseConfig([]byte(fmt.Sprintf(fileWithAll, t.TempDir())))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(c.file)
	for _, s := range []string{"pw1", "pw2", "pw3", "pw4", "pw5", "se$cret", "CAM", "smd_"} {
		if strings.Contains(string(b), s) {
			t.Errorf("%s shows: %s", s, b)
		}
	}
	by := map[string]*FileDevice{}
	for i := range c.file {
		by[c.file[i].Name] = &c.file[i]
	}
	for name, reason := range map[string]string{"boiler": "", "gate": "", "yard": "password", "dock": "password", "door": "password", "flash": "password", "sign": "", "det": ""} {
		if f := by[name]; f == nil || (reason == "") != (f.Reason == "") || !strings.Contains(f.Reason, reason) {
			t.Errorf("%s: %+v", name, f)
		}
	}
	if len(by["sign"].Rules) != 1 || len(by["det"].Rules) != 1 || len(by["gate"].Rules) != 0 {
		t.Errorf("rules: %+v", c.file)
	}
	if s := string(by["boiler"].Spec); !strings.Contains(s, `"stream":"level"`) {
		t.Errorf("not spelled as in the app: %s", s)
	}

	// The passwords of the file only go where the file sends them.
	take := func(section, key, spec string) (*Config, error) {
		return c.device(SetupDevice{ID: "x", Section: section, Name: "x", File: key, Spec: json.RawMessage(spec)})
	}
	gate := by["gate"].Key
	if one, err := take("cameras", gate, string(by["gate"].Spec)); err != nil || one.Cameras[0].Password != "se$cret" {
		t.Errorf("taken over: %+v %v", one, err)
	}
	for _, x := range [][3]string{
		{"cameras", gate, `{"url": "http://evil/x.jpg", "password": "${FILE}"}`},
		{"cameras", gate, `{"onvif": "evil", "url": "http://c/x.jpg", "password": "${FILE}"}`},
		{"cameras", "", string(by["gate"].Spec)},
		{"cameras", by["yard"].Key, string(by["gate"].Spec)},
		{"cameras", gate, `{"url": "http://c/${FILE}"}`},
		{"ntcip", gate, `{"kind": "sign", "address": "c", "community": "${FILE}"}`},
		{"ntcip", by["sign"].Key, string(by["sign"].Spec)}, // a rule needs it
	} {
		if one, err := take(x[0], x[1], x[2]); err == nil {
			t.Errorf("%v was taken: %+v", x, one)
		}
	}
}

// What the app takes over stops here, and comes back with its totals.
func TestTakeOver(t *testing.T) {
	var asked atomic.Int64
	cam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Write([]byte("\x89PNG\r\n\x1a\n"))
	}))
	defer cam.Close()
	dir := t.TempDir()
	c, err := ParseConfig([]byte(`{server: "http://127.0.0.1:1", token: smd_n, dataDir: "` + filepath.ToSlash(dir) + `", app: {},
cameras: [{name: gate, url: "` + cam.URL + `/x", every: 1s, token: smd_g}],
modbus: [{name: b, address: "127.0.0.1:1", token: smd_b, every: 1s, points: [{stream: f, table: holding, total: {stream: sum, per: h}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	a.openLanes(ctx)
	defer func() { a.leave(map[string]string{"gate": "g", "b": "b2"}); a.Close() }()
	wait := func() bool {
		before := asked.Load()
		time.Sleep(1500 * time.Millisecond)
		return asked.Load() > before
	}
	if !wait() {
		t.Fatal("no pictures")
	}
	here, there := a.polls["b"].counters.path, totalsPath(filepath.Join(dir, "app"), "b2")
	if err := saveFile(here, []byte(`{"sum":{"sum":5}}`)); err != nil {
		t.Fatal(err)
	}
	a.leave(map[string]string{"gate": "g", "b": "b2"})
	if wait() || len(a.own()) != 0 {
		t.Fatalf("still read: %+v", a.own())
	}
	if b, _ := os.ReadFile(there); !strings.Contains(string(b), "5") {
		t.Fatalf("totals: %s", b)
	}
	saveFile(there, []byte(`{"sum":{"sum":7}}`))
	a.leave(nil)
	if a.polls["b"].counters.each["sum"].Sum != 7 || exists(there) {
		t.Fatalf("totals after: %+v", a.polls["b"].counters.each)
	}
	if !wait() || len(a.own()) != 2 {
		t.Fatal("not read again")
	}
}
