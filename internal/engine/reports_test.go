package engine

import (
	"testing"
	"time"
)

func TestReportSchedule(t *testing.T) {
	hfx, _ := time.LoadLocation("America/Halifax")
	day := ReportSpec{Period: "day", At: "07:30", Timezone: "America/Halifax", Recipients: []string{"a@example.com"}}
	if err := day.Validate(); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 21, 8, 0, 0, 0, hfx)
	if got := day.NextRun(now); !got.Equal(time.Date(2026, 12, 22, 7, 30, 0, 0, hfx)) {
		t.Fatal(got)
	}
	if got := day.NextRun(time.Date(2026, 12, 21, 7, 0, 0, 0, hfx)); !got.Equal(time.Date(2026, 12, 21, 7, 30, 0, 0, hfx)) {
		t.Fatal(got)
	}
	from, to := day.Span(time.Date(2026, 12, 21, 7, 30, 0, 0, hfx))
	if !from.Equal(time.Date(2026, 12, 20, 0, 0, 0, 0, hfx)) || !to.Equal(time.Date(2026, 12, 21, 0, 0, 0, 0, hfx)) {
		t.Fatal(from, to)
	}

	week := ReportSpec{Period: "week", Recipients: []string{"a@example.com"}} // Mondays 07:00 UTC
	if got := week.NextRun(time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2026, 12, 28, 7, 0, 0, 0, time.UTC)) {
		t.Fatal(got) // 2026-12-21 is a Monday; exactly 07:00 is not "after"
	}
	sun := 0
	week.Weekday = &sun
	if got := week.NextRun(time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC)); got.Weekday() != time.Sunday {
		t.Fatal(got)
	}
	month := ReportSpec{Period: "month", Recipients: []string{"a@example.com"}}
	if got := month.NextRun(time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2027, 1, 1, 7, 0, 0, 0, time.UTC)) {
		t.Fatal(got)
	}
	from, to = month.Span(time.Date(2027, 1, 1, 7, 0, 0, 0, time.UTC))
	if !from.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || !to.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal(from, to)
	}
	for _, bad := range []ReportSpec{
		{Period: "hour", Recipients: []string{"a@example.com"}},
		{Period: "day"},
		{Period: "day", Recipients: []string{"Bob <a@example.com>"}},
		{Period: "day", At: "25:00", Recipients: []string{"a@example.com"}},
		{Period: "day", Timezone: "Mars/Base", Recipients: []string{"a@example.com"}},
	} {
		if bad.Validate() == nil {
			t.Fatalf("%+v should be invalid", bad)
		}
	}
	if csvSafe("=cmd()") != "'=cmd()" || csvSafe("-5") != "-5" {
		t.Fatal("csvSafe")
	}
}
