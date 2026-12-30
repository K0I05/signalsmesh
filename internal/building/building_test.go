package building

import (
	"encoding/json"
	"math"
	"slices"
	"testing"
	"time"
)

func parse(t *testing.T, raw string) Setup {
	t.Helper()
	s, err := ParseSetup(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const hall = `{"enabled": true, "type": "office", "area": 2000, "region": "CA-NS", "tz": "America/Halifax",
	"hours": [{"days": [1,2,3,4,5], "from": "08:00", "to": "17:00"}], "holidays": ["christmas", "labour"],
	"exceptions": [{"from": "2026-12-28", "to": "2026-12-29", "note": "Closed for the season"}, {"from": "2026-12-30", "to": "2026-12-30", "open": "18:00", "till": "01:00"}],
	"tariffs": {"electricity": {"price": 0.16}, "gas": {"price": 12, "unit": "GJ"}}`

func TestHolidays(t *testing.T) {
	for _, x := range []struct{ id, day string }{
		{"good-friday", "2026-04-03"}, {"easter-monday", "2027-03-29"}, {"good-friday", "2024-03-29"}, {"victoria", "2026-05-18"}, {"victoria", "2027-05-24"},
		{"february", "2026-02-16"}, {"august", "2026-08-03"}, {"labour", "2026-09-07"}, {"thanksgiving", "2026-10-12"}, {"thanksgiving-us", "2026-11-26"},
		{"memorial", "2026-05-25"}, {"memorial", "2027-05-31"}, {"mlk", "2026-01-19"},
	} {
		want, _ := time.Parse(time.DateOnly, x.day)
		if got, ok := HolidayOn(x.id, want.Year()); !ok || !got.Equal(want) {
			t.Errorf("%s: got %s, want %s", x.id, got.Format(time.DateOnly), x.day)
		}
	}
	for _, r := range Regions {
		for _, h := range r.Holidays {
			if _, ok := holiday(h); !ok {
				t.Errorf("%s keeps %s, which there is not", r.ID, h)
			}
		}
	}
}

func TestHours(t *testing.T) {
	s := parse(t, hall+"}")
	z := s.Zone()
	at := func(day, hour, min int) time.Time { return time.Date(2026, 12, day, hour, min, 0, 0, z) }
	got := s.Open(at(24, 12, 0), at(32, 0, 0), 0, 0)
	want := []Span{{at(24, 12, 0), at(24, 17, 0)}, {at(30, 18, 0), at(31, 1, 0)}, {at(31, 8, 0), at(31, 17, 0)}}
	if !slices.EqualFunc(got, want, func(a, b Span) bool { return a.Start.Equal(b.Start) && a.End.Equal(b.End) }) {
		t.Fatalf("got %v", got)
	}
	open, used, next, change := s.Now(at(30, 17, 30))
	if open || !used || !next.Equal(at(30, 18, 0)) || !change.Equal(at(31, 1, 30)) {
		t.Fatal(open, used, next, change)
	}
	if c := s.Coming(at(24, 12, 0), 7); len(c) != 4 || c[0].Why != "Christmas Day" || c[3].Day != "2026-12-30" {
		t.Fatal(c)
	}
	// The day on which the clock goes back has an hour more.
	all := parse(t, `{"tz": "America/Halifax", "before": 0, "after": 0, "hours": [{"days": [1,2,3,4,5,6,7], "from": "00:00", "to": "24:00"}]}`)
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, z)
	if o := all.Open(from, from.AddDate(0, 0, 3), 0, 0); len(o) != 1 || o[0].End.Sub(o[0].Start) != 73*time.Hour {
		t.Fatal(o)
	}
	if open, _, next, _ := all.Now(from); !open || !next.IsZero() {
		t.Fatal(open, next)
	}
}

func TestParseSetup(t *testing.T) {
	for _, bad := range []string{
		`{"tz": "Mars"}`, `{"type": "castle"}`, `{"hours": [{"days": [8], "from": "08:00", "to": "09:00"}]}`, `{"hours": [{"days": [1], "from": "8", "to": "09:00"}]}`,
		`{"hours": [{"days": [1], "from": "09:00", "to": "09:00"}]}`, `{"holidays": ["moon"]}`, `{"exceptions": [{"from": "2026-02-30"}]}`, `{"exceptions": [{"from": "2026-02-20", "open": "08:00"}]}`,
		`{"equipment": [{"device": "a", "stream": "x", "kind": "magic"}]}`, `{"equipment": [{"device": "a", "stream": "x", "kind": "other"}, {"device": "a", "stream": "x", "kind": "other"}]}`,
		`{"meters": [{"device": "a", "stream": "x", "fuel": "gas", "unit": "L"}]}`, `{"meters": [{"device": "a", "stream": "x", "fuel": "coal"}]}`, `{"tariffs": {"gas": {"price": -1}}}`,
		`{"heatTo": 16}`, `{"region": "CA-XX"}`, `{"area": -1}`,
	} {
		if _, err := ParseSetup(json.RawMessage(bad)); err == nil {
			t.Error("took", bad)
		}
	}
}

// steps are readings every ten minutes.
func steps(from, to time.Time, v func(time.Time) float64) (out []Sample) {
	for t := from; t.Before(to); t = t.Add(10 * time.Minute) {
		out = append(out, Sample{t, v(t)})
	}
	return out
}

func TestRunsWhileClosed(t *testing.T) {
	s := parse(t, hall+`, "equipment": [{"device": "ahu", "stream": "running", "kind": "ventilation", "rating": 6}]}`)
	z := s.Zone()
	from, to := time.Date(2026, 11, 2, 0, 0, 0, 0, z), time.Date(2026, 11, 30, 0, 0, 0, 0, z) // four weeks from a Monday
	// It runs from 6 to 18 every day, also on weekends: the schedule is wrong.
	run := steps(from, to, func(t time.Time) float64 {
		if h := t.In(z).Hour(); h >= 6 && h < 18 {
			return 1
		}
		return 0
	})
	u := s.Runs(s.Equipment[0], run, nil, nil, from, to)
	var ran, off, kwh float64
	for _, x := range u {
		ran, off, kwh = ran+x.Ran, off+x.Off, kwh+x.UsedOff
	}
	// On 20 working days it is an hour early and half an hour late, on 8 others all 12.
	if differ(ran, 336) || differ(off, 20*1.5+96) || differ(kwh, 6*126) {
		t.Fatal(ran, off, kwh)
	}
	f := s.Findings(u)
	if len(f) != 3 || f[0].Kind != Closed || !slices.Equal(f[0].Days, []int{6, 7}) || f[0].From != "06:00" || f[0].To != "18:00" || f[0].Times != 8 || f[0].Hours != 24 || f[0].KWh != 144 ||
		f[1].Kind != TooEarly || f[1].From != "06:00" || f[2].Kind != TooLate || f[2].To != "18:00" {
		t.Fatalf("%+v", f)
	}
	w := s.Week(u)
	if w[5][12].Off != 1 || w[0][12].Off != 0 || w[0][12].Ran != 1 || w[0][3].Ran != 0 {
		t.Fatal(w[5][12], w[0][12], w[0][3])
	}
	e := Episodes(u, s.Used(from, to))
	// The first weekend: Saturday 6 to 18, Sunday 6 to 18, then Monday at 6.
	i := slices.IndexFunc(e, func(e Episode) bool { return e.Start.Equal(time.Date(2026, 11, 7, 6, 0, 0, 0, z)) })
	if i < 0 || !e[i].End.Equal(time.Date(2026, 11, 7, 18, 0, 0, 0, z)) || e[i].KWh != 72 {
		t.Fatalf("%+v", e)
	}

	always := s.Findings(s.Runs(s.Equipment[0], steps(from, to, func(time.Time) float64 { return 1 }), nil, nil, from, to))
	if len(always) != 1 || always[0].Kind != Always || differ(always[0].Hours, 168-52.5) {
		t.Fatalf("%+v", always)
	}
	good := s.Findings(s.Runs(s.Equipment[0], steps(from, to, func(t time.Time) float64 {
		if in(s.Used(from, to), t) {
			return 1
		}
		return 0
	}), nil, nil, from, to))
	if len(good) != 0 {
		t.Fatalf("%+v", good)
	}
}

func differ(a, b float64) bool { return math.Abs(a-b) > 0.01*math.Abs(b)+0.01 }

func TestHeatingThatIsNeeded(t *testing.T) {
	s := parse(t, hall+`, "equipment": [{"device": "b", "stream": "on", "kind": "heating", "fuel": "gas", "power": "input", "unit": "W"}],
		"room": {"device": "r", "stream": "t"}, "heatTo": 16}`)
	from := time.Date(2026, 11, 7, 0, 0, 0, 0, s.Zone()) // a Saturday
	to := from.Add(10 * time.Hour)
	on := func(time.Time) float64 { return 1 }
	run, power := steps(from, to, on), steps(from, to, func(time.Time) float64 { return 50000 })
	room := steps(from, to, func(t time.Time) float64 {
		if t.Before(from.Add(4 * time.Hour)) {
			return 21 // as if the building were open
		}
		return 16.5
	})
	var off, kwh float64
	for _, x := range s.Runs(s.Equipment[0], run, power, room, from, to) {
		off, kwh = off+x.Off, kwh+x.UsedOff
	}
	if differ(off, 4) || differ(kwh, 200) {
		t.Fatal(off, kwh)
	}
	for _, x := range s.Runs(s.Equipment[0], run, power, nil, from, to) {
		if x.Off > 0 {
			t.Fatal("it cannot know that without a reading of the room")
		}
	}
	// A device that goes silent is not taken to run on.
	var known float64
	for _, x := range s.Runs(s.Equipment[0], run[:7], power, room, from, to) {
		known += x.Known
	}
	if differ(known, 2) {
		t.Fatal(known)
	}
}

func TestCounts(t *testing.T) {
	s := parse(t, hall+`, "before": 0, "after": 0, "meters": [{"device": "m", "stream": "n", "fuel": "electricity"}, {"device": "g", "stream": "n", "fuel": "gas"}, {"device": "p", "stream": "n", "fuel": "electricity", "now": true}]}`)
	from := time.Date(2026, 11, 2, 0, 0, 0, 0, s.Zone())
	sum := func(l []Use) (known, used, off float64) {
		for _, u := range l {
			known, used, off = known+u.Known, used+u.Used, off+u.UsedOff
		}
		return
	}
	at := func(h float64) time.Time { return from.Add(time.Duration(h * float64(time.Hour))) }
	// 10 kW all day; the counter is changed at noon.
	list := []Sample{{at(-1), 990}, {at(5), 1050}, {at(12), 1120}, {at(12.5), 0}, {at(24), 115}, {at(26), 135}}
	k, u, o := sum(s.Counts(s.Meters[0], list, from, at(24)))
	if differ(k, 23.5) || differ(u, 235) || differ(o, 150) {
		t.Fatal(k, u, o)
	}
	if _, u, _ := sum(s.Counts(s.Meters[1], []Sample{{at(0), 5}, {at(24), 15}}, from, at(24))); differ(u, 106.28) {
		t.Fatal(u)
	}
	if k, u, _ := sum(s.Counts(s.Meters[2], []Sample{{at(0), 4}, {at(0.5), 8}, {at(10), 2}}, from, at(24))); differ(k, 2.5) || differ(u, 2+8+2) {
		t.Fatal(k, u)
	}
}

func TestLearn(t *testing.T) {
	day := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	var days []DayUse
	for i := range 150 {
		d := day.AddDate(0, 0, i)
		out := 20 - 0.2*float64(i) + 3*math.Sin(float64(i)*1.7)
		open := weekday(d) < 6
		used := 100 + 30*max(0, 18-out) + 8*math.Sin(float64(i)*2.3)
		if open {
			used += 200
		}
		if i >= 122 {
			used *= 1.2 // something went wrong four weeks ago
		}
		days = append(days, DayUse{Day: d.Format(time.DateOnly), Open: open, Known: 24, Outside: &out, Fuels: map[string]Energy{"electricity": {Used: used / 2, Off: used / 8}, "gas": {Used: used / 2}}, Lost: map[string]float64{"gas": 1}})
	}
	recent := days[122].Day
	b, c := Learn(days, recent)
	if b == nil || c == nil || differ(b.Heat, 30) || math.Abs(b.Open-200) > 5 || b.Fit < 0.98 || b.Days != 122 || c.Days != 28 || !c.Clear || math.Abs(c.Used/c.Usual-1.2) > 0.01 {
		t.Fatalf("%+v %+v", b, c)
	}
	if b, c := Learn(days[:122], days[94].Day); b == nil || c.Clear {
		t.Fatalf("%+v %+v", b, c)
	}
	if b, _ := Learn(days[:50], days[22].Day); b != nil {
		t.Fatal(b)
	}

	s := parse(t, hall+"}")
	m := s.Sum(days, recent, "2026-12-31")
	if m.Days != 28 || m.Lost != 28 || m.Cost == nil || differ(*m.Cost, m.Used/2*0.16+m.Used/2*12*3.6/1000) || differ(*m.PerArea, m.Used/2000/28) || differ(*m.Carbon, m.Used/2*0.581+m.Used/2*0.1815) {
		t.Fatalf("%+v %v %v", m, *m.Cost, *m.Carbon)
	}
	delete(s.Tariffs, "gas")
	if m := s.Sum(days, recent, "2026-12-31"); m.Cost != nil || m.LostFor != nil || m.Carbon == nil {
		t.Fatalf("%+v", m)
	}
}

func TestSince(t *testing.T) {
	s := Setup{TZ: "UTC"}
	first := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC) // a Sunday
	play := func(off func(day int) float64) []Use {
		var out []Use
		for i := range 40 * 24 {
			out = append(out, Use{Hour: first.Add(time.Duration(i) * time.Hour), Known: 1, Off: off(i / 24)})
		}
		return out
	}
	weekends := func(from int) func(int) float64 {
		return func(d int) float64 {
			if d >= from && d%7 == 0 || d == 1 {
				return 1
			}
			return 0
		}
	}
	for _, c := range []struct {
		name string
		off  func(int) float64
		day  string
		all  bool
	}{
		{"never", func(int) float64 { return 0 }, "", false},
		{"always", func(int) float64 { return 1 }, "2026-11-01", true},
		{"every Sunday from the third on, and once long before", weekends(14), "2026-11-15", false},
		{"minutes", func(int) float64 { return 0.01 }, "", false},
	} {
		if day, all := s.Since(play(c.off)); day != c.day || all != c.all {
			t.Errorf("%s: %q %v, want %q %v", c.name, day, all, c.day, c.all)
		}
	}
}
