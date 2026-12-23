package engine

import (
	"testing"
	"time"
)

func TestCalendarWindows(t *testing.T) {
	for _, c := range []struct{ calendar, zone, at, start, next string }{
		{"day", "", "2026-12-20T15:00:00Z", "2026-12-20T00:00:00Z", "2026-12-21T00:00:00Z"},
		{"day", "America/Halifax", "2026-03-08T12:00:00Z", "2026-03-08T04:00:00Z", "2026-03-09T03:00:00Z"},  // 23 hours
		{"day", "America/Halifax", "2026-11-01T12:00:00Z", "2026-11-01T03:00:00Z", "2026-11-02T04:00:00Z"},  // 25 hours
		{"day", "America/Santiago", "2026-09-06T12:00:00Z", "2026-09-06T04:00:00Z", "2026-09-07T03:00:00Z"}, // no 00:00
		{"day", "America/Havana", "2022-11-06T04:30:00Z", "2022-11-06T04:00:00Z", "2022-11-07T05:00:00Z"},   // 00:00 twice
		{"week", "", "2026-12-20T15:00:00Z", "2026-12-14T00:00:00Z", "2026-12-21T00:00:00Z"},
		{"month", "Asia/Tokyo", "2026-12-31T16:00:00Z", "2026-12-31T15:00:00Z", "2027-01-31T15:00:00Z"},
		{"quarter", "", "2026-12-20T15:00:00Z", "2026-10-01T00:00:00Z", "2027-01-01T00:00:00Z"},
		{"year", "", "2026-12-20T15:00:00Z", "2026-01-01T00:00:00Z", "2027-01-01T00:00:00Z"},
	} {
		w, err := newWindows(FlowAggregate{Calendar: c.calendar, Timezone: c.zone})
		if err != nil {
			t.Fatal(err)
		}
		at, _ := time.Parse(time.RFC3339, c.at)
		start, next := w.start(at).Format(time.RFC3339), w.next(at).Format(time.RFC3339)
		if start != c.start || next != c.next {
			t.Errorf("%s %s %s: %s to %s, want %s to %s", c.calendar, c.zone, c.at, start, next, c.start, c.next)
		}
		if s := w.start(at); !w.start(s).Equal(s) || !w.start(w.next(s)).Equal(w.next(s)) {
			t.Errorf("%s %s: window starts are not stable", c.calendar, c.zone)
		}
	}
}

func TestCalendarFlowWithPartialResults(t *testing.T) {
	f := newFixture(t, "engine_calendar")
	d := f.device("meter", map[string]string{"k": "x"})
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC) }
	f.write(d, "wh", at(18, 3), 90)
	f.write(d, "wh", at(19, 3), 150) // 23:00 on the 18th in Halifax
	f.write(d, "wh", at(20, 3), 200) // 23:00 on the 19th
	f.write(d, "wh", at(20, 11), 260)
	fl := f.flow("daily", map[string]any{
		"source":    map[string]any{"labels": map[string]string{"k": "x"}, "stream": "wh"},
		"aggregate": map[string]any{"fn": "delta", "calendar": "day", "timezone": "America/Halifax", "partial": true},
		"output":    map[string]any{"stream": "wh_day"},
	}, at(19, 4))
	run := func() map[time.Time]float64 {
		t.Helper()
		if err := f.eng.RunOnce(f.ctx); err != nil {
			t.Fatal(err)
		}
		if got, _ := f.db.GetFlow(f.ctx, fl.ID); got.LastError != "" {
			t.Fatal(got.LastError)
		}
		return f.points(d, "wh_day")
	}
	got := run()
	if len(got) != 2 || got[at(19, 4)] != 50 || got[at(20, 4)] != 60 {
		t.Fatalf("%v", got)
	}
	// The open day is refreshed, but not on every run.
	f.write(d, "wh", f.now, 300)
	f.now = f.now.Add(10 * time.Second)
	if got = run(); got[at(20, 4)] != 60 {
		t.Errorf("refreshed too soon: %v", got)
	}
	f.now = f.now.Add(time.Minute)
	if got = run(); got[at(20, 4)] != 100 {
		t.Errorf("not refreshed: %v", got)
	}
	if v := f.latest(d, "wh_day"); v != 100.0 {
		t.Errorf("latest %v", v)
	}
	// The final result replaces it when the day ends.
	f.write(d, "wh", at(21, 1), 310)
	f.now = at(21, 4).Add(2 * time.Minute)
	if got = run(); got[at(20, 4)] != 110 {
		t.Errorf("final: %v", got)
	}
}

func TestCalendarWind(t *testing.T) {
	f := newFixture(t, "engine_calwind")
	d := f.device("mast", map[string]string{"k": "x"})
	for h := range 3 {
		ts := f.now.Add(-time.Duration(h+1) * time.Hour)
		if err := f.db.WritePoints(f.ctx, d, ts, map[string]any{"speed": 4.0, "dir": 90.0}); err != nil {
			t.Fatal(err)
		}
	}
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	f.flow("wind today", map[string]any{
		"source":    map[string]any{"labels": map[string]string{"k": "x"}, "stream": "speed", "directionStream": "dir"},
		"aggregate": map[string]any{"fn": "wind", "calendar": "day", "partial": true},
		"output":    map[string]any{"stream": "wind_day"},
	}, day)
	if err := f.eng.RunOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.points(d, "wind_day"); len(got) != 1 || got[day] < 3.99 || got[day] > 4.01 {
		t.Errorf("%v", got)
	}
}
