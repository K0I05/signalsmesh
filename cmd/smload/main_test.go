package main

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"
)

// allowAll lets every client connect and use every topic.
type allowAll struct{ mochi.HookBase }

func (*allowAll) ID() string { return "allow-all" }

func (*allowAll) Provides(b byte) bool {
	return b == mochi.OnConnectAuthenticate || b == mochi.OnACLCheck
}

func (*allowAll) OnConnectAuthenticate(*mochi.Client, packets.Packet) bool { return true }

func (*allowAll) OnACLCheck(*mochi.Client, string, bool) bool { return true }

func TestSendIsAnswered(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := mochi.New(nil)
	if err := srv.AddHook(new(allowAll), nil); err != nil {
		t.Fatal(err)
	}
	if err := srv.AddListener(listeners.NewNet("test", ln)); err != nil {
		t.Fatal(err)
	}
	if err := srv.Serve(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	c, r, err := dial(&net.Dialer{Timeout: 5 * time.Second}, ln.Addr().String(), "dev-1", "token")
	if err != nil {
		t.Fatal(err)
	}
	defer c.net.Close()
	if err := c.subscribe("sm/v1/commands/dev-1"); err != nil {
		t.Fatal(err)
	}
	res := &results{end: time.Now().Add(time.Hour)}
	go c.read(r, res.add)
	next := 0
	sent, errs := send([]*conn{c}, &next, 200, 500*time.Millisecond, 3)
	if sent == 0 || sent > 100 || errs != 0 {
		t.Fatalf("sent %d, errors %d", sent, errs)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		res.mu.Lock()
		n := len(res.lat)
		res.mu.Unlock()
		if n == int(sent) {
			if left := c.forget(); left != 0 {
				t.Fatalf("%d still marked as waiting", left)
			}
			return
		}
	}
	t.Fatalf("not all of %d messages were answered", sent)
}

func TestSample(t *testing.T) {
	var got map[string]float64
	if err := json.Unmarshal(sample(5), &got); err != nil || len(got) != 5 {
		t.Fatalf("%v %v", got, err)
	}
}

func TestPercentile(t *testing.T) {
	var l []time.Duration
	for i := range 100 {
		l = append(l, time.Duration(i+1)*time.Millisecond)
	}
	if p := percentile(l, .95); p != 96*time.Millisecond {
		t.Fatal(p)
	}
	if percentile(nil, .5) != 0 {
		t.Fatal("empty")
	}
}
