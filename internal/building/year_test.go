package building

import (
	"testing"
	"time"
)

func TestYear(t *testing.T) {
	s := parse(t, hall+`, "limit": {"perArea": 80, "price": 268}, "meters": [{"device": "g", "stream": "volume", "fuel": "gas", "unit": "m³"}]}`)
	var days []DayUse
	for d := time.Date(2025, 12, 30, 0, 0, 0, 0, time.UTC); d.Format(time.DateOnly) <= "2026-03-10"; d = d.AddDate(0, 0, 1) {
		x := DayUse{Day: d.Format(time.DateOnly), Known: 24, Fuels: map[string]Energy{"gas": {Used: 100}}}
		if x.Day == "2026-02-07" {
			x.Known = 3
		}
		if x.Day != "2026-02-08" {
			days = append(days, x)
		}
	}
	got := s.Year(days, 2026, "2026-03-10")
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	jan, feb, mar := got[0], got[1], got[2]
	if jan.From != "2026-01-01" || jan.To != "2026-01-31" || jan.Of != 31 || jan.Days != 31 || jan.Fuels["gas"] != 3100 || !jan.Over("2026-03-10") {
		t.Errorf("%+v", jan)
	}
	if feb.Of != 28 || feb.Days != 26 || feb.Fuels["gas"] != 2600 || feb.Over("2026-03-10") {
		t.Errorf("%+v", feb)
	}
	if mar.Of != 9 || mar.Days != 9 || mar.Over("2026-03-10") {
		t.Errorf("%+v", mar)
	}
	if len(s.Year(days, 2027, "2026-03-10")) != 0 {
		t.Error("a year to come")
	}
	if u, err := s.Sold("gas"); err != nil || u.ID != "m³" || differ(u.KWh, 10.628) {
		t.Error(u, err)
	}
	if _, err := ParseSetup([]byte(hall + `, "limit": {"perArea": 0}}`)); err == nil {
		t.Error("a limit of nothing")
	}
}
