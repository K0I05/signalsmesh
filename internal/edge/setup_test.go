package edge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func TestCheckDevice(t *testing.T) {
	const point = `"points": [{"stream": "a", "table": "holding", "address": 1}]`
	for _, x := range []struct{ section, spec, want string }{
		{"modbus", `{"address": "10.0.0.1:502", ` + point + `}`, ""},
		{"modbus", `{"address": "10.0.0.1:502", "every": "5s", ` + point + `}`, ""},
		{"modbus", `{` + point + `}`, "address and token are required"},
		{"modbus", `{"address": "x:502", "points": [{"stream": "a", "table": "nothing"}]}`, "point a: table must be"},
		{"modbus", `{"address": "x:502", "token": "smd_x", ` + point + `}`, "leave out token"},
		{"modbus", `{"address": "x:502", "Token": "smd_x", ` + point + `}`, "no setting Token"},
		{"modbus", `{"address": "x:502", "points": [{"stream": "a", "table": "holding", "Writable": true}]}`, "no setting points[1].Writable"},
		{"modbus", `{"address": "x:502", "every": "1ms", ` + point + `}`, "every must be 100ms to 168h"},
		{"modbus", `{"address": "x:502", "every": 5, ` + point + `}`, "every must be a time"},
		{"nothing", `{}`, "protocol must be one of"},
		{"queueWarnings", `{}`, "protocol must be one of"},
		{"modbus", `[]`, "must be an object"},
		{"modbus", `null`, "must be an object"},
		{"cameras", `{"onvif": "10.0.0.9", "username": "a", "password": "${SMEDGE_CAMERA}"}`, ""},
		{"cameras", `{"onvif": "10.0.0.9", "username": "a", "password": "${HOME}"}`, "start with SMEDGE_"},
		{"cameras", `{"onvif": "a:b@10.0.0.9"}`, "username and password on their own"},
		{"cameras", `{"url": "http://a:b@10.0.0.9/x.jpg"}`, "username and password on their own"},
		{"ntcip", `{"kind": "sign", "address": "10.0.0.2", "writeCommunity": "${SMEDGE_SIGNS}"}`, ""},
		{"ntcip", `{"kind": "sign", "address": "10.0.0.2", "zones": [1]}`, "zones are for detectors"},
		{"opcua", `{"endpoint": "opc.tcp://x:4840", "security": "sign", "certFile": "edge.crt", "keyFile": "edge.key", "points": [{"stream": "a", "node": "i=1"}]}`, ""},
		{"opcua", `{"endpoint": "opc.tcp://x:4840", "security": "sign", "certFile": "/etc/passwd", "keyFile": "../k", "points": [{"stream": "a", "node": "i=1"}]}`, "without a path"},
		{"beacons", `{"writable": true, "switchOn": {"url": "http://b/on?s={{seconds}}", "headers": {"X-Key": "k"}}, "switchOff": {"url": "http://b/off"}}`, ""},
	} {
		err := CheckDevice(x.section, "dev 1", json.RawMessage(x.spec))
		if x.want == "" && err != nil || x.want != "" && (err == nil || !strings.Contains(err.Error(), x.want)) {
			t.Errorf("%s %s: got %v, want %q", x.section, x.spec, err, x.want)
		}
		if err != nil && strings.Contains(err.Error(), "[0]") {
			t.Errorf("names a place in a file that there is not: %v", err)
		}
	}
}

