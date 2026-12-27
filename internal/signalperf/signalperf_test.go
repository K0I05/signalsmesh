package signalperf

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var start = time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)

// at makes events from lines of seconds, code and parameter.
func at(lines ...[3]float64) []Event {
	var out []Event
	for _, l := range lines {
		out = append(out, Event{start.Add(time.Duration(l[0]*10) * Resolution), int(l[1]), int(l[2])})
	}
	return out
}

func near(a, b float64) bool { return a-b < 0.05 && b-a < 0.05 }

// Three cycles of phase 2: green at 30, 90 and 150 for 20 s, yellow for 4 s.
func cycles() [][3]float64 {
	var out [][3]float64
	for _, t := range []float64{30, 90, 150} {
		out = append(out, [3]float64{t, GreenBegins, 2}, [3]float64{t + 20, ForceOff, 2}, [3]float64{t + 20, GreenEnds, 2}, [3]float64{t + 20, YellowBegins, 2},
			[3]float64{t + 24, YellowEnds, 2}, [3]float64{t + 24, RedClearBegins, 2}, [3]float64{t + 25.5, RedClearEnds, 2})
	}
	return out
}

func analyze(t *testing.T, setup string, lines ...[3]float64) Report {
	t.Helper()
	s, err := ParseSetup(json.RawMessage(setup))
	if err != nil {
		t.Fatal(err)
	}
	events := at(lines...)
	for i := 1; i < len(events); i++ { // stable, like the log that is kept
		for j := i; j > 0 && events[j].Time.Before(events[j-1].Time); j-- {
			events[j], events[j-1] = events[j-1], events[j]
		}
	}
	return Analyze(events, start, start.Add(time.Hour), s, 2)
}

func TestArrivals(t *testing.T) {
	log := cycles()
	// 5 s from the stop line. Reds are 54-90 and 114-150.
	for _, on := range []float64{10 /* before the first whole cycle */, 65 /* at 70: red, waits 20 */, 85 /* at 90: green */, 100 /* at 105: green */, 106, /* at 111: yellow */
		144 /* at 149: red, waits 1 */, 160 /* at 165: green */} {
		log = append(log, [3]float64{on, DetectorOn, 10}, [3]float64{on + 0.4, DetectorOff, 10})
	}
	r := analyze(t, `{"detectors": [{"detector": 10, "phase": 2, "use": "arrivals", "seconds": 5}]}`, log...)
	if len(r.Phases) != 1 {
		t.Fatalf("phases %+v", r.Phases)
	}
	p := r.Phases[0]
	if p.Cycles != 2 || p.Vehicles != 6 || p.OnGreen != 3 || p.OnRed != 2 || p.OnYellow != 1 || !near(p.DelaySeconds, 21) || !near(p.CycleSeconds, 120) || !near(p.CycleGreen, 40) {
		t.Errorf("phase %+v", p)
	}
	if len(r.Cycles) != 2 || r.Cycles[0] != (Cycle{54_000, 90_000, 110_000, 114_000}) || len(r.Arrivals) != 6 || r.Arrivals[0] != 70_000 {
		t.Errorf("cycles %v, arrivals %v", r.Cycles, r.Arrivals)
	}
	if len(r.Bins) != 1 || r.Bins[0] != (Bin{0, 3, 1, 2}) {
		t.Errorf("bins %v", r.Bins)
	}
	if len(r.Greens) != 3 || r.Greens[0].Why != "force_off" || !near(r.Greens[0].Seconds, 20) || !near(r.Greens[0].Split, 25.5) || p.ForceOffs != 3 {
		t.Errorf("greens %+v", r.Greens)
	}
	if v := p.Streams(); v["phase2.arrivals_on_green"] != 50.0 || v["phase2.arrival_delay"] != 3.5 || v["phase2.at_limit"] != 100.0 || v["phase2.split_failures"] != nil {
		t.Errorf("streams %v", v)
	}
}

// A hole in the log must not join two cycles into a long one, or make up a
// green that nobody saw begin.
func TestInterrupted(t *testing.T) {
	for name, hole := range map[string][][3]float64{"said": {{70, Interrupted, 0}}, "flash": {{70, FlashChange, 3}, {80, FlashChange, 2}}} {
		r := analyze(t, `{"detectors": [{"detector": 10, "phase": 2, "use": "arrivals"}]}`, append(cycles(), hole...)...)
		if p := r.Phases[0]; p.Cycles != 1 || p.Greens != 3 || !near(p.CycleSeconds, 60) {
			t.Errorf("%s: %+v", name, p)
		}
	}
	silent := append(cycles(), [3]float64{1000, GreenBegins, 2}, [3]float64{1020, YellowBegins, 2}, [3]float64{1024, YellowEnds, 2})
	if r := analyze(t, ``, silent...); r.Phases[0].Cycles != 2 || r.Recorded > 200 {
		t.Errorf("after silence %+v, %v s recorded", r.Phases[0], r.Recorded)
	}
	quiet := append(silent, [3]float64{500, Alive, 0}, [3]float64{900, Alive, 0})
	if r := analyze(t, ``, quiet...); r.Phases[0].Cycles != 3 || !near(r.Recorded, 994) {
		t.Errorf("when all is quiet %+v, %v s recorded", r.Phases[0], r.Recorded)
	}
	// Begun before the log does.
	if r := analyze(t, ``, [3]float64{0, Interrupted, 0}, [3]float64{5, GreenEnds, 2}, [3]float64{9, YellowEnds, 2}); len(r.Phases) != 0 {
		t.Errorf("made up %+v", r.Phases)
	}
}

