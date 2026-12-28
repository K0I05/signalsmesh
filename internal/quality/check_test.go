package quality

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

const road = `{
 "streams": {
  "temperature": {"min": -60, "max": 57, "jump": [{"by":3,"in":"3m"},{"by":15,"in":"30m"}], "stuck": {"for":"6h","by":0.1}, "near": 5,
    "usual": [{"months":[1],"max":25}]},
  "dewpoint": {"min": -60, "max": 35},
  "humidity": {"min": 0, "max": 103, "stuck": {"for":"6h","except":{"min":95}}},
  "wind_speed": {},
  "wind_direction": {"min":0,"max":360,"stuck":{"for":"6h","by":10,"while":{"stream":"wind_speed","above":0.1}}},
  "pavement*.surface_temperature": {"min": -60, "max": 80, "stuck": {"for":"6h","by":0.1,"except":{"min":-0.5,"max":0.5}}},
  "pavement2.surface_temperature": {"min": -50, "max": 80}
 },
 "near": {"km": 30},
 "agree": [
  {"name":"Dew point above air", "ok":"dewpoint <= temperature + 0.5"},
  {"name":"Sensor reports a fault", "ok":"state == 'ok'", "inputs":{"state":"pavement*.sensor"}, "marks":["pavement*.surface_temperature"], "mark":"bad"}
 ],
 "derived": {"road_surface_min": ["pavement*.surface_temperature"]}
}`

var t0 = time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)

type station struct {
	*testing.T
	p    *Profile
	last map[string]Last
	now  time.Time
}

func newStation(t *testing.T, changes string) *station {
	t.Helper()
	s, err := Decode([]byte(road))
	if err != nil {
		t.Fatal(err)
	}
	p := &Profile{Spec: s}
	if changes != "" {
		if p.Changes, err = ParseChanges([]byte(changes)); err != nil {
			t.Fatal(err)
		}
	}
	return &station{t, p, map[string]Last{}, t0}
}

func (s *station) send(at time.Duration, values map[string]any) map[string]Result {
	ts := t0.Add(at)
	if ts.After(s.now) {
		s.now = ts
	}
	out := s.p.Check(s.now, ts, values, s.last)
	for k, l := range s.last { // the state survives being stored
		var st State
		if err := json.Unmarshal([]byte(l.State.Encode()), &st); err != nil {
			s.Fatal(err)
		}
		l.State = st
		s.last[k] = l
	}
	return out
}

func (s *station) want(r map[string]Result, stream string, m Mark, checks ...string) {
	s.Helper()
	got, ok := r[stream]
	if !ok || got.Mark != m || !slices.Equal(got.Checks, checks) {
		s.Errorf("%s: %v %v (checked %v), want %v %v", stream, got.Mark, got.Checks, ok, m, checks)
	}
}

func TestRange(t *testing.T) {
	s := newStation(t, "")
	r := s.send(0, map[string]any{"temperature": 727.9, "dewpoint": -3.0, "other": 5.0})
	s.want(r, "temperature", Bad, CheckRange)
	s.want(r, "dewpoint", Good)
	if _, ok := r["other"]; ok {
		t.Error("a stream without limits was checked")
	}
	r = s.send(time.Minute, map[string]any{"temperature": -2.0}) // no jump from an impossible value
	s.want(r, "temperature", Good)
	r = s.send(2*time.Minute, map[string]any{"temperature": 26.0})
	s.want(r, "temperature", Suspect, CheckUsual, CheckJump)
	r = s.send(3*time.Minute, map[string]any{"pavement2.surface_temperature": -55.0, "pavement1.surface_temperature": -55.0})
	s.want(r, "pavement2.surface_temperature", Bad, CheckRange) // its own name beats the pattern
	s.want(r, "pavement1.surface_temperature", Good)
}

