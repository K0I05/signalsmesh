package nexrad

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNexrad(t *testing.T) {
	newest := time.Date(2026, 12, 30, 1, 35, 0, 0, time.UTC)
	var asked string
	size := tileSize
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".json") {
			_, _ = fmt.Fprintf(w, `{"meta": {"valid": %q}}`, newest.Format(time.RFC3339))
			return
		}
		asked = r.URL.RawQuery
		im := image.NewNRGBA(image.Rect(0, 0, size, size))
		im.SetNRGBA(1, 1, palette[(3+32)*2])  // 3 dBZ, noise
		im.SetNRGBA(2, 1, palette[(45+32)*2]) // 45 dBZ
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, im)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), URL: srv.URL}
	if at, err := c.Newest(t.Context()); err != nil || !at.Equal(newest) {
		t.Fatal(at, err)
	}
	b, err := c.Tile(t.Context(), newest, 1, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	im, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	at := func(x int) color.NRGBA { return color.NRGBAModel.Convert(im.At(x, 1)).(color.NRGBA) }
	if at(0).A != 0 || at(1).A != 0 || at(2) != palette[(45+32)*2] {
		t.Error(at(0), at(1), at(2))
	}
	if !strings.Contains(asked, "BBOX=-20037508.343%2C0.000%2C0.000%2C20037508.343") || !strings.Contains(asked, "TIME=2026-12-30T01%3A35%3A00Z") {
		t.Error(asked)
	}
	size = 10
	if _, err := c.Tile(t.Context(), newest, 1, 0, 0); err == nil {
		t.Error("took a picture of another size")
	}
	// Nothing that is shown has a colour that is hidden.
	for i := (Least + 32) * 2; i < len(palette); i++ {
		if hidden[palette[i]] && i < (75+32)*2 {
			t.Error("hidden", i, palette[i])
		}
	}
	if len(Scale) != 15 {
		t.Error(len(Scale))
	}
}

// Many connections to the service run out. The next one is mostly answered.
func TestTriesAgain(t *testing.T) {
	connectWait = 200 * time.Millisecond
	newest := time.Date(2026, 12, 30, 1, 35, 0, 0, time.UTC)
	var asked, status atomic.Int32
	status.Store(200)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.WriteHeader(int(status.Load()))
		_, _ = fmt.Fprintf(w, `{"meta": {"valid": %q}}`, newest.Format(time.RFC3339))
	}))
	// The first connections are taken, but nothing ever comes back.
	l := &deaf{Listener: srv.Listener}
	l.left.Store(3)
	srv.Listener = l
	srv.StartTLS()
	defer srv.Close()
	fresh := func() *Client {
		c := New(srv.URL)
		c.HTTP.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		return c
	}
	c := fresh()
	for range 3 {
		if at, err := c.Newest(t.Context()); err != nil || !at.Equal(newest) {
			t.Fatal(at, err)
		}
	}
	if n := l.taken.Load(); n != 4 {
		t.Error("it took", n, "connections, and should have kept the one that worked")
	}
	l.left.Store(100)
	if _, err := fresh().Newest(t.Context()); err == nil || !strings.Contains(err.Error(), "does not answer in time") {
		t.Error(err)
	}
	l.left.Store(0)
	for _, x := range []struct{ status, asks int32 }{{503, triesBusy}, {404, 1}} {
		status.Store(x.status)
		asked.Store(0)
		if _, err := c.Newest(t.Context()); err == nil || asked.Load() != x.asks {
			t.Error(x.status, err, asked.Load())
		}
	}
}

type deaf struct {
	net.Listener
	left, taken atomic.Int32
}

func (l *deaf) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return c, err
		}
		l.taken.Add(1)
		if l.left.Add(-1) < 0 {
			return c, nil
		}
	}
}
