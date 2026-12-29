package engine

import (
	"encoding/csv"
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestSilentSpans(t *testing.T) {
	at := func(m int) time.Time { return time.Unix(0, 0).UTC().Add(time.Duration(m) * time.Minute) }
	var samples []Sample
	for _, m := range []int{-20, 5, 10, 14, 40, 45} {
		samples = append(samples, Sample{TS: at(m), Txt: "ok"})
	}
	got := alarmSpans(samples, Condition{Op: "silent"}, 10*time.Minute, at(0), at(60))
	want := []struct{ from, to, raised int }{{0, 5, 0}, {14, 40, 24}, {45, 60, 55}}
	if len(got) != len(want) {
		t.Fatalf("spans: %+v", got)
	}
	for i, w := range want {
		if g := got[i]; !g.From.Equal(at(w.from)) || !g.To.Equal(at(w.to)) || g.RaisedAt == nil || !g.RaisedAt.Equal(at(w.raised)) {
			t.Errorf("span %d: %+v, want %+v", i, g, w)
		}
	}
}

func TestSilentAlarm(t *testing.T) {
	f := newFixture(t, "engine_silent")
	labels := map[string]string{"kind": "wind-warning"}
	d := f.device("rule", labels)
	f.device("never sent anything", labels)
	spec, _ := json.Marshal(map[string]any{
		"source": map[string]any{"labels": labels, "stream": "wind_state"}, "condition": map[string]any{"op": "silent"}, "for": "15m", "severity": "critical",
	})
	if _, err := f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: "silent", Spec: spec, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	send := func() {
		if err := f.db.WritePoints(f.ctx, d, f.now, map[string]any{"wind_state": "clear"}); err != nil {
			t.Fatal(err)
		}
	}
	alarms := func(advance time.Duration) []store.Alarm {
		f.now = f.now.Add(advance)
		if err := f.eng.RunAlarms(f.ctx); err != nil {
			t.Fatal(err)
		}
		as, _ := f.db.Alarms(f.ctx, store.AlarmFilter{Workspace: f.ws, Limit: 10})
		return as
	}
	send()
	if as := alarms(14 * time.Minute); len(as) != 0 {
		t.Fatalf("too early: %+v", as)
	}
	if as := alarms(2 * time.Minute); len(as) != 1 || as[0].ClearedAt != nil || as[0].RaiseValue != nil {
		t.Fatalf("want one open alarm without a value: %+v", as)
	}
	if as := alarms(time.Hour); len(as) != 1 {
		t.Fatalf("raised again: %+v", as)
	}
	send()
	if as := alarms(time.Second); len(as) != 1 || as[0].ClearedAt == nil {
		t.Fatalf("not cleared: %+v", as)
	}
	var s AlarmSpec
	_ = json.Unmarshal([]byte(`{"source":{"labels":{"a":"b"},"stream":"x"},"condition":{"op":"silent"},"severity":"minor"}`), &s)
	if s.Validate() == nil {
		t.Fatal("silent without for should be refused")
	}
}

// After standby, silence raises nothing until devices had time to come back;
// one that stays quiet does raise its alarm then.
func TestSilentAlarmAfterStandby(t *testing.T) {
	f := newFixture(t, "engine_silent_standby")
	labels := map[string]string{"kind": "station"}
	back, quiet, before := f.device("comes back", labels), f.device("stays quiet", labels), f.device("quiet before", labels)
	spec, _ := json.Marshal(map[string]any{
		"source": map[string]any{"labels": labels, "stream": "wind_speed"}, "condition": map[string]any{"op": "silent"}, "for": "5m", "severity": "warning",
	})
	if _, err := f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: "quiet", Spec: spec, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	send := func(id string) {
		t.Helper()
		if err := f.db.WritePoints(f.ctx, id, f.now, map[string]any{"wind_speed": 3}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what string, want map[string]bool) { // device to whether its alarm is open
		t.Helper()
		if err := f.eng.RunAlarms(f.ctx); err != nil {
			t.Fatal(err)
		}
		as, err := f.db.Alarms(f.ctx, store.AlarmFilter{Workspace: f.ws, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, a := range as {
			got[a.ResourceID] = a.ClearedAt == nil
		}
		if !maps.Equal(got, want) {
			t.Fatalf("%s: alarms %v, want %v", what, got, want)
		}
	}
	// up lets the server run for a while, as takePart does.
	up := func(d time.Duration) {
		for end := f.now.Add(d); f.now.Before(end); {
			f.now = f.now.Add(aliveEvery)
			f.eng.member.listening.beat(f.now)
		}
	}
	send(before)
	up(6 * time.Minute)
	send(back)
	send(quiet)
	check("before standby", map[string]bool{before: true})

	f.now = f.now.Add(2 * time.Hour)
	check("the rule runs before the server noticed", map[string]bool{before: true})
	up(10 * time.Second)
	check("just awake", map[string]bool{before: true})
	send(back)
	send(before)
	up(10 * time.Second)
	check("a value clears during the wait", map[string]bool{before: false})
	up(listenWait)
	check("after the wait", map[string]bool{before: false, quiet: true})
}

func TestListening(t *testing.T) {
	var l listening
	now := time.Now()
	if !l.long(now) {
		t.Fatal("waits although the server's loops do not run")
	}
	l.beat(now)
	if l.long(now) || l.long(now.Add(awayAfter)) {
		t.Fatal("no wait after a start")
	}
	for range int(listenWait / awayAfter) {
		now = now.Add(awayAfter)
		l.beat(now)
	}
	if !l.long(now) {
		t.Fatal("still waits")
	}
	now = now.Add(-time.Hour)
	l.beat(now) // the clock was set back
	if l.long(now) {
		t.Fatal("no wait after the clock was set back")
	}
	for range int(listenWait / awayAfter) {
		now = now.Add(awayAfter)
		l.beat(now)
	}
	if !l.long(now) {
		t.Fatal("a clock that was set back makes the wait long")
	}
}

func TestWindReport(t *testing.T) {
	f := newFixture(t, "engine_wind_report")
	d := f.device("wind-flats", map[string]string{"kind": "wind-warning"})
	from := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	put := func(i int, west, east any, more map[string]any) {
		v := map[string]any{"wind_state": "clear", "high_wind": false, "threshold": 70, "degraded": false, "system_error": false, "display": " 30", "beacons_on": false,
			"station1.name": "west", "station1.enabled": true, "station1.valid": true, "station1.reason": "", "station1.gust": west,
			"station2.name": "east", "station2.enabled": true, "station2.valid": true, "station2.reason": "", "station2.gust": east}
		for _, s := range []string{"station1.gust", "station2.gust"} {
			if v[s] == nil {
				delete(v, s)
			}
		}
		if w, ok := west.(int); ok {
			v["gust"], v["governing_station"] = w, "west"
		}
		if e, ok := east.(int); ok {
			if w, both := west.(int); !both || e > w {
				v["gust"], v["governing_station"] = e, "east"
			}
		}
		for k, x := range more {
			v[k] = x
		}
		b, _ := json.Marshal(v) // as it comes from an edge node
		v = nil
		_ = json.Unmarshal(b, &v)
		if err := f.db.WritePoints(f.ctx, d, from.Add(time.Duration(i)*5*time.Minute), v); err != nil {
			t.Fatal(err)
		}
	}
	event := map[string]any{"wind_state": "high_wind", "high_wind": true, "beacons_on": true}
	noEast := map[string]any{"degraded": true, "station2.valid": false, "station2.reason": "no answer"}
	none := map[string]any{"wind_state": "no_data", "system_error": true, "display": "---",
		"station1.valid": false, "station1.reason": "no answer", "station2.valid": false, "station2.reason": "gust missing"}
	put(0, 30, 28, nil)
	put(1, 71, 60, event)
	put(2, 60, 88, event)
	put(3, 50, 40, map[string]any{"event.start": from.Add(5 * time.Minute).Format(time.RFC3339), "event.minutes": 10.0, "event.max_gust": 88, "event.stations": "west, east", "event.result": "over"})
	put(4, 40, nil, noEast)
	put(5, 40, nil, noEast)
	put(6, nil, nil, none)
	put(20, 20, 21, nil) // the edge node was off
	put(21, 75, 21, event)

	r := store.Report{WorkspaceID: f.ws, Name: "Wind log"}
	spec := ReportSpec{Kind: "wind", Labels: map[string]string{"kind": "wind-warning"}, Period: "day", Recipients: []string{"ops@example.com"}}
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
	to := from.AddDate(0, 0, 1)
	text, data, err := f.eng.BuildReport(f.ctx, r, spec, from, to)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"2 high wind events, beacons on for 15 min, 10 min with fewer stations, 5 min without any, highest gust 88 km/h (east)",
		"2026-12-19 00:05 to 2026-12-19 00:15, 10 min: up to 88 km/h (west, east), over",
		"2026-12-19 01:45 to 2026-12-19 01:50, 5 min: up to 75 km/h (west), still going on at the end",
		"2026-12-19 00:20 to 2026-12-19 00:30, 10 min: One station less. east: no answer",
		"2026-12-19 00:30 to 2026-12-19 00:35, 5 min: No valid station. west: no answer; east: gust missing",
		"2026-12-19 00:35 to 2026-12-19 01:40, 1 h 5 min: Nothing recorded",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	rows, err := csv.NewReader(strings.NewReader(string(data))).ReadAll()
	if err != nil || len(rows) != 10 {
		t.Fatalf("rows: %d %v", len(rows), err)
	}
	if got := strings.Join(rows[3], "|"); got != "wind-flats|2026-12-19 00:10|high_wind|yes|88|east|30|yes|west|60||yes||east|88||yes|" {
		t.Error(got)
	}
	events, err := f.eng.windEventsCSV(f.ctx, r, spec, from, to)
	if err != nil || strings.Count(string(events), "\n") != 6 {
		t.Fatalf("events: %v\n%s", err, events)
	}
	doc, err := f.eng.BuildReportPDF(f.ctx, r, spec, from, to)
	if err != nil || !strings.HasPrefix(string(doc), "%PDF") {
		t.Fatal(err)
	}
	// Nothing found must still be a report.
	spec.Labels = map[string]string{"kind": "other"}
	if text, _, err = f.eng.BuildReport(f.ctx, r, spec, from, to); err != nil || !strings.Contains(text, "No wind warning") {
		t.Fatal(text, err)
	}
	spec.Kind = "rain"
	if spec.Validate() == nil {
		t.Fatal("unknown kind")
	}
}
