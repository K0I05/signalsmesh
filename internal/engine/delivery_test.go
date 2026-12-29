package engine

import (
	"math"
	"testing"
	"time"
)

func TestCountDelivery(t *testing.T) {
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(24 * time.Hour)
	every := 5 * time.Minute
	// at makes the times that a device sends, from before the day to after it.
	at := func(step time.Duration, keep func(time.Duration) bool) []time.Time {
		var out []time.Time
		for d := -15 * time.Minute; d < 24*time.Hour+15*time.Minute; d += step {
			if keep == nil || keep(d) {
				out = append(out, from.Add(d+2*time.Second))
			}
		}
		return out
	}
	tests := []struct {
		name                      string
		times                     []time.Time
		received, extra, downMins int
	}{
		{"all of it", at(every, nil), 288, 0, 0},
		{"nothing", nil, 0, 0, 24 * 60},
		{"one missing is no outage", at(every, func(d time.Duration) bool { return d != 2*time.Hour }), 287, 0, 0},
		{"three hours of silence", at(every, func(d time.Duration) bool { return d < 6*time.Hour || d >= 9*time.Hour }), 252, 0, 180},
		{"too slow all day", at(400*time.Second, nil), 216, 0, 0},
		{"more often does not make up for a gap", at(time.Minute, func(d time.Duration) bool { return d < 6*time.Hour || d >= 9*time.Hour }), 252, 168, 176},
		{"in two parts", func() []time.Time {
			var out []time.Time
			for _, x := range at(every, nil) {
				out = append(out, x, x.Add(300*time.Millisecond))
			}
			return out
		}(), 288, 0, 0},
		{"gaps that are no whole number of values long", func() []time.Time {
			var out []time.Time
			for i, x := range at(every, func(d time.Duration) bool { return d%(3*time.Hour) >= 25*time.Minute }) {
				out = append(out, x.Add(time.Duration(i/31%3)*70*time.Second))
			}
			return out
		}(), 248, 0, 201},
		{"silent from before the end", at(every, func(d time.Duration) bool { return d < 23*time.Hour+50*time.Minute }), 286, 0, 10},
	}
	for _, x := range tests {
		until := to.Add(15 * time.Minute)
		l := layOut(x.times, every, from, to, false)
		got := tally{expected: len(l.got), extra: l.extra}
		for i, at := range l.got {
			if at.IsZero() {
				continue
			}
			if got.received++; at.Sub(l.due(i)).Abs() > every*3/2 {
				t.Errorf("%s: %v is far from %v", x.name, at, l.due(i))
			}
		}
		down := total(clamp(silences(x.times, every, 3*every, from, until), from, to))
		if got != (tally{288, x.received, x.extra}) || got.received+got.missing() != got.expected {
			t.Errorf("%s: %+v", x.name, got)
		}
		if m := int(down.Round(time.Minute) / time.Minute); m != x.downMins {
			t.Errorf("%s: down %d min, want %d", x.name, m, x.downMins)
		}
	}
}

func TestSpans(t *testing.T) {
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	s := func(a, b int) timeSpan {
		return timeSpan{t0.Add(time.Duration(a) * time.Hour), t0.Add(time.Duration(b) * time.Hour)}
	}
	if got := without([]timeSpan{s(0, 10), s(12, 14)}, []timeSpan{s(2, 3), s(5, 12)}); len(got) != 3 || got[0] != s(0, 2) || got[1] != s(3, 5) || got[2] != s(12, 14) {
		t.Fatal(got)
	}
	if got := union([]timeSpan{s(5, 7), s(0, 2), s(1, 3), s(3, 4)}); len(got) != 2 || got[0] != s(0, 4) || got[1] != s(5, 7) {
		t.Fatal(got)
	}
	// The whole feed is down only while every device that is there is.
	got := allDown([]deviceDelivery{
		{from: s(0, 0).from, feedDown: []timeSpan{s(1, 6)}},
		{from: s(4, 0).from, feedDown: []timeSpan{s(5, 9)}},
	}, s(0, 10).to)
	if total(got) != 4*time.Hour || got[0].from != s(1, 4).from {
		t.Fatal(got)
	}
}

