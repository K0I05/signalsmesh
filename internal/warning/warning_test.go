package warning

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const fog = `{"inputs":[
	{"key":"visibility","part":"weather","stream":"visibility","combine":"min","maxAge":"5m"},
	{"key":"wet","part":"weather","stream":"precipitation_type","lost":"no"},
	{"key":"road","part":"weather","stream":"road_surface_min","combine":"min","lost":"yes"}],
	"levels":[
	{"key":"advisory","name":"Advisory","severity":"advisory","raiseAfter":"2m","clearAfter":"5m",
		"any":[{"of":[{"input":"visibility","op":"lt","value":500,"end":600}]}]},
	{"key":"warning","name":"Warning","severity":"warning","clearAfter":"5m",
		"any":[{"of":[{"input":"visibility","op":"lt","value":200,"end":300}]},
			{"need":2,"of":[{"input":"road","op":"lte","value":0},{"input":"wet","op":"in","value":["snow_heavy","rain"]},{"expr":"visibility < 1000"}]}]}],
	"responses":[{"key":"signs","levels":["warning"],"action":"message","part":"signs","text":"FOG {{visibility}} M"}]}`

func parse(t *testing.T, raw string) *Spec {
	t.Helper()
	var s Spec
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatal(err)
	}
	return &s
}

func TestLevels(t *testing.T) {
	s := parse(t, fog)
	if err := s.Validate([]string{"weather", "signs"}, true); err != nil {
		t.Fatal(err)
	}
	if r := s.Responses[0]; r.Priority != 90 || r.Minutes != 60 || r.Repeat.D() != 55*time.Minute {
		t.Fatalf("defaults: %+v", r)
	}
	l, err := Compile(*s)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 29, 6, 0, 0, 0, time.UTC)
	var st State
	look := func(after time.Duration, visibility, wet, road any, want int) Outcome {
		t.Helper()
		now = now.Add(after)
		out := l.Step(&st, map[string]Value{"visibility": {V: visibility}, "wet": {V: wet}, "road": {V: road}}, now)
		if out.Level != want {
			t.Fatalf("at %s: level %d, want %d: %+v", now.Format("15:04"), out.Level, want, out)
		}
		// What is kept must survive being stored.
		raw, _ := json.Marshal(st)
		st = State{}
		if err := json.Unmarshal(raw, &st); err != nil {
			t.Fatal(err)
		}
		return out
	}
	dry := []string{"none"}
	look(0, 5000.0, dry, 5.0, 0)
	look(time.Minute, 450.0, dry, 5.0, 0)    // has to last
	look(time.Minute, 450.0, dry, 5.0, 0)    // a minute
	look(time.Minute, 450.0, dry, 5.0, 1)    // two
	look(time.Minute, 550.0, dry, 5.0, 1)    // not yet past 600
	look(time.Minute, 150.0, dry, 5.0, 2)    // the warning needs no time
	look(time.Minute, 250.0, dry, 5.0, 2)    // nor is it over at 250
	look(time.Minute, 350.0, dry, 5.0, 2)    // this has to last
	look(5*time.Minute, 350.0, dry, 5.0, 1)  // now it is an advisory
	look(time.Minute, nil, dry, 5.0, 1)      // lost: as it was
	look(16*time.Minute, nil, dry, 5.0, 1)   // but not for ever: the time to end begins
	look(5*time.Minute, nil, dry, 5.0, 0)    //
	look(time.Minute, 5000.0, dry, nil, 0)   // one of three
	look(time.Minute, 900.0, dry, nil, 2)    // two: a lost road counts as frozen
	look(5*time.Minute, 5000.0, nil, 5.0, 2) // over, but it has to last
	look(5*time.Minute, 5000.0, nil, 5.0, 0) // a lost wet counts as dry
	two := []string{"none", "Snow_Heavy"}    // of two stations
	out := look(time.Minute, 5000.0, two, -2.0, 2)
	if c := out.Levels[1].Any[1]; !c[0].Met || !c[1].Met || c[2].Met {
		t.Fatalf("conditions: %+v", c)
	}
	st.Manual = &Manual{Level: None, Until: now.Add(10 * time.Minute)}
	if out = look(time.Minute, 5000.0, two, -2.0, 0); out.Worked != 2 {
		t.Fatalf("the readings still say 2: %+v", out)
	}
	st.Manual.Level = "advisory"
	look(time.Minute, 5000.0, two, -2.0, 1)
	look(9*time.Minute, 5000.0, two, -2.0, 2)

	// Other logic starts afresh, but what is on stays on for its time.
	s.Levels[1].Any = s.Levels[1].Any[:1]
	if l, err = Compile(*s); err != nil {
		t.Fatal(err)
	}
	look(time.Second, 5000.0, two, -2.0, 2)
	look(5*time.Minute, 5000.0, two, -2.0, 0)
}

