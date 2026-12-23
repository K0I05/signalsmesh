package engine

import (
	"testing"
	"time"
)

func TestAlarmSpans(t *testing.T) {
	at := func(m int) time.Time { return time.Unix(0, 0).UTC().Add(time.Duration(m) * time.Minute) }
	num := func(m int, v float64) Sample { return Sample{TS: at(m), Num: v, IsN: true} }
	samples := []Sample{
		num(-5, 20), num(2, 5), // held from before the start until minute 2
		num(10, 20), num(12, 5), // too short
		num(20, 20), num(25, 21), {TS: at(31), Txt: "fault"}, // long enough; text ends it
		num(50, 20), // still holding at the end
	}
	got := alarmSpans(samples, Condition{Op: "gt", Value: 10}, 5*time.Minute, at(0), at(60))
	want := []struct{ from, to, raised int }{{0, 2, 0}, {10, 12, -1}, {20, 31, 25}, {50, 60, 55}}
	if len(got) != len(want) {
		t.Fatalf("spans: %+v", got)
	}
	for i, w := range want {
		g := got[i]
		if !g.From.Equal(at(w.from)) || !g.To.Equal(at(w.to)) || (g.RaisedAt != nil) != (w.raised >= 0) || (g.RaisedAt != nil && !g.RaisedAt.Equal(at(w.raised))) {
			t.Errorf("span %d: %+v, want %+v", i, g, w)
		}
	}
}
