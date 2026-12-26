package edge

import (
	"bytes"
	"context"
	"crypto/md5"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

func shot() []byte {
	var b bytes.Buffer
	jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 32, 24)), nil)
	return b.Bytes()
}

// digestCamera serves its picture to user "viewer", password "pa:ss".
func digestCamera(w http.ResponseWriter, r *http.Request) {
	h := func(s string) string { return fmt.Sprintf("%x", md5.Sum([]byte(s))) }
	f := map[string]string{}
	for _, m := range regexp.MustCompile(`(\w+)=(?:"([^"]*)"|([^\s,"]+))`).FindAllStringSubmatch(r.Header.Get("Authorization"), -1) {
		f[m[1]] = m[2] + m[3]
	}
	want := h(h("viewer:cam:pa:ss") + ":n1:" + f["nc"] + ":" + f["cnonce"] + ":auth:" + h("GET:"+r.URL.RequestURI()))
	if f["response"] != want || f["uri"] != r.URL.RequestURI() || f["opaque"] != "o1" {
		w.Header().Add("WWW-Authenticate", `Basic realm="cam"`)
		w.Header().Add("WWW-Authenticate", `Digest realm="cam", qop="auth,auth-int", nonce="n1", opaque="o1", algorithm=MD5`)
		w.WriteHeader(401)
		return
	}
	w.Write(shot())
}

func TestSnapshot(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/open.jpg", func(w http.ResponseWriter, r *http.Request) { w.Write(shot()) })
	mux.HandleFunc("/digest.jpg", digestCamera)
	mux.HandleFunc("/basic.jpg", func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "viewer" || p != "pa:ss" {
			w.Header().Set("WWW-Authenticate", `Basic realm="cam"`)
			w.WriteHeader(401)
			return
		}
		w.Write(shot())
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "<html>sign in</html>") })
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/open.jpg", 302) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for path, ok := range map[string]bool{"/open.jpg": true, "/digest.jpg?ch=1&q=2": true, "/basic.jpg": true, "/page": false, "/away": false, "/none": false} {
		c := Camera{URL: srv.URL + path, Username: "viewer", Password: "pa:ss"}
		if b, err := c.Snapshot(context.Background()); (err == nil) != ok || (ok && !bytes.Equal(b, shot())) {
			t.Errorf("%s: %v", path, err)
		}
		c.Password = "wrong"
		if _, err := c.Snapshot(context.Background()); path != "/open.jpg" && err == nil {
			t.Errorf("%s took a wrong password", path)
		}
	}
	gone := Camera{URL: "http://127.0.0.1:1/snap?pwd=hunter2"}
	if _, err := gone.Snapshot(context.Background()); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error shows the password: %v", err)
	}
}

func TestCameraConfig(t *testing.T) {
	t.Setenv("CAM_PW", "secret")
	c, err := ParseConfig([]byte("server: http://x\ncameras:\n  - {name: a, url: 'http://u:p@h/x', token: t}\n  - {name: b, url: 'https://h/x', token: t2, username: u, password: '${CAM_PW}'}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if a, b := c.Cameras[0], c.Cameras[1]; a.URL != "http://h/x" || a.Username != "u" || a.Password != "p" || b.Password != "secret" {
		t.Errorf("%+v %+v", a, b)
	}
	for _, bad := range []string{"{name: a, url: 'rtsp://h/x', token: t}", "{name: a, url: 'http://h/x'}", "{url: 'http://h/x', token: t}", "{name: a, url: 'http://h/x', token: t, every: 10ms}"} {
		if _, err := ParseConfig([]byte("server: http://x\ncameras: [" + bad + "]")); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if _, err := LoadConfig("../../deploy/edge/edge.example.yaml"); err != nil {
		t.Errorf("the example: %v", err)
	}
}

func TestCameraBuffersAndSends(t *testing.T) {
	cam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(shot()) }))
	defer cam.Close()
	status := 503
	var taken []string
	var done string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Header.Get("Authorization") != "Device tok":
			w.WriteHeader(401)
		case r.URL.Path == "/api/v1/device/images":
			if status == 201 {
				taken = append(taken, r.URL.Query().Get("ts"))
				if !bytes.Equal(body, shot()) {
					t.Error("the picture changed on the way")
				}
			}
			w.WriteHeader(status)
		case r.Method == "GET":
			io.WriteString(w, `{"items": [{"id": "c1", "name": "snapshot", "params": {}}]}`)
		default:
			done = r.URL.Path + string(body)
		}
	}))
	defer srv.Close()
	cfg, err := ParseConfig([]byte(fmt.Sprintf("server: %s\ndataDir: %s\ncameras: [{name: gate, url: '%s/s.jpg', token: tok}]", srv.URL, t.TempDir(), cam.URL)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	open := func() *Agent {
		a, err := New(cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		a.SetClock(func() time.Time { return now })
		return a
	}
	a := open()
	a.CaptureAll(ctx)
	now = now.Add(time.Minute)
	a.Commands(ctx) // the snapshot command takes one too
	if done != `/api/v1/device/commands/c1{"ok":true}` {
		t.Errorf("command: %s", done)
	}
	a.ForwardImages(ctx) // the server is down: nothing is lost
	a = open()           // nor by a restart
	if b := a.Status().Buffers[0]; b.BacklogBytes != int64(2*len(shot())) {
		t.Fatalf("waiting: %+v", b)
	}
	status = 201
	a.ForwardImages(ctx)
	if len(taken) != 2 || taken[0] != "2026-01-02T03:04:05Z" || taken[1] != "2026-01-02T03:05:05Z" {
		t.Errorf("sent %v", taken)
	}
	if b := a.Status().Buffers[0]; b.BacklogBytes != 0 || b.Sent != 2 {
		t.Errorf("after sending: %+v", b)
	}
	// One the server never takes does not hold up the rest.
	a.CaptureAll(ctx)
	status = 400
	a.ForwardImages(ctx)
	if b := a.Status().Buffers[0]; b.BacklogBytes != 0 || b.Dropped != 1 {
		t.Errorf("refused: %+v", b)
	}
	// Past the cap the oldest go.
	status = 503
	a.CaptureAll(ctx)
	cfg.MaxImageBufferMB = 0
	a.ForwardImages(ctx)
	if b := a.Status().Buffers[0]; b.BacklogBytes != 0 || b.Dropped != 2 {
		t.Errorf("trimmed: %+v", b)
	}
}
