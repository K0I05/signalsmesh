package parking

import (
	"encoding/json"
	"testing"
	"time"
)

var day = time.Date(2026, 6, 10, 0, 0, 0, 0, time.UTC) // a Wednesday

func at(h float64) time.Time { return day.Add(time.Duration(h * float64(time.Hour))) }

func TestSetup(t *testing.T) {
	good := `{"enabled": true, "spaces": 12, "sensors": {"lot": "a"}, "stream": "occupied"}`
	s, err := ParseSetup(json.RawMessage(good))
	if err != nil || s.Almost != 85 || s.Full != 95 || s.Counts != Spaces || s.To != "24:00" {
		t.Fatal(s, err)
	}
	for _, bad := range []string{`{}`, `[]`, `{"spaces": 5}`, `{"spaces": 5, "counts": "guess"}`, `{"spaces": 5, "counts": "taken", "device": "x"}`,
		`{"spaces": 5, "counts": "gates", "gates": [{"device": "x", "stream": "in"}]}`,
		`{"spaces": 5, "counts": "gates", "gates": [{"device": "x", "stream": "in"}, {"device": "x", "stream": "out", "out": true}]}`,
		`{"spaces": 5, "counts": "gates", "gates": [{"device": "x", "stream": "in"}, {"device": "x", "stream": "out", "out": true}], "counted": {"at": "2026-06-01T00:00:00Z", "taken": 6}}`,
		`{"spaces": 5, "counts": "free", "device": "x", "stream": "free", "limit": 60}`,
		`{"spaces": 5, "sensors": {"lot": "a"}, "stream": "x", "almost": 96}`, `{"spaces": 5, "sensors": {"lot": "a"}, "stream": "x", "from": "18:00", "to": "08:00"}`,
		`{"spaces": 5, "sensors": {"lot": "a"}, "stream": "x", "tz": "Moon"}`, `{"spaces": 5, "sensors": {"lot": "a"}, "stream": "x", "days": [0]}`} {
		if _, err := ParseSetup(json.RawMessage(bad)); err == nil {
			t.Error("accepted", bad)
		}
	}
}

func TestHoursOfSpaces(t *testing.T) {
	s := Setup{Spaces: 2, Counts: Spaces, Full: 95, Almost: 85}
	list := OfSpaces([][]Reading{
		{{at(-1), 0}, {at(1), 1}, {at(1.25), 1}, {at(2), 0}}, // repeats itself
		{{at(-1), 0}, {at(1.5), 1}, {at(3), 0}},
	})
	h := Hours(list, s, at(0), at(4))
	if len(h) != 4 || h[0].Used != 0 || h[1].Used != 75 || h[1].Full != 30 || h[1].Came != 2 || h[2].Used != 50 || h[2].Full != 0 || h[3].Used != 0 || h[3].Known != 60 {
		t.Fatal(h)
	}
	// Sensors that fell silent say nothing after a day.
	if h = Hours(list, s, at(26), at(40)); len(h) != 3 || h[1].Known != 60 || h[2].Hour != at(28) {
		t.Fatal(h)
	}
}

func TestHoursOfGates(t *testing.T) {
	gates := []Gate{{Device: "a"}, {Device: "a", Out: true}}
	s := Setup{Spaces: 10, Counts: Gates, Full: 95, Almost: 85}
	// 4 cars at midnight; 5 come at 1, 3 leave at 2, the counter starts again, 9 come at 3 of which one cannot be.
	list, n := OfGates([][]Reading{{{at(-1), 100}, {at(1), 105}, {at(3), 9}}, {{at(-1), 50}, {at(2), 53}}}, gates, s, at(0), 4)
	h := Hours(list, s, at(0), at(4))
	if n != 10 || len(h) != 4 || h[0].Used != 40 || h[1].Used != 90 || h[2].Used != 60 || h[3].Used != 100 || h[3].Full != 60 || h[1].Came != 5 {
		t.Fatal(n, h)
	}
	if list, n = OfGates([][]Reading{nil, {{at(0), 1}, {at(1), 9}}}, gates, s, at(0), 4); n != 0 {
		t.Fatal(n, list) // not less than none
	}
}

func TestHoursOfACount(t *testing.T) {
	s := Setup{Spaces: 200, Counts: Free, Full: 95, Almost: 85}
	h := Hours(OfCount([]Reading{{at(0), 200}, {at(0.5), 100}, {at(1), -3}}, s), s, at(0), at(2))
	if len(h) != 2 || h[0].Used != 25 || h[1].Used != 100 {
		t.Fatal(h)
	}
}

func TestLevels(t *testing.T) {
	s := Setup{Full: 95, Almost: 85}
	a := Judge(90, 100, s, at(1), nil)
	b := Judge(96, 100, s, at(2), a)
	c := Judge(80, 100, s, at(2.01), b)
	d := Judge(80, 100, s, at(2.1), c)
	if a.Level != Almost || b.Level != Full || b.Since != at(2) || c.Level != Full || c.Better == nil || c.Free != 20 || d.Level != Room || d.Since != at(2.1) {
		t.Fatal(a, b, c, d)
	}
	if x := Judge(3, 3, Setup{Full: 100, Almost: 99}, at(1), nil); x.Level != Full {
		t.Fatal(x)
	}
	if Judge(0, 0, s, at(1), a) != nil {
		t.Fatal("knows something")
	}
}

func TestOverdue(t *testing.T) {
	s := Setup{Limit: 120, From: "08:00", To: "18:00", Days: []int{1, 2, 3, 4, 5}, TZ: "UTC"}
	var p Space
	p.Follow([]Reading{{at(-5), 1}, {at(5), 1}})
	if p.Since != at(-5) {
		t.Fatal(p)
	}
	for h, want := range map[float64]bool{7: false, 9: false, 10.1: true, 17.9: true, 18: false} { // over night it may stay
		if _, over := s.Overdue(p, at(h)); over != want {
			t.Error(h, over)
		}
	}
	p.Follow([]Reading{{at(9), 0}, {at(9.5), 1}, {at(9), 1}})
	if end, over := s.Overdue(p, at(11)); over || end != at(11.5) {
		t.Error(end, over)
	}
	p.Follow([]Reading{{at(72.5), 1}})
	if _, over := s.Overdue(p, at(83)); over {
		t.Error("on a Saturday")
	}
}