func TestSplitFailures(t *testing.T) {
	setup := `{"detectors": [{"detector": 2, "phase": 2, "use": "stop_line"}, {"detector": 3, "phase": 2, "use": "stop_line"}]}`
	log := append(cycles(), [3]float64{200, Alive, 0},
		[3]float64{10, DetectorOn, 2}, [3]float64{58, DetectorOff, 2}, // busy all green, but only 4 of 5 s of the red: exactly at the limit
		[3]float64{80, DetectorOn, 3}, [3]float64{117, DetectorOff, 3}, // 3 of 5 s
		[3]float64{140, DetectorOn, 2}, [3]float64{160, DetectorOff, 2}, [3]float64{174, DetectorOn, 2}, [3]float64{190, DetectorOff, 2}) // half the green
	r := analyze(t, setup, log...)
	if p := r.Phases[0]; p.Checked != 3 || p.Failed != 1 || !r.Greens[0].Failed || r.Greens[1].Failed || r.Greens[2].Failed {
		t.Errorf("%+v %+v", p, r.Greens)
	}
}

func TestWalks(t *testing.T) {
	r := analyze(t, ``, append(cycles(), [3]float64{10, PedCall, 2}, [3]float64{12, PedCall, 2}, [3]float64{30, WalkBegins, 2}, [3]float64{90, WalkBegins, 2},
		[3]float64{140, PedCall, 2}, [3]float64{150, WalkBegins, 2})...)
	if p := r.Phases[0]; p.Walks != 2 || !near(p.WalkWait, 30) || p.LongestWait != 20 || !r.Greens[1].Walk {
		t.Errorf("%+v", p)
	}
}

func TestSetup(t *testing.T) {
	for _, bad := range []string{`[]`, `{"detectors": [{"detector": 0, "phase": 2, "use": "arrivals"}]}`, `{"detectors": [{"detector": 1, "phase": 2, "use": "other"}]}`,
		`{"detectors": [{"detector": 1, "phase": 2, "use": "arrivals", "seconds": -1}]}`,
		`{"detectors": [{"detector": 1, "phase": 2, "use": "arrivals"}, {"detector": 1, "phase": 2, "use": "stop_line"}]}`} {
		if _, err := ParseSetup(json.RawMessage(bad)); err == nil {
			t.Errorf("passes: %s", bad)
		}
	}
}

func TestParseCSV(t *testing.T) {
	halifax, err := time.LoadLocation("America/Halifax")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 6, 1, 11, 0, 0, 100_000_000, time.UTC)
	for _, text := range []string{
		"2026-06-01T11:00:00.1Z,1,2\n",
		"Timestamp, Event Code, Param\r\n2026-06-01 08:00:00.100, 1, 2\r\n",
		"\ufeffSignalID,Timestamp,EventCode,EventParam\n\"7115\",\"2026-06-01 08:00:00.1\",1,2\n",
		"Controller 12\nVersion,3\n6/1/2026 08:00:00.1,1,2\n\n",
	} {
		e, err := ParseCSV(strings.NewReader(text), halifax)
		if err != nil || len(e) != 1 || !e[0].Time.Equal(want) || e[0].Code != 1 || e[0].Param != 2 {
			t.Errorf("%q: %v %v", text, e, err)
		}
	}
	for _, text := range []string{"", "a,b,c\n", "2026-06-01 08:00:00,1,2\nnonsense\n", "2026-06-01 08:00:00,300,2\n", "2026-06-01 08:00:00,1,2\n1,2026-06-01 08:00:00,1,2\n"} {
		if e, err := ParseCSV(strings.NewReader(text), halifax); err == nil {
			t.Errorf("%q passes: %v", text, e)
		}
	}
	e := Event{want, DetectorOn, 300}
	if back, err := ParseCSV(strings.NewReader(string(e.Line())), halifax); err != nil || !back[0].Time.Equal(want) || back[0].Param != 300 {
		t.Errorf("%s: %v %v", e.Line(), back, err)
	}
}

func TestPack(t *testing.T) {
	events := at([3]float64{59.9, 82, 300}, [3]float64{1, 7, 2}, [3]float64{1, 8, 2}, [3]float64{1, 1, 4})
	b, n := Pack(nil, start, events[:2])
	b, m := Pack(b, start, events) // half of it again
	out := Unpack(nil, start, b)
	if n != 2 || m != 2 || len(out) != 4 || out[0] != events[1] || out[1] != events[2] || out[2] != events[3] || out[3] != events[0] {
		t.Errorf("%d %d %v", n, m, out)
	}
}