func TestDeliverySpec(t *testing.T) {
	ok := ReportSpec{Kind: reportDelivery, Period: "month", Recipients: []string{"a@example.com"}, Every: "5m", LateAfter: "1h", Targets: &Targets{Delivery: 98.5}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*ReportSpec){
		"no unit":            func(s *ReportSpec) { s.Every = "5" },
		"zero":               func(s *ReportSpec) { s.Every = "0m" },
		"too short to know":  func(s *ReportSpec) { s.LateAfter = "10s" },
		"over 100":           func(s *ReportSpec) { s.Targets = &Targets{Uptime: 101} },
		"not a number":       func(s *ReportSpec) { s.Targets = &Targets{Feed: math.NaN()} },
		"names and all":      func(s *ReportSpec) { s.Streams = []string{"a", everyStream} },
		"for another report": func(s *ReportSpec) { s.Kind = "" },
	} {
		s := ok
		if change(&s); s.Validate() == nil {
			t.Errorf("%s: should be refused", name)
		}
	}
	if showPercent(97.996) != "97.99" || showPercent(98) != "98.00" || showPercent(100*0.29) != "29.00" || showPercent(math.NaN()) != "" {
		t.Fatal(showPercent(97.996), showPercent(98), showPercent(100*0.29))
	}
	now := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	if from, to := ok.Current(now); !from.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || !to.Equal(now) {
		t.Fatal(from, to)
	}
}

// While a period is running, the message that is due now is not missing yet.
func TestRunningPeriod(t *testing.T) {
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	every := 10 * time.Minute
	var times []time.Time
	for d := 9 * time.Minute; d < 5*time.Hour; d += every {
		times = append(times, from.Add(d))
	}
	for _, x := range []struct {
		minutes, expected, received int
	}{{302, 30, 30}, {308, 30, 30}, {316, 31, 30}, {5, 0, 0}, {39, 3, 3}, {40, 4, 4}} {
		to := from.Add(time.Duration(x.minutes) * time.Minute)
		l := layOut(times, every, from, to, true)
		got := 0
		for _, at := range l.got {
			if !at.IsZero() {
				got++
			}
		}
		if len(l.got) != x.expected || got != x.received {
			t.Errorf("%d min: %d of %d, want %d of %d", x.minutes, got, len(l.got), x.received, x.expected)
		}
	}
}

func TestDeliveryLogEntries(t *testing.T) {
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	every := time.Minute
	var times []time.Time
	for i := range 10 {
		if i < 4 || i > 6 {
			times = append(times, from.Add(time.Duration(i)*every+time.Second))
		}
	}
	l := &deliveryLog{slots: layOut(times, every, from, from.Add(10*every), false), limit: 15 * time.Minute, streams: []string{"a", "b"},
		came: []bits{newBits(10), newBits(10)}, bad: []bits{newBits(10), newBits(10)}, since: []int{0, 2},
		arrived: map[int64]time.Time{times[5].UnixMicro(): times[5].Add(time.Hour)}, reasons: map[int]string{4: "No answer", 5: "No answer", 6: "No answer"}}
	for i, at := range l.got {
		if !at.IsZero() {
			l.came[0].set(i)
			if i != 3 {
				l.came[1].set(i)
			}
		}
	}
	got, cut := l.failures(10)
	if cut || len(got) != 3 {
		t.Fatal(got, cut)
	}
	if f := got[0]; f.status != statusPart || f.messages != 1 || f.readings != 1 || f.streams[0] != "b" {
		t.Error(f)
	}
	if f := got[1]; f.status != statusMissing || f.messages != 3 || f.readings != 6 || f.reason != "No answer" || !f.to.Equal(from.Add(7*every)) {
		t.Error(f)
	}
	if f := got[2]; f.status != statusLate || f.reason != "Came late" || f.readings != 0 {
		t.Error(f)
	}
	if en := l.entry(0); en.status != statusReceived || en.expected != 1 || en.received != 1 {
		t.Error(en)
	}
}
