package flood

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func at(minutes float64) time.Time { return t0.Add(time.Duration(minutes * float64(time.Minute))) }

func setup(t *testing.T, raw string) Setup {
	t.Helper()
	s, err := ParseSetup(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const culvert = `{"enabled": true, "device": "d", "stream": "level", "road": 2}`

func TestSetup(t *testing.T) {
	s := setup(t, culvert)
	if s.Reads != Level || s.Unit != "m" || s.Lead != 30 || *s.Watch != 1.5 {
		t.Fatal(s)
	}
	down := setup(t, `{"device": "d", "stream": "distance", "reads": "distance", "unit": "cm", "zero": 3, "road": 2}`)
	if h := down.Height(250); math.Abs(h-0.5) > 1e-9 {
		t.Fatal(h)
	}
	for _, bad := range []string{`{}`, `[]`, `{"device": "d"}`, `{"device": "d", "stream": "s", "road": 2, "unit": "yd"}`, `{"device": "d", "stream": "s", "road": 2, "watch": 2}`,
		`{"device": "d", "stream": "s", "road": 2, "reads": "distance", "zero": 1}`, `{"device": "d", "stream": "s", "road": 2, "lead": 1}`,
		`{"device": "d", "stream": "s", "road": 2, "rain": {"device": "g"}}`, `{"device": "d", "stream": "s", "road": 2, "rain": {"device": "g", "stream": "r", "counts": "buckets"}}`} {
		if _, err := ParseSetup(json.RawMessage(bad)); err == nil {
			t.Error("taken:", bad)
		}
	}
}

// play judges a course of the water minute by minute and returns when each
// level began.
func play(s Setup, minutes int, height func(m int) float64) (began map[int]int, last *State) {
	began = map[int]int{}
	var list []Reading
	for m := range minutes {
		list = append(list, Reading{at(float64(m)), height(m)})
		x := Judge(list[max(0, len(list)-40):], s, last)
		if _, ok := began[x.Level]; !ok {
			began[x.Level] = m
		}
		last = x
	}
	return began, last
}

func TestRise(t *testing.T) {
	s := setup(t, culvert)
	// Still for an hour, then 1.2 m/h from 0.8 m on: at the road after an hour.
	began, last := play(s, 130, func(m int) float64 {
		wave := 0.01 * math.Sin(float64(m)*2.3)
		if m == 40 || m == 90 {
			return 3 // a leaf below the sensor
		}
		return 0.8 + max(0, float64(m-60))/60*1.2 + wave
	})
	if b := began[High]; b < 62 || b > 80 {
		t.Error("high water at", b)
	}
	if b := began[AtRisk]; b < 84 || b > 95 { // 30 minutes before is minute 90
		t.Error("at risk at", b)
	}
	if b := began[OnRoad]; b < 118 || b > 124 {
		t.Error("on the road at", b)
	}
	if last.Below >= 0 || last.Until != nil || math.Abs(last.Rise-1.2) > 0.15 {
		t.Error(last)
	}
}

func TestCalm(t *testing.T) {
	s := setup(t, culvert)
	began, last := play(s, 24*60, func(m int) float64 { return 1 + 0.02*math.Sin(float64(m)*1.7) })
	if len(began) != 1 || last.Level != Normal {
		t.Fatal(began, last)
	}
}

// Water that goes down ends a level only after a while, and silence never.
func TestFall(t *testing.T) {
	s := setup(t, culvert)
	list := []Reading{{at(0), 2.1}, {at(1), 2.1}, {at(2), 2.1}}
	x := Judge(list, s, nil)
	if x.Level != OnRoad {
		t.Fatal(x)
	}
	for m := 3; m < 20; m++ {
		list = append(list, Reading{at(float64(m)), 1.2})
		x = Judge(list, s, x)
		if want := map[bool]int{true: OnRoad, false: Normal}[m < 14]; x.Level != want {
			t.Fatal(m, x)
		}
	}
	if y := Judge(list, s, x); y != x {
		t.Fatal(y)
	}
	if y := Judge(nil, s, x); y != x {
		t.Fatal(y)
	}
}

func TestFell(t *testing.T) {
	list := []Reading{{at(-60), 6}, {at(-30), 6}, {at(0), 12}, {at(30), 0}, {at(60), 1}}
	for counts, want := range map[string]float64{Rate: 6.5, Amount: 13, Counter: 7} {
		// Rate: half an hour of 12, one of 0 and one of 1. Counter: 6, starts again at 0, 1.
		if v := Fell(list, counts, at(-30), at(60)); v != want {
			t.Error(counts, v)
		}
	}
}

func TestEvents(t *testing.T) {
	s := setup(t, culvert)
	var bins []Reading
	for m := 0; m < 24*60; m += 10 {
		h := 0.8
		switch {
		case m >= 60 && m < 180:
			h = 1.6
		case m >= 200 && m < 240: // the same storm
			h = 2.2
		case m >= 900:
			h = 1.7
		}
		bins = append(bins, Reading{at(float64(m)), h})
	}
	list := Events(bins, s, nil)
	if len(list) != 2 || !list[0].Ended || list[1].Ended {
		t.Fatal(list)
	}
	if e := list[0]; !e.Began.Equal(at(60)) || !e.Reached.Equal(at(200)) || e.Peak != 2.2 || e.Minutes != 40 || !e.Last.Equal(at(230)) {
		t.Fatal(e)
	}
	// In two parts it comes out the same.
	first := Events(bins[:21], s, nil)
	if rest := Events(bins[21:], s, &first[0]); len(rest) != 2 || rest[0].Minutes != 40 || rest[0].Peak != 2.2 || !rest[0].Ended {
		t.Fatal(rest)
	}
}
