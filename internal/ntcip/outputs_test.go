package ntcip

import (
	"maps"
	"testing"
	"time"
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
		c.Close()
		dev.Close()
	}
}