func TestExpressionsWithoutReading(t *testing.T) {
	for _, c := range []struct {
		expr string
		met  bool
	}{{`wet != "none"`, false}, {`wet == null`, true}, {`hour >= 6 and month == 12 and weekday == 2`, true}} {
		s := parse(t, `{"timezone":"America/Halifax","inputs":[{"key":"wet","part":"a","stream":"x","lost":"no"}],
			"levels":[{"key":"on","name":"On","severity":"warning","any":[{"of":[{"expr":"true"}]}]}]}`)
		s.Levels[0].Any[0].Of[0].Expr = c.expr
		if err := s.Validate([]string{"a"}, false); err != nil {
			t.Fatal(err)
		}
		l, _ := Compile(*s)
		// A Tuesday, 6:30 in Halifax.
		out := l.Step(&State{}, map[string]Value{}, time.Date(2026, 12, 29, 10, 30, 0, 0, time.UTC))
		if (out.Level == 1) != c.met {
			t.Errorf("%s: %+v", c.expr, out)
		}
	}
}

func TestRead(t *testing.T) {
	now := time.Date(2026, 12, 29, 6, 0, 0, 0, time.UTC)
	at := func(ago time.Duration, v any) Reading { return Reading{TS: now.Add(-ago), Value: v} }
	doubt := at(0, 1.0)
	doubt.Suspect = true
	a := []Reading{at(9*time.Minute, 100.0), at(4*time.Minute, 200.0), at(0, 600.0)}
	b := []Reading{at(20*time.Minute, 50.0)}
	in := func(f func(*Input)) Input {
		x := Input{Combine: FnMin, MaxAge: Duration(15 * time.Minute), AtLeast: 1}
		f(&x)
		return x
	}
	for name, c := range map[string]struct {
		in   Input
		of   [][]Reading
		want any
		from int
	}{
		"newest":        {in(func(*Input) {}), [][]Reading{a, b}, 600.0, 1},
		"too old":       {in(func(*Input) {}), [][]Reading{b}, nil, 0},
		"both":          {in(func(i *Input) { i.MaxAge = Duration(time.Hour) }), [][]Reading{a, b}, 50.0, 2},
		"average":       {in(func(i *Input) { i.MaxAge, i.Combine = Duration(time.Hour), FnAvg }), [][]Reading{a, b}, 325.0, 2},
		"not enough":    {in(func(i *Input) { i.AtLeast = 2 }), [][]Reading{a, b}, nil, 1},
		"over a period": {in(func(i *Input) { i.Over, i.Fn = Duration(10*time.Minute), FnAvg }), [][]Reading{a}, 300.0, 1},
		"change":        {in(func(i *Input) { i.Over, i.Fn = Duration(10*time.Minute), FnChange }), [][]Reading{a}, 500.0, 1},
		"doubted":       {in(func(i *Input) { i.SkipSuspect = true }), [][]Reading{{at(time.Minute, 7.0), doubt}}, 7.0, 1},
		"doubt counts":  {in(func(*Input) {}), [][]Reading{{at(time.Minute, 7.0), doubt}}, 1.0, 1},
	} {
		if v := c.in.Read(c.of, now); v.V != c.want || v.From != c.from {
			t.Errorf("%s: %+v", name, v)
		}
	}
	if v := in(func(*Input) {}).Read([][]Reading{{at(0, "rain")}, {at(0, "fog")}, {at(0, "rain")}}, now); v.Text() != "fog, rain" || v.From != 3 {
		t.Errorf("texts: %+v", v)
	}
	// Of the past, only what was there then counts.
	if v := in(func(*Input) {}).Read([][]Reading{a}, now.Add(-3*time.Minute)); v.V != 200.0 {
		t.Errorf("past: %+v", v)
	}
}

