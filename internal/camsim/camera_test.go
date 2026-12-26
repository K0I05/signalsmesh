package camsim

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/pion/rtp"
)

func TestMovement(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	c, err := New(Config{Name: "a", Clock: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	start := c.State()
	c.mu.Lock()
	c.speed, c.until = [3]float64{1, 0, 0}, now.Add(2*time.Second)
	c.mu.Unlock()
	now = now.Add(time.Second)
	half := c.State()
	now = now.Add(time.Minute)
	end := c.State()
	if !half.Moving || half.Pan <= start.Pan || end.Moving || end.Pan <= half.Pan {
		t.Errorf("a move does not end by itself: %v, %v, %v", start.Pan, half.Pan, end.Pan)
	}
}

func TestRTSP(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Config{Name: "a", Username: "admin", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	go c.ServeRTSP(ctx, l)
	play := func(protocol gortsplib.Protocol, password string) error {
		u, err := base.ParseURL("rtsp://admin:" + password + "@" + l.Addr().String() + "/Profile_2")
		if err != nil {
			t.Fatal(err)
		}
		client := &gortsplib.Client{Scheme: u.Scheme, Host: u.Host, Protocol: &protocol}
		if err := client.Start(); err != nil {
			return err
		}
		defer client.Close()
		desc, _, err := client.Describe(u)
		if err != nil {
			return err
		}
		if err := client.SetupAll(desc.BaseURL, desc.Medias); err != nil {
			return err
		}
		got := make(chan struct{}, 1)
		client.OnPacketRTPAny(func(*description.Media, format.Format, *rtp.Packet) {
			select {
			case got <- struct{}{}:
			default:
			}
		})
		if _, err := client.Play(nil); err != nil {
			return err
		}
		select {
		case <-got:
		case <-time.After(5 * time.Second):
			t.Error("no video comes in")
		}
		return nil
	}
	for name, p := range map[string]gortsplib.Protocol{"TCP": gortsplib.ProtocolTCP, "UDP": gortsplib.ProtocolUDP} {
		if err := play(p, "secret"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := play(gortsplib.ProtocolTCP, "wrong"); err == nil {
		t.Error("a wrong password is taken")
	}
}

func TestWeb(t *testing.T) {
	c, err := New(Config{Name: "Gate"})
	if err != nil {
		t.Fatal(err)
	}
	h := Web([]*Camera{c}, []Place{{"http://localhost:1/onvif/device_service", "rtsp://localhost:2"}}, true)
	do := func(method, host, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := do("GET", "evil.example", "/api/cameras", ""); w.Code == http.StatusOK {
		t.Error("another site can reach the page")
	}
	w := do("GET", "localhost:8205", "/api/cameras/1/picture.jpg", "")
	if img, err := jpeg.Decode(bytes.NewReader(w.Body.Bytes())); err != nil || img.Bounds().Dx() != 1280 {
		t.Errorf("the picture: %v", err)
	}
	if w := do("POST", "localhost:8205", "/api/cameras/1/actions", `{"do":"snapshots","on":false}`); w.Code >= 300 {
		t.Errorf("an action: %d %s", w.Code, w.Body)
	}
	var out struct{ State State }
	json.Unmarshal(do("GET", "localhost:8205", "/api/cameras/1", "").Body.Bytes(), &out)
	if out.State.Snapshots || !out.State.Online {
		t.Errorf("%+v", out.State)
	}
	if w := do("POST", "localhost:8205", "/api/cameras/1/actions", `{"do":"explode"}`); w.Code < 400 {
		t.Error("an unknown action is taken")
	}
}
