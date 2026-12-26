package edge

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/camsim"
	"github.com/K0I05/signalsmesh/internal/onvif"
)

func TestLiveProfile(t *testing.T) {
	p := func(token, encoding string, width int) onvif.Profile {
		return onvif.Profile{Token: token, Encoding: encoding, Width: width}
	}
	for _, c := range []struct {
		have []onvif.Profile
		name string
		want string
	}{
		{[]onvif.Profile{p("main", "H264", 1920), p("sub", "H264", 640), p("mid", "H264", 1280)}, "", "mid"},
		{[]onvif.Profile{p("4k", "H264", 3840), p("hd", "H264", 1920)}, "", "hd"},
		{[]onvif.Profile{p("main", "H265", 1280), p("sub", "H264", 640)}, "", "sub"},
		{[]onvif.Profile{p("main", "H265", 2560), p("jpg", "JPEG", 640)}, "", "main"},
		{[]onvif.Profile{p("main", "H264", 1920), p("sub", "H264", 640)}, "MAIN", ""},
		{[]onvif.Profile{p("main", "H264", 1920), p("sub", "H264", 640)}, "main", "main"},
		{[]onvif.Profile{p("jpg", "JPEG", 640)}, "", ""},
	} {
		o := &onvifCamera{cfg: &Camera{LiveProfile: c.name}, profiles: c.have}
		if got, err := o.liveProfile(); got.Token != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%v %q: %q %v", c.have, c.name, got.Token, err)
		}
	}
}

func TestInterval(t *testing.T) {
	for in, want := range map[string]time.Duration{`"30s"`: 30 * time.Second, `"off"`: 0, `"168h"`: 168 * time.Hour, `"1h30m0s"`: 90 * time.Minute} {
		if d, err := parseInterval([]byte(in)); err != nil || d != want {
			t.Errorf("%s: %v %v", in, d, err)
		}
	}
	for _, bad := range []string{`"0s"`, `"10ms"`, `"-5m"`, `"200h"`, `30`, `"soon"`, `null`} {
		if _, err := parseInterval([]byte(bad)); err == nil {
			t.Errorf("%s was taken", bad)
		}
	}
	off := false
	c := &cameraState{dev: &Camera{}}
	if c.interval() != 5*time.Minute {
		t.Error("the default changed")
	}
	if c.dev.Snapshots = &off; c.interval() != 0 {
		t.Error("snapshots: false still takes them")
	}
	minute := time.Minute
	if c.set = &minute; c.interval() != time.Minute {
		t.Error("what the app says goes first")
	}
}

func TestONVIFConfig(t *testing.T) {
	c, err := ParseConfig([]byte("server: http://x\ncameras: [{name: a, onvif: 'http://u:p@10.0.0.5', token: t}]"))
	if err != nil || c.Cameras[0].ONVIF != "http://10.0.0.5/onvif/device_service" || c.Cameras[0].Username != "u" || c.Cameras[0].link == nil {
		t.Fatalf("%+v %v", c, err)
	}
	for _, bad := range []string{"{name: a, onvif: 'rtsp://h', token: t}", "{name: a, onvif: h}", "{name: a, url: 'http://h/x', token: t, live: false}"} {
		if _, err := ParseConfig([]byte("server: http://x\ncameras: [" + bad + "]")); err == nil {
			t.Errorf("%s was taken", bad)
		}
	}
}

func TestCheckCamera(t *testing.T) {
	cam, err := camsim.New(camsim.Config{Name: "a", Username: "admin", Password: "secret", RTSPPort: 8554})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(cam.Handler())
	defer srv.Close()
	check := func(password string) (string, error) {
		c, err := ParseConfig([]byte("server: http://x\ncameras: [{name: a, onvif: '" + srv.URL + "', username: admin, password: " + password + ", token: t}]"))
		if err != nil {
			t.Fatal(err)
		}
		lines, err := CheckCamera(t.Context(), &c.Cameras[0])
		return strings.Join(lines, "\n"), err
	}
	if out, err := check("secret"); err != nil || !strings.Contains(out, "mainStream") || !strings.Contains(out, "Depot") || !strings.Contains(out, "KB") {
		t.Errorf("%s %v", out, err)
	}
	if _, err := check("wrong"); err != onvif.ErrSignIn {
		t.Error(err)
	}
	cam.Do(camsim.Action{Do: "snapshots", On: false})
	if _, err := check("secret"); err == nil {
		t.Error("no picture, and no error")
	}
}

// The address of a picture may only work for a while.
func TestSnapshotAddressRenewed(t *testing.T) {
	cam, _ := camsim.New(camsim.Config{Name: "a"})
	inner, gone := cam.Handler(), false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/snapshot/") && gone {
			gone = false
			w.WriteHeader(http.StatusNotFound)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	defer srv.Close()
	c, err := ParseConfig([]byte("server: http://x\ncameras: [{name: a, onvif: '" + srv.URL + "', token: t}]"))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := c.Cameras[0].Snapshot(t.Context()); err != nil {
			t.Fatal(err)
		}
		gone = true
	}
}