func TestJump(t *testing.T) {
	s := newStation(t, "")
	temp := func(at time.Duration, v float64) map[string]Result {
		return s.send(at, map[string]any{"temperature": v})
	}
	s.want(temp(0, 0), "temperature", Good)
	s.want(temp(time.Minute, 10), "temperature", Suspect, CheckJump)
	s.want(temp(2*time.Minute, 0.5), "temperature", Good) // back where it was
	s.want(temp(3*time.Minute, 10), "temperature", Suspect, CheckJump)
	s.want(temp(4*time.Minute, 10.2), "temperature", Suspect, CheckJump)
	s.want(temp(5*time.Minute, 10.1), "temperature", Good) // three in a row: it is so
	s.want(temp(6*time.Minute, 10.3), "temperature", Good)
	s.want(temp(66*time.Minute, -15), "temperature", Good) // 25 in an hour, 30 are possible
	s.want(temp(96*time.Minute, 1), "temperature", Suspect, CheckJump)
	s.want(temp(96*time.Minute, 1), "temperature", Suspect, CheckJump) // sent again
	if s.last["temperature"].State.NewN != 1 {
		t.Error("a repeated reading counted twice")
	}
}

func TestStuck(t *testing.T) {
	s := newStation(t, "")
	var r map[string]Result
	for i := range 13 {
		r = s.send(time.Duration(i)*30*time.Minute, map[string]any{"temperature": 4.02 + 0.03*float64(i%2), "humidity": 97.0,
			"pavement1.surface_temperature": 0.0, "wind_speed": 0.0, "wind_direction": 90.0})
		if i < 12 {
			s.want(r, "temperature", Good)
		}
	}
	s.want(r, "temperature", Suspect, CheckStuck)
	s.want(r, "humidity", Good)
	s.want(r, "pavement1.surface_temperature", Good)
	s.want(r, "wind_direction", Good)
	r = s.send(7*time.Hour, map[string]any{"temperature": 4.3})
	s.want(r, "temperature", Good)
	for i := range 14 {
		r = s.send(8*time.Hour+time.Duration(i)*30*time.Minute, map[string]any{"wind_speed": 3.0, "wind_direction": 90.0 + float64(i%3)})
	}
	s.want(r, "wind_direction", Suspect, CheckStuck)
	// The same value after a long silence proves nothing.
	r = s.send(30*time.Hour, map[string]any{"temperature": 4.3})
	s.want(r, "temperature", Good)
}

func TestAgree(t *testing.T) {
	s := newStation(t, "")
	r := s.send(0, map[string]any{"temperature": 1.0, "dewpoint": 3.0})
	s.want(r, "temperature", Suspect, "Dew point above air")
	s.want(r, "dewpoint", Suspect, "Dew point above air")
	// Compared with a reading that came a little earlier.
	r = s.send(time.Minute, map[string]any{"dewpoint": 0.0})
	s.want(r, "dewpoint", Good)
	r = s.send(2*time.Minute, map[string]any{"dewpoint": 2.0})
	s.want(r, "dewpoint", Suspect, "Dew point above air")
	r = s.send(time.Hour, map[string]any{"dewpoint": 2.0}) // too long ago
	s.want(r, "dewpoint", Good)
	r = s.send(2*time.Hour, map[string]any{"temperature": 727.9, "dewpoint": 2.0}) // nothing to go by
	s.want(r, "dewpoint", Good)
}

func TestFaultAndDerived(t *testing.T) {
	s := newStation(t, "")
	r := s.send(0, map[string]any{"pavement1.surface_temperature": -1.0, "pavement1.sensor": "short circuit",
		"pavement2.surface_temperature": -2.0, "pavement2.sensor": "ok", "road_surface_min": -2.0})
	s.want(r, "pavement1.surface_temperature", Bad, "Sensor reports a fault")
	s.want(r, "pavement2.surface_temperature", Good)
	s.want(r, "road_surface_min", Suspect, CheckDerived)
	sum := s.p.Summary(t0, r, s.last)
	if sum[StreamBad] != 1.0 || sum[StreamSuspect] != 0.0 || sum[StreamPercent] != 50.0 {
		t.Errorf("summary %v", sum)
	}
	r = s.send(time.Minute, map[string]any{"pavement1.surface_temperature": -1.0, "pavement1.sensor": "short circuit", "road_surface_min": -1.0})
	s.want(r, "road_surface_min", Bad, CheckDerived)
}

