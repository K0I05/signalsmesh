package ntcip

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/K0I05/its-simulators/sim/ascsim"

	"github.com/K0I05/signalsmesh/internal/signalperf"
)

// TestSignalEvents compares the log with what the simulated controller
// itself says it does at every tenth of a second.
func TestSignalEvents(t *testing.T) {
	for version := 1; version <= 2; version++ {
		x := newIntersection(t, ascsim.Config{Version: version}, morning)
		x.clock.Add(int64(3 * time.Minute)) // past the start-up flash
		const every = 200 * time.Millisecond
		var log []signalperf.Event
		type truth struct {
			greens  int
			seconds float64
		}
		phases, was := map[int]*truth{}, map[int]string{}
		vehicles, detector := 0, true
		from := time.Unix(0, x.clock.Load()).UTC().Truncate(time.Second)
		for i := range 12 * 60 * 10 {
			x.clock.Add(int64(100 * time.Millisecond))
			s := x.sim.State()
			for _, p := range s.Phases {
				if phases[p.Phase] == nil {
					phases[p.Phase] = &truth{}
				}
				if p.Color == "green" {
					phases[p.Phase].seconds += 0.1
					if was[p.Phase] == "red" {
						phases[p.Phase].greens++
					}
				}
				was[p.Phase] = p.Color
			}
			for _, d := range s.Detectors {
				if d.Detector == 10 {
					if d.On && !detector {
						vehicles++
					}
					detector = d.On
				}
			}
			if i%2 == 1 {
				e, err := x.client.ReadSignalEvents()
				if err != nil {
					t.Fatal(err)
				}
				log = append(log, e...)
			}
		}
		to := time.Unix(0, x.clock.Load()).UTC()
		setup, _ := signalperf.ParseSetup(json.RawMessage(`{"detectors": [{"detector": 10, "phase": 2, "use": "arrivals", "seconds": 4}, {"detector": 2, "phase": 2, "use": "stop_line"}]}`))
		r := signalperf.Analyze(log, from, to, setup, 2)
		if len(r.Phases) != 8 || math.Abs(r.Recorded-720) > 2 {
			t.Fatalf("version %d: %d phases, %v s recorded", version, len(r.Phases), r.Recorded)
		}
		for _, p := range r.Phases {
			want := phases[p.Phase]
			if d := want.greens - p.Greens; d < 0 || d > 1 { // the last may not be over
				t.Errorf("version %d: phase %d had %d greens, the log has %d", version, p.Phase, want.greens, p.Greens)
			}
			if mean, real := p.GreenSeconds/float64(p.Greens), want.seconds/float64(max(want.greens, 1)); math.Abs(mean-real) > real*0.15+every.Seconds() {
				t.Errorf("version %d: phase %d is green for %.1f s, the log says %.1f", version, p.Phase, real, mean)
			}
			if known := p.GapOuts + p.MaxOuts + p.ForceOffs; version == 2 && known != p.Greens || version == 1 && known != 0 {
				t.Errorf("version %d: phase %d: %d of %d greens have a reason", version, p.Phase, known, p.Greens)
			}
		}
		seen := 0
		for _, e := range log {
			if e.Code == signalperf.DetectorOn && e.Param == 10 {
				seen++
			}
		}
		if vehicles < 50 || seen < vehicles-1 || seen > vehicles {
			t.Errorf("version %d: %d vehicles came, the log has %d", version, vehicles, seen)
		}
		if p := r.Phases[1]; p.Cycles < 5 || p.Vehicles < 40 || p.OnGreen+p.OnYellow+p.OnRed != p.Vehicles || p.Checked < 5 || p.OnGreen == 0 || p.OnRed == 0 {
			t.Errorf("version %d: phase 2: %+v", version, p)
		}

		// After a while without an answer it doesn't guess what went on.
		x.clock.Add(int64(5 * time.Second))
		e, err := x.client.ReadSignalEvents()
		if err != nil || len(e) == 0 || e[0].Code != signalperf.Interrupted {
			t.Fatalf("after a gap: %v %v", e, err)
		}
		for _, y := range e {
			if y.Code < signalperf.PatternChange {
				t.Errorf("after a gap: made up %v", y)
			}
		}
	}
}

func TestSignalDetectors(t *testing.T) {
	x := newIntersection(t, ascsim.Config{}, morning)
	x.read()
	list := x.client.SignalAttributes().Detectors
	if len(list) != 12 || list[1] != (SignalDetector{2, 2, true}) || list[8] != (SignalDetector{10, 2, false}) {
		t.Errorf("detectors %+v", list)
	}
}