func TestValidate(t *testing.T) {
	for _, c := range []struct{ from, to, want string }{
		{`"part":"weather","stream":"visibility"`, `"part":"cars","stream":"visibility"`, `no part "cars"`},
		{`"key":"wet"`, `"key":"visibility"`, "key of its own"},
		{`"key":"wet"`, `"key":"warning_level"`, "key of its own"},
		{`"end":600`, `"end":400`, "safe side"},
		{`"need":2`, `"need":4`, "cannot need 4 of 3"},
		{`visibility < 1000`, `fog < 1000`, `no input "fog"`},
		{`visibility < 1000`, `visibility <`, "condition 3"},
		{`"levels":["warning"]`, `"levels":["closed"]`, `no level "closed"`},
		{`FOG {{visibility}} M`, `FOG {{fog}} M`, `no input "fog"`},
		{`"part":"signs"`, `"part":"signs","priority":128`, "from 1 to 127"},
		{`"part":"signs"`, `"part":"signs","minutes":10,"repeat":"10m"`, "goes dark"},
		{`"part":"signs"`, `"part":"signs","devices":["6f1c0a52-5d0c-4b8e-9d5e-0a7f4d2b1c11"]`, "names no devices"},
		{`"action":"message"`, `"action":"siren"`, "not an action"},
		{`"value":["snow_heavy","rain"]`, `"value":"rain"`, "1 to 50 values"},
		{`"raiseAfter":"2m"`, `"raiseAfter":"48h"`, "at most 24h"},
	} {
		if !strings.Contains(fog, c.from) {
			t.Fatal(c.from)
		}
		s := parse(t, strings.Replace(fog, c.from, c.to, 1))
		if err := s.Validate([]string{"weather", "signs"}, true); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.to, err)
		}
	}
}

// While the server is down nobody looks. What was so before must not send
// messages hours later, but a short stop changes nothing.
func TestAfterAStop(t *testing.T) {
	s := parse(t, fog)
	if err := s.Validate([]string{"weather", "signs"}, true); err != nil {
		t.Fatal(err)
	}
	l, err := Compile(*s)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 29, 6, 0, 0, 0, time.UTC)
	thick := map[string]Value{"visibility": {V: 100.0}, "wet": {}, "road": {V: 5.0}}
	lost := map[string]Value{"visibility": {}, "wet": {}, "road": {V: 5.0}}
	for _, c := range []struct {
		stop   time.Duration
		values map[string]Value
		want   int
	}{
		{10 * time.Minute, lost, 2},  // it may still be so
		{17 * time.Minute, lost, 2},  // no longer kept, but not over for five minutes yet
		{150 * time.Minute, lost, 0}, // over long ago
		{150 * time.Minute, thick, 2},
	} {
		var st State
		l.Step(&st, thick, start)
		if out := l.Step(&st, c.values, start.Add(c.stop)); out.Level != c.want {
			t.Errorf("after %s: level %d, want %d", c.stop, out.Level, c.want)
		}
	}
	// A level that was about to start waits again.
	var st State
	low := map[string]Value{"visibility": {V: 400.0}, "wet": {}, "road": {V: 5.0}}
	l.Step(&st, low, start)
	if out := l.Step(&st, low, start.Add(3*time.Hour)); out.Level != 0 {
		t.Errorf("started without waiting: %d", out.Level)
	}
}