func TestNeighbours(t *testing.T) {
	s := newStation(t, "")
	others := []float64{1, 2, 3}
	s.p.Neighbours = func(string, time.Time) []float64 { return others }
	s.want(s.send(0, map[string]any{"temperature": 9.0}), "temperature", Suspect, CheckNear)
	others = []float64{1, 2, 30} // they disagree
	s.want(s.send(time.Minute, map[string]any{"temperature": 9.0}), "temperature", Good)
	others = []float64{2}
	s.want(s.send(2*time.Minute, map[string]any{"temperature": 9.0}), "temperature", Good)
}

func TestHolds(t *testing.T) {
	s := newStation(t, "")
	until := t0.Add(time.Hour)
	s.p.Holds = []Hold{{Stream: "temperature", Mark: Good}, {Stream: "dewpoint", Mark: Bad, Until: &until}, {Stream: "other", Mark: Bad}}
	r := s.send(0, map[string]any{"temperature": 30.0, "dewpoint": 3.0, "other": 1.0})
	s.want(r, "temperature", Good, CheckUsual)
	s.want(r, "dewpoint", Bad, CheckOperator)
	s.want(r, "other", Bad, CheckOperator)
	r = s.send(2*time.Hour, map[string]any{"temperature": 727.9, "dewpoint": 3.0})
	s.want(r, "temperature", Bad, CheckRange) // no trust makes this possible
	s.want(r, "dewpoint", Good)
}

func TestLate(t *testing.T) {
	s := newStation(t, "")
	s.send(time.Hour, map[string]any{"temperature": 1.0})
	r := s.send(0, map[string]any{"temperature": 20.0})
	if !r["temperature"].Late {
		t.Error("not late")
	}
	s.want(r, "temperature", Good)
	s.want(s.send(0, map[string]any{"temperature": 90.0}), "temperature", Bad, CheckRange)
	if s.last["temperature"].Value != 1.0 {
		t.Error("a late reading replaced the newest")
	}
}

func TestChanges(t *testing.T) {
	s := newStation(t, `{"temperature":{"max":20,"jump":null},"dewpoint":{"off":true}}`)
	s.want(s.send(0, map[string]any{"temperature": 0.0}), "temperature", Good)
	r := s.send(time.Minute, map[string]any{"temperature": 19.0, "dewpoint": 99.0})
	s.want(r, "temperature", Good)
	if _, ok := r["dewpoint"]; ok {
		t.Error("checked although it is off")
	}
	s.want(s.send(2*time.Minute, map[string]any{"temperature": 21.0}), "temperature", Bad, CheckRange)
	if l := s.p.LimitsOf("temperature"); *l.Min != -60 {
		t.Error("the rest of the limits are gone")
	}
	if b := s.p.Spec.Streams["temperature"]; *b.Max != 57 || len(b.Jump) != 2 {
		t.Error("the shared limits changed")
	}
}

func TestDecodeErrors(t *testing.T) {
	for _, c := range []string{
		`{}`,
		`{"streams":{"a**":{}}}`,
		`{"streams":{"quality.bad":{}}}`,
		`{"streams":{"a":{"min":3,"max":1}}}`,
		`{"streams":{"a":{"near":3}}}`,
		`{"streams":{"a":{"jump":[{"by":3,"in":"5m"},{"by":2,"in":"10m"}]}}}`,
		`{"streams":{"a":{"stuck":{"for":"1s"}}}}`,
		`{"streams":{"a":{"usual":[{"months":[13]}]}}}`,
		`{"streams":{"a":{}},"agree":[{"name":"x","ok":"a <"}]}`,
		`{"streams":{"a":{}},"agree":[{"name":"range","ok":"a < 1"}]}`,
		`{"streams":{"a":{}},"agree":[{"name":"x","ok":"a < 1","mark":"good"}]}`,
		`{"streams":{"a":{}},"derived":{"b":[]}}`,
	} {
		if _, err := Decode([]byte(c)); err == nil {
			t.Errorf("accepted %s", c)
		}
	}
	for _, c := range []string{`[]`, `{"a":{"mn":1}}`, `{"a":{"min":5,"max":1}}`, `{"a*":{}}`} {
		if _, err := ParseChanges([]byte(c)); err == nil {
			t.Errorf("accepted changes %s", c)
		}
	}
}
