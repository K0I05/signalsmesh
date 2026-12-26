package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"

	"github.com/K0I05/signalsmesh/internal/camsim"
	"github.com/K0I05/signalsmesh/internal/edge"
	"github.com/K0I05/signalsmesh/internal/live"
	"github.com/K0I05/signalsmesh/internal/store"
)

// TestONVIFCamera runs smedge against a simulated camera and this API: the
// camera is listed, takes pictures as often as the app says, moves on
// command and is watched live, only by those who may.
func TestONVIFCamera(t *testing.T) {
	store.LiveFlushEvery = 50 * time.Millisecond
	e := newEnv(t, "api_onvif")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv := httptest.NewServer(NewWithOptions(e.db, e.eng, nil, Options{Live: live.Start(ctx, e.db.Pool())}))
	defer srv.Close()
	ws, other := e.workspace("Roads", "roads"), e.workspace("Other", "other")
	id, token := e.device(ws, "gate", nil, "")

	video, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cam, err := camsim.New(camsim.Config{Name: "Gate", Username: "admin", Password: "secret", RTSPPort: video.Addr().(*net.TCPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	go cam.ServeRTSP(ctx, video)
	camera := httptest.NewServer(cam.Handler())
	defer camera.Close()

	cfg, err := edge.ParseConfig([]byte(fmt.Sprintf(`
server: %s
dataDir: %s
forwardEvery: 100ms
cameras:
  - {name: gate, onvif: "%s", username: admin, password: secret, token: %s, snapshots: false, liveProfile: subStream}
`, srv.URL, t.TempDir(), camera.URL, token)))
	if err != nil {
		t.Fatal(err)
	}
	a, err := edge.New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	ectx, stop := context.WithCancel(ctx)
	go func() { a.Run(ectx); close(stopped) }()
	defer func() { stop(); <-stopped }()

	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s did not happen", what)
			}
		}
	}
	about := func() string { return stringify(e.root.must(200, "GET", "/api/v1/resources/"+id+"/attributes", nil)) }
	wait("being described", func() bool { return strings.Contains(about(), `"ptz":true`) })
	if s := about(); !strings.Contains(s, `"every":"off"`) || !strings.Contains(s, "Northbound") {
		t.Errorf("attributes: %s", s)
	}
	pictures := func() int {
		return len(e.root.must(200, "GET", "/api/v1/devices/"+id+"/images", nil)["items"].([]any))
	}
	if cams := stringify(e.root.must(200, "GET", "/api/v1/cameras", nil)); !strings.Contains(cams, id) || pictures() != 0 {
		t.Errorf("it should be listed before its first picture: %s", cams)
	}

	// Through the server that sends notices, so that they are at once.
	root := e.root
	root.base = srv.URL
	command := func(params map[string]any) map[string]any {
		t.Helper()
		cid := root.must(201, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "ptz", "params": params, "ttl": "10s"})["id"].(string)
		var out map[string]any
		wait("the command", func() bool {
			for _, c := range e.root.must(200, "GET", "/api/v1/devices/"+id+"/commands", nil)["items"].([]any) {
				if out = c.(map[string]any); out["id"] == cid {
					return out["status"] == "succeeded" || out["status"] == "failed"
				}
			}
			return false
		})
		return out
	}
	pan := cam.State().Pan
	if out := command(map[string]any{"pan": 0.5, "seconds": 20}); out["status"] != "succeeded" || !cam.State().Moving {
		t.Errorf("%v %+v", out, cam.State())
	}
	if out := command(map[string]any{"stop": true}); out["status"] != "succeeded" || cam.State().Moving || cam.State().Pan <= pan {
		t.Errorf("%v %+v", out, cam.State())
	}
	if out := command(map[string]any{"preset": "depot"}); out["status"] != "succeeded" {
		t.Errorf("a preset by its name: %v", out)
	}
	for _, bad := range []map[string]any{{"pan": 3}, {}, {"preset": "moon"}} {
		if out := command(bad); out["status"] != "failed" || out["error"] == "" {
			t.Errorf("%v: %v", bad, out)
		}
	}
	command(map[string]any{"savePreset": "Yard"})
	wait("the new preset", func() bool { return strings.Contains(about(), "Yard") })

	root.must(200, "PUT", "/api/v1/resources/"+id+"/attributes/shared", map[string]any{"snapshot_every": "1s"})
	wait("pictures every second", func() bool { return pictures() >= 2 })
	root.must(200, "PUT", "/api/v1/resources/"+id+"/attributes/shared", map[string]any{"snapshot_every": "off"})
	wait("the end of the pictures", func() bool { return strings.Contains(about(), `"every":"off"`) })

	// Live, for those who may.
	watch := func(c client) *http.Response {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/v1/devices/"+id+"/video", nil)
		req.Header.Set("Authorization", c.auth)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	stranger := watch(e.member(other, "admin"))
	stranger.Body.Close()
	if stranger.StatusCode != 404 {
		t.Errorf("someone else gets %d", stranger.StatusCode)
	}
	if cam.State().Viewers["subStream"] != 0 {
		t.Errorf("the camera streams for nobody: %v", cam.State().Viewers)
	}
	res := watch(e.member(ws, "viewer"))
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); res.StatusCode != 200 || !strings.HasPrefix(ct, `video/mp4; codecs="avc1.`) {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		t.Fatalf("%d %s %s", res.StatusCode, ct, b)
	}
	if v := cam.State().Viewers; v["subStream"] != 1 {
		t.Errorf("streams of the camera: %v", v)
	}
	second := watch(root) // the camera still sends once
	second.Body.Close()
	if v := cam.State().Viewers; v["subStream"] != 1 {
		t.Errorf("streams with two viewers: %v", v)
	}
	got := make([]byte, 5_000)
	if _, err := io.ReadFull(res.Body, got); err != nil {
		t.Fatal(err)
	}
	var init fmp4.Init
	if err := init.Unmarshal(bytes.NewReader(got)); err != nil || len(init.Tracks) != 1 {
		t.Errorf("not the start of a video: %v", err)
	}

	// What goes wrong at the camera is told to the viewer.
	res.Body.Close()
	wait("the end of the video", func() bool { return cam.State().Viewers["subStream"] == 0 })
	cam.Do(camsim.Action{Do: "online", On: false})
	broken := watch(root)
	b, _ := io.ReadAll(broken.Body)
	broken.Body.Close()
	if broken.StatusCode != 502 || !strings.Contains(string(b), "camera") {
		t.Errorf("a broken camera: %d %s", broken.StatusCode, b)
	}
}

func TestVideoRefusals(t *testing.T) {
	e := newEnv(t, "api_video")
	videoNoEdge = time.Second
	defer func() { videoNoEdge = 6 * time.Second }()
	id, token := e.device(e.workspace("Roads", "roads"), "gate", nil, "")
	dev := e.as("Device " + token)
	for _, q := range []string{"", "?session=a", "?session=a&codecs=text/html"} {
		if code, _, _ := dev.send("POST", "/api/v1/device/video"+q, "application/octet-stream", []byte("I\x00\x00\x00\x01x")); code != 400 {
			t.Errorf("%q: %d", q, code)
		}
	}
	if code, _, b := dev.send("POST", "/api/v1/device/video?session=a&codecs=avc1.42c01f", "application/octet-stream", []byte("I\x00\x00\x00\x01x")); code != 200 || !strings.Contains(string(b), "false") {
		t.Errorf("nobody watches: %d %s", code, b)
	}
	if code, out := e.root.do("GET", "/api/v1/devices/"+id+"/video", nil); code != 503 {
		t.Errorf("no edge node: %d %v", code, out)
	}
}