// Everything in the example file can be set up in the app too.
func TestExampleFileFitsTheApp(t *testing.T) {
	b, err := os.ReadFile("../../deploy/edge/edge.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// In the app, names of environment variables have to start with SMEDGE_.
	b = []byte(strings.ReplaceAll(string(b), "${CAMERA_PASSWORD}", "${SMEDGE_CAMERA_PASSWORD}"))
	var file map[string]json.RawMessage
	if err := yaml.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, section := range Sections {
		var devices []map[string]any
		if err := json.Unmarshal(file[section], &devices); err != nil {
			t.Fatalf("%s: %v", section, err)
		}
		for _, d := range devices {
			name := d["name"].(string)
			delete(d, "name")
			delete(d, "token")
			spec, _ := json.Marshal(d)
			if err := CheckDevice(section, name, spec); err != nil {
				t.Errorf("%s %s: %v", section, name, err)
			}
			n++
		}
	}
	if n < 15 {
		t.Errorf("only %d devices in the example", n)
	}
}

func TestSecretsInSetup(t *testing.T) {
	spec := json.RawMessage(`{"password": "p", "username": "u", "headers": {"X-Key": "k"}, "status": {"url": "http://b/s", "headers": {"A": "q"}}, "switchOn": {"url": "http://c:81/on"}}`)
	seen := map[string]string{}
	out, err := EachSecret(spec, func(path, s string) string { seen[path] = s; return "*" })
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 3 || seen["password"] != "p" || seen["headers.X-Key"] != "k" || seen["status.headers.A"] != "q" {
		t.Errorf("secrets: %v", seen)
	}
	if strings.Contains(string(out), `"k"`) || !strings.Contains(string(out), `"u"`) {
		t.Errorf("masked: %s", out)
	}
	if d := Destinations(spec); len(d) != 2 || d[0] != "b" || d[1] != "c:81" {
		t.Errorf("destinations: %v", d)
	}
}

func TestBuildFromApp(t *testing.T) {
	t.Setenv("SMEDGE_CAM", "se$cret")
	dir := t.TempDir()
	cfg, err := ParseConfig([]byte("server: http://s\ntoken: smd_n\ndataDir: " + dir + "\napp: {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	devices := []SetupDevice{
		{ID: "a", Section: "modbus", Name: "a", Spec: json.RawMessage(`{"address": "x:502", "points": [{"stream": "s", "table": "holding", "writable": true, "max": 5}]}`)},
		{ID: "b", Section: "modbus", Name: "b", Spec: json.RawMessage(`{"address": "x:502", "new": 1}`)},
		{ID: "c", Section: "cameras", Name: "c", Spec: json.RawMessage(`{"url": "http://c/x.jpg", "username": "u", "password": "${SMEDGE_CAM}"}`)},
		{ID: "d", Section: "cameras", Name: "d", Spec: json.RawMessage(`{"url": "http://c/x.jpg", "password": "${SMEDGE_NONE}"}`)},
		{ID: "e", Section: "dnp3", Name: "e", Spec: json.RawMessage(`{"address": "x", "outstation": 10, "points": [{"stream": "s", "point": "ao:0", "writable": true}]}`)},
	}
	out, problems := cfg.build(devices)
	if len(problems) != 2 || !strings.Contains(problems["b"], "no setting new") || !strings.Contains(problems["d"], "SMEDGE_NONE is not set") {
		t.Errorf("problems: %v", problems)
	}
	if len(out.Modbus) != 1 || out.Modbus[0].Points[0].Writable || out.DNP3[0].Points[0].Writable || *out.DNP3[0].SetClock {
		t.Errorf("writing is not allowed here: %+v", out)
	}
	if out.Cameras[0].Password != "se$cret" || out.Cameras[0].Token != "smd_n~c" || out.DataDir != filepath.Join(dir, "app") {
		t.Errorf("camera: %+v in %s", out.Cameras[0], out.DataDir)
	}
	cfg.App.AllowWrites = true
	if out, _ = cfg.build(devices); !out.Modbus[0].Points[0].Writable || out.DNP3[0].SetClock != nil {
		t.Errorf("writing is allowed here: %+v", out)
	}
	if QueueDir("", "smd_n~c") != QueueDir("", "smd_other~c") || QueueDir("", "smd_n") == QueueDir("", "smd_other") {
		t.Error("the buffer of a device must outlive the edge node's token, and only that")
	}
	if _, err := ParseConfig([]byte("server: http://s\napp: {}\n")); err == nil {
		t.Error("app without a token")
	}
}
