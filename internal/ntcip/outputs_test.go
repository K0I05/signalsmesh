package ntcip

import (
	"maps"
	"net"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/dmssim"
)

func TestReadOutputs(t *testing.T) {
	for _, version := range []string{"1", "2c"} {
		var dev Server
		dev.AddZone(1, 20*time.Second)
		dev.AddZone(4, 20*time.Second)
		dev.SetOutput(1, 1, false)
		dev.SetOutput(8, 4, true)
		dev.SetOutput(9, 4, true)
		dev.SetZoneStatus(4, 10)
		if err := dev.Listen("127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		c := NewClient(Options{Address: dev.Addr(), Version: version})
		got, errs := c.ReadOutputs([]int{1, 8, 9})
		want := map[string]any{"output1": false, "output1.status": "ok", "output8": true,
			"output8.status": "sensor_failure", "output9": true, "output9.status": "sensor_failure"}
		if len(errs) > 0 || !maps.Equal(got, want) {
			t.Errorf("version %s: %v %v", version, got, errs)
		}
		dev.SetOutput(1, 1, true)
		dev.SetOutput(8, 4, false)
		if got, _ = c.ReadOutputs([]int{1, 8}); got["output1"] != true || got["output8"] != false {
			t.Errorf("version %s after a change: %v", version, got)
		}
		if got, errs = c.ReadOutputs([]int{1, 20}); len(errs) != 1 || got["output1"] != true {
			t.Errorf("version %s, an output it lacks: %v %v", version, got, errs)
		}
		// The standard has a byte; some equipment may have a number.
		if b, ok := dev.Get(outputState + ".1").(string); !ok || len(b) != 1 {
			t.Errorf("the device holds %v, not one byte", b)
		}
		dev.Set(outputState+".1", 0x81)
		if got, _ = c.ReadOutputs([]int{1, 8}); got["output1"] != true || got["output8"] != true {
			t.Errorf("version %s, as a number: %v", version, got)
		}
		c.Close()
		dev.Close()
	}
}

// Reading the pictures of fonts can take long. A warning can't wait for it.
func TestMessagesGoBeforePictures(t *testing.T) {
	s, err := dmssim.New(dmssim.Config{Version: 2})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(t.Context(), conn)
	c := NewClient(Options{Address: conn.LocalAddr().String()})
	defer c.Close()
	pictures := func() int {
		if _, errs := c.ReadSign(); len(errs) > 0 {
			t.Fatal(errs)
		}
		out, err := c.SignAttributes()
		if err != nil {
			t.Fatal(err)
		}
		return max(len(out)-1, 0)
	}
	c.urgent.Add(1)
	if n := pictures(); n != 0 {
		t.Errorf("read %d pictures while a message waits", n)
	}
	c.urgent.Add(-1)
	if n := pictures(); n == 0 {
		t.Error("read no pictures afterwards")
	}
}

// An output that can be on without a detection has to say so.
func TestOutputsOnWithoutDetection(t *testing.T) {
	var dev Server
	dev.AddZone(1, 20*time.Second)
	dev.SetOutput(1, 1, true)
	dev.SetOutput(2, 0, true) // tied to no zone, so nothing tells of its faults
	dev.SetOutput(3, 0, true)
	dev.SetOutput(4, 1, true)
	dev.SetOutputMode(1, true, false)
	dev.SetOutputMode(2, true, false)
	dev.SetOutputMode(3, false, false)
	dev.SetOutputMode(4, false, true)
	if err := dev.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	c := NewClient(Options{Address: dev.Addr()})
	defer c.Close()
	got, errs := c.ReadOutputs([]int{1, 2, 3, 4})
	for n, want := range map[string]any{"output1": "ok", "output2": "failsafe_on", "output3": nil, "output4": "forced_on"} {
		if got[n] != true || got[n+".status"] != want {
			t.Errorf("%s: %v %v, want %v (%v)", n, got[n], got[n+".status"], want, errs)
		}
	}
}
