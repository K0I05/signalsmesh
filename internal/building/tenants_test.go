package building

import (
	"strings"
	"testing"
	"time"
)

func TestTenants(t *testing.T) {
	m := func(device string) Meter {
		return Meter{Point: Point{Device: device, Stream: "energy"}, Fuel: "electricity"}
	}
	a := Tenant{Name: " Law firm ", Starts: "2026-03-01", Ends: "2026-08-31", Meters: []Meter{m("one")}}
	if err := a.Check(); err != nil || a.Name != "Law firm" || a.Meters[0].Unit != "kWh" {
		t.Fatal(err, a)
	}
	for _, x := range []struct {
		day   string
		there bool
	}{{"2026-02-28", false}, {"2026-03-01", true}, {"2026-08-31", true}, {"2026-09-01", false}} {
		if a.There(x.day) != x.there {
			t.Error(x.day)
		}
	}
	for want, bad := range map[string]Tenant{
		"name":       {Starts: "2026-03-01"},
		"first day,": {Name: "A", Starts: "March"},
		"before":     {Name: "A", Starts: "2026-03-01", Ends: "2026-02-01"},
		"own device": {Name: "A", Starts: "2026-03-01", Meters: []Meter{m("one"), m("one")}},
		"energy":     {Name: "A", Starts: "2026-03-01", Meters: []Meter{{Point: Point{"one", "x"}, Fuel: "peat"}}},
	} {
		if err := bad.Check(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	next := Tenant{Name: "Bank", Starts: "2026-09-01", Meters: []Meter{m("one")}}
	if err := next.Check(); err != nil {
		t.Fatal(err)
	}
	if a.Clash(next) != nil || next.Clash(a) != nil {
		t.Error("one after the other is fine")
	}
	next.Starts = "2026-08-31"
	if a.Clash(next) == nil || next.Clash(a) == nil {
		t.Error("the same meter on the same day")
	}
	next.Starts, next.Meters[0].Unit = "2026-09-01", "MWh"
	if a.Clash(next) == nil {
		t.Error("the same meter with another unit")
	}
}

func TestMonths(t *testing.T) {
	s := parse(t, hall+"}")
	day := func(d string, known, used float64) DayUse {
		return DayUse{Day: d, Known: known, Fuels: map[string]Energy{"electricity": {Used: used, Off: used / 4}}}
	}
	got := s.Months([]DayUse{day("2026-01-30", 24, 100), day("2026-01-31", 5, 20), day("2026-02-01", 24, 200)})
	if len(got) != 2 || got[0].Of != 2 || got[0].Days != 1 || got[0].Used != 100 || differ(*got[0].Cost, 16) || got[0].Fuels["electricity"].Off != 25 || got[1].Month != "2026-02" || got[1].Used != 200 {
		t.Errorf("%+v", got)
	}
	if s.Months(nil) == nil {
		t.Error("an empty list, not null")
	}
}

func TestShape(t *testing.T) {
	s := parse(t, hall+"}")
	z := s.Zone()
	var a, b []Use
	// Friday 13 and Saturday 14 November 2026.
	for h := range 48 {
		at := time.Date(2026, 11, 13, h, 0, 0, 0, z)
		a = append(a, Use{Hour: at, Known: 1, Used: float64(h)})
		if h != 5 {
			b = append(b, Use{Hour: at, Known: 1, Used: 1})
		}
	}
	got := s.ShapeOf([][]Use{a, b}, func(string) bool { return true })
	if got.Open[5] != nil || got.Open[6] == nil || differ(*got.Open[6], 7) || differ(*got.Closed[6], 31) {
		t.Errorf("%v %v", got.Open[6], got.Closed[6])
	}
	if got = s.ShapeOf([][]Use{a, b}, func(d string) bool { return d == "2026-11-14" }); got.Open[6] != nil || got.Closed[6] == nil {
		t.Error("the days of somebody else count")
	}
}
