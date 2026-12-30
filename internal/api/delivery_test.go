package api

import (
	"context"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A month of three weather stations: one with an outage, one whose link was
// down for a while, and one that never sent anything.
func TestDeliveryReport(t *testing.T) {
	e := newEnv(t, "api_delivery")
	mail := &fakeMailer{}
	e.eng.Mail = mail
	now := time.Date(2026, 12, 3, 7, 0, 0, 0, time.UTC)
	e.eng.Now = func() time.Time { return now }
	from, to := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	ws := e.workspace("Roads", "roads")
	labels := map[string]string{"kind": "weather-station"}

	// send stores what a device sent every 10 minutes from the day before on.
	send := func(name string, keep func(time.Time) bool) string {
		id, token := e.device(ws, name, labels, "")
		dev := e.as("Device " + token)
		var batch []map[string]any
		for at := from.Add(-24 * time.Hour); at.Before(to.Add(24 * time.Hour)); at = at.Add(10 * time.Minute) {
			if keep(at) {
				batch = append(batch, map[string]any{"ts": at.UnixMilli(), "values": map[string]any{"air_temperature": 4.5, "wind_speed": 12}})
			}
		}
		dev.must(202, "POST", "/api/v1/ingest", batch)
		return id
	}
	day := func(d, h int) time.Time { return time.Date(2026, 11, d, h, 0, 0, 0, time.UTC) }
	in := func(at, a, b time.Time) bool { return !at.Before(a) && at.Before(b) }
	broken := send("Bridge", func(at time.Time) bool { return !in(at, day(10, 0), day(11, 12)) })
	buffered := send("Hilltop", func(time.Time) bool { return true })
	e.device(ws, "Never installed", labels, "")

	// All of it came just now, which was late. Take that as on time, but for
	// the five hours that the link of one was down.
	var late int
	if err := e.dbQueryRow(`SELECT count(*) FROM late_samples`, &late); err != nil || late < 8000 {
		t.Fatal(late, err)
	}
	if _, err := e.dbExec(`DELETE FROM late_samples WHERE NOT (resource_id = $1 AND ts >= $2 AND ts < $3)`, buffered, day(20, 3), day(20, 8)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.dbExec(`UPDATE late_samples SET arrived_at = $1`, day(20, 8)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.dbExec(`UPDATE schema_migrations SET applied_at = $1`, from.AddDate(0, -1, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.dbExec(`UPDATE resources SET created_at = $1`, from.AddDate(0, -2, 0)); err != nil {
		t.Fatal(err)
	}
	// What the server works out is no sign of life.
	if err := e.db.WritePoints(t.Context(), broken, day(10, 6), map[string]any{"forecast": 1.0}); err != nil {
		t.Fatal(err)
	}

	spec := map[string]any{"kind": "delivery", "labels": labels, "period": "month", "every": "10m", "format": "both", "recipients": []string{"ops@example.com"},
		"targets": map[string]any{"delivery": 98, "uptime": 99, "feed": 99.5}}
	id := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/reports", map[string]any{"name": "Contract", "spec": spec})["id"].(string)
	csv := func(path string) map[string][]string {
		out := map[string][]string{}
		body := e.root.must(200, "GET", path, nil)["csv"].(string)
		for _, l := range strings.Split(strings.TrimSpace(body), "\n")[1:] {
			c := strings.Split(l, ",")
			out[c[0]+" "+c[1]] = c[2:]
		}
		return out
	}
	want := func(got []string, want string) {
		t.Helper()
		if s := strings.Join(got, ","); s != want {
			t.Errorf("got  %s\nwant %s", s, want)
		}
	}
	rows := csv("/api/v1/reports/" + id + "/preview")
	// 36 of 720 hours missing is 5 %. every, from, expected, received, missing, %, extra, late, feed, uptime, outages, minutes, longest, counted from, below
	want(rows["Bridge messages"], "10m,report,4320,4104,216,95.00,0,0,95.00,95.00,1,2160,2160,2026-11-01 00:00,delivery uptime feed")
	// 28 samples waited over 15 minutes, for 5 hours less the last of them.
	want(rows["Bridge readings"], "10m,report,8640,8208,432,95.00,0,0,95.00,95.00,1,2160,2160,2026-11-01 00:00,delivery uptime feed")
	want(rows["Hilltop messages"], "10m,report,4320,4320,0,100.00,0,29,99.30,100.00,0,0,0,2026-11-01 00:00,feed")
	want(rows["Never installed messages"], "10m,report,4320,0,4320,0.00,0,0,0.00,0.00,1,43200,43200,2026-11-01 00:00,delivery uptime feed")

	// The label of a device goes before the report; streams are counted one by one.
	if _, err := e.dbExec(`UPDATE resources SET labels = labels || '{"report_every": "5m"}' WHERE id = $1`, buffered); err != nil {
		t.Fatal(err)
	}
	spec["streams"] = []string{"air_temperature", "humidity"}
	e.root.must(200, "PUT", "/api/v1/reports/"+id, map[string]any{"name": "Contract", "spec": spec})
	rows = csv("/api/v1/reports/" + id + "/preview")
	if r := rows["Hilltop air_temperature"]; r[0] != "5m" || r[1] != "label" || r[2] != "8640" || r[5] != "50.00" {
		t.Error(r)
	}
	if r := rows["Hilltop humidity"]; r[3] != "0" || r[5] != "0.00" {
		t.Error(r)
	}

	// Or each that a device sends itself, which leaves out the forecast.
	spec["streams"] = []string{"*"}
	e.root.must(200, "PUT", "/api/v1/reports/"+id, map[string]any{"name": "Contract", "spec": spec})
	rows = csv("/api/v1/reports/" + id + "/preview")
	if len(rows) != 10 || rows["Bridge wind_speed"] == nil || rows["Bridge air_temperature"] == nil || rows["Never installed messages"] == nil {
		t.Error(rows)
	}

	// Without a rate it is estimated, and the present month ends now.
	if _, err := e.dbExec(`UPDATE resources SET labels = labels - 'report_every'`); err != nil {
		t.Fatal(err)
	}
	delete(spec, "streams")
	delete(spec, "every")
	e.root.must(200, "PUT", "/api/v1/reports/"+id, map[string]any{"name": "Contract", "spec": spec})
	out := e.root.must(200, "GET", "/api/v1/reports/"+id+"/preview", nil)
	if text := out["text"].(string); !strings.Contains(text, "estimated") || !strings.Contains(text, "Data came late") {
		t.Error(text)
	}
	rows = csv("/api/v1/reports/" + id + "/preview")
	if r := rows["Hilltop messages"]; r[0] != "10m" || r[1] != "estimate" || r[2] != "4320" {
		t.Error(r)
	}

	if r := rows["Never installed messages"]; r[0] != "10m" || r[1] != "others" || r[5] != "0.00" {
		t.Error(r)
	}

	code, doc := e.root.raw("GET", "/api/v1/reports/"+id+"/pdf", "")
	text := pdfText(t, []byte(doc))
	for _, w := range []string{"Messages delivered by day", "Readings delivered", "Never installed", "below the target of 98", "Data came late"} {
		if code != 200 || !strings.Contains(text, w) {
			t.Errorf("pdf: %d, lacks %q", code, w)
		}
	}
	if p := os.Getenv("SIGNALSMESH_KEEP_PDF"); p != "" {
		_ = os.WriteFile(p, []byte(doc), 0o644)
	}
	e.root.must(204, "POST", "/api/v1/reports/"+id+"/send", nil)
	mail.mu.Lock()
	defer mail.mu.Unlock()
	var names []string
	for _, a := range mail.sent[0].Attachments {
		names = append(names, a.Name)
	}
	if s := strings.Join(names, " "); s != "contract-2026-11-01.csv contract-2026-11-01-outages.csv contract-2026-11-01-failures.csv contract-2026-11-01-days.csv contract-2026-11-01.pdf" {
		t.Error(s)
	}
}

// Only the first arrival of a sample counts, and only that of device data.
func TestLateSamples(t *testing.T) {
	e := newEnv(t, "api_late")
	ws := e.workspace("Site", "site")
	id, token := e.device(ws, "d", nil, "")
	dev := e.as("Device " + token)
	soon, old := time.Now().Add(-10*time.Second), time.Now().Add(-time.Hour)
	send := func(at time.Time) {
		dev.must(202, "POST", "/api/v1/ingest", map[string]any{"ts": at.UnixMilli(), "values": map[string]any{"a": 1, "b": 2}})
	}
	count := func(sql string) (n int) {
		t.Helper()
		if err := e.dbQueryRow(sql, &n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	send(soon)
	if n := count(`SELECT count(*) FROM late_samples`); n != 0 {
		t.Fatal(n)
	}
	send(old)
	send(old)
	if n := count(`SELECT count(*) FROM late_samples`); n != 1 {
		t.Fatal(n)
	}
	// Sent again long after it came in time. TimescaleDB does not let an UPDATE
	// move a row to another day.
	if _, err := e.dbExec(`WITH moved AS (DELETE FROM stream_points WHERE ts > now() - interval '1 minute' RETURNING *)
		INSERT INTO stream_points (resource_id, stream, ts, num, txt, mark, checks)
		SELECT resource_id, stream, ts - interval '2 hours', num, txt, mark, checks FROM moved`); err != nil {
		t.Fatal(err)
	}
	send(soon.Add(-2 * time.Hour))
	if err := e.db.WritePoints(t.Context(), id, old.Add(-time.Hour), map[string]any{"c": 1.0}); err != nil {
		t.Fatal(err)
	}
	if n, m := count(`SELECT count(*) FROM late_samples`), count(`SELECT count(*) FROM sent_streams`); n != 1 || m != 2 {
		t.Fatal(n, m)
	}
}

// Every message that was due is in the log, with what became of it and why.
func TestDeliveryLog(t *testing.T) {
	e := newEnv(t, "api_delivery_log")
	now := time.Now().UTC().Truncate(24 * time.Hour).Add(12 * time.Hour) // the report is on the day before
	e.eng.Now = func() time.Time { return now }
	from := now.Add(-36 * time.Hour)
	ws := e.workspace("Roads", "roads")
	labels := map[string]string{"kind": "weather-station"}
	id, token := e.device(ws, "Bridge", labels, "")
	dev := e.as("Device " + token)
	at := func(minutes int) string { return from.Add(time.Duration(minutes) * time.Minute).Format(time.RFC3339) }
	var batch []map[string]any
	for m := 0; m < 24*60; m += 10 {
		values := map[string]any{"air_temperature": 4.5, "wind_speed": 12}
		if m == 50 {
			delete(values, "wind_speed")
		}
		if m < 100 || m > 150 {
			batch = append(batch, map[string]any{"ts": at(m), "values": values})
		}
	}
	dev.must(202, "POST", "/api/v1/ingest", batch)
	if _, err := e.dbExec(`DELETE FROM late_samples`); err != nil {
		t.Fatal(err)
	}
	// Two that the edge node could not read, one that the server refuses.
	line := func(m int, reason string) string { return `{"ts": "` + at(m) + `", "reason": "` + reason + `"}` + "\n" }
	if code, body := dev.raw("POST", "/api/v1/device/failures", line(50, "No wind")+line(100, "No answer")+line(110, "No answer")); code != 202 {
		t.Fatal(code, body)
	}
	dev.must(400, "POST", "/api/v1/device/failures", map[string]any{"reason": "no time"})
	dev.must(400, "POST", "/api/v1/ingest", map[string]any{"ts": at(120), "values": map[string]any{"bad name!": 1}})
	typ := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/device-types", map[string]any{"name": "strict", "spec": map[string]any{
		"strict": true, "streams": []map[string]any{{"name": "air_temperature", "type": "number"}, {"name": "wind_speed", "type": "number"}}}})["id"].(string)
	if _, err := e.dbExec(`UPDATE resources SET device_type_id = $1 WHERE id = $2`, typ, id); err != nil {
		t.Fatal(err)
	}
	dev.must(400, "POST", "/api/v1/ingest", map[string]any{"ts": at(130), "values": map[string]any{"other": 1}})

	rep := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/reports", map[string]any{"name": "Contract", "spec": map[string]any{
		"kind": "delivery", "labels": labels, "period": "day", "every": "10m", "recipients": []string{"ops@example.com"}}})["id"].(string)
	p := e.root.must(200, "GET", "/api/v1/reports/"+rep+"/preview", nil)
	for _, w := range []string{"Messages: 144 expected, 138 received, 6 missing", "Sensor readings: 288 expected, 275 received, 13 missing",
		"- Nothing came from the device: 3", "- No answer: 2", "- Refused by the server: "} {
		if !strings.Contains(p["text"].(string), w) {
			t.Errorf("lacks %q: %s", w, p["text"])
		}
	}
	if n := strings.Count(p["failures"].(string), "\n"); n != 6 { // the head, part of one, twice no answer, nothing, refused, nothing
		t.Error(p["failures"])
	}
	_, log := e.root.raw("GET", "/api/v1/reports/"+rep+"/log", "")
	lines := strings.Split(strings.TrimSpace(log), "\n")
	if len(lines) != 145 {
		t.Fatal(len(lines), log)
	}
	day := from.Format("2006-01-02")
	for i, w := range map[int]string{
		1:  "Bridge," + day + " 00:00:00,received," + day + " 00:00:00,,2,2,,,",
		6:  "Bridge," + day + " 00:50:00,incomplete," + day + " 00:50:00,,2,1,wind_speed,,No wind",
		11: "Bridge," + day + " 01:40:00,missing,,,2,0,air_temperature wind_speed,,No answer",
		13: "Bridge," + day + " 02:00:00,missing,,,2,0,air_temperature wind_speed,,Nothing came from the device",
	} {
		if lines[i] != w {
			t.Errorf("line %d: %s", i, lines[i])
		}
	}
	if !strings.Contains(lines[14], "Refused by the server") {
		t.Error(lines[14])
	}
	_, log = e.root.raw("GET", "/api/v1/reports/"+rep+"/log?failures=true", "")
	if n := strings.Count(log, "\n"); n != 8 {
		t.Error(n, log)
	}
	// Data that can't be read at all is noted by when it came.
	dev.must(400, "POST", "/api/v1/ingest", map[string]any{"values": 5})
	all, err := e.db.Failures(t.Context(), id, time.Now().Add(-time.Minute), time.Now().Add(time.Minute))
	if err != nil || len(all) == 0 {
		t.Fatal(all, err)
	}
}

// A report that is made while refused data is being written waits for it.
func TestFailuresBeingWritten(t *testing.T) {
	e := newEnv(t, "api_failures_written")
	id, _ := e.device(e.workspace("Roads", "roads"), "Bridge", nil, "")
	tx, err := e.db.Pool().Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Rows can be read but not written until this ends.
	if _, err := tx.Exec(t.Context(), `LOCK TABLE data_failures IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	e.db.Refused(id, "bad")
	time.Sleep(1500 * time.Millisecond) // the store writes every second
	found := make(chan int, 1)
	go func() {
		all, err := e.db.Failures(context.Background(), id, time.Now().Add(-time.Minute), time.Now().Add(time.Minute))
		if err != nil {
			t.Error(err)
		}
		found <- len(all)
	}()
	time.Sleep(300 * time.Millisecond)
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := <-found; n != 1 {
		t.Fatalf("%d failures, not the one being written", n)
	}
}

// How often a device sends is only taken from others if nothing else tells.
func TestDeliveryEstimate(t *testing.T) {
	e := newEnv(t, "api_delivery_estimate")
	now := time.Now().UTC().Truncate(time.Minute)
	e.eng.Now = func() time.Time { return now }
	ws := e.workspace("Roads", "roads")
	labels := map[string]string{"kind": "road-weather"}
	send := func(name string, created time.Duration, ago ...time.Duration) {
		id, token := e.device(ws, name, labels, "")
		if _, err := e.dbExec(`UPDATE resources SET created_at = $1 WHERE id = $2`, now.Add(-created), id); err != nil {
			t.Fatal(err)
		}
		var batch []map[string]any
		for _, a := range ago {
			batch = append(batch, map[string]any{"ts": now.Add(-a).UnixMilli(), "values": map[string]any{"a": 1}})
		}
		if len(batch) > 0 {
			e.as("Device "+token).must(202, "POST", "/api/v1/ingest", batch)
		}
	}
	const day = 24 * time.Hour
	var often []time.Duration
	for i := range 100 {
		often = append(often, time.Duration(i+1)*30*time.Second)
	}
	send("often", 60*day, often...)
	send("just added", 40*time.Minute, 32*time.Minute)
	send("a few", 5*time.Hour, 4*time.Hour, 232*time.Minute, 208*time.Minute, 200*time.Minute)
	send("stopped long ago", 60*day, 40*day, 40*day+time.Hour, 40*day+2*time.Hour, 40*day+3*time.Hour)
	send("never came", 60*day)
	rep := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/reports", map[string]any{"name": "Contract", "spec": map[string]any{
		"kind": "delivery", "labels": labels, "period": "week", "recipients": []string{"ops@example.com"}}})["id"].(string)
	p := e.root.must(200, "GET", "/api/v1/reports/"+rep+"/preview?current=true", nil)
	for _, w := range []string{"often,messages,30s,estimate,", "often,readings,30s,estimate," + fmt.Sprint(int(math.Round(now.Sub(now.Truncate(day).Add(-6*day)).Seconds()/30))) + ",100,", "just added,messages,,,,,,,,0,,,0,", "a few,messages,,,,,,,,0,,,0,", "stopped long ago,messages,1h,estimate,", "never came,messages,1h,others,"} {
		if !strings.Contains("\n"+p["csv"].(string), "\n"+w) {
			t.Errorf("lacks %q: %s", w, p["csv"])
		}
	}
	if !strings.Contains(p["text"].(string), "not known for 2 devices") {
		t.Error(p["text"])
	}
}

// A public station is published late every time, and read less often than it
// may measure. Neither is a fault.
func TestDeliveryPublicStation(t *testing.T) {
	e := newEnv(t, "api_delivery_public")
	now := time.Now().UTC().Truncate(time.Minute)
	e.eng.Now = func() time.Time { return now }
	ws := e.workspace("Roads", "roads")
	labels := map[string]string{"kind": "road-weather"}
	id, token := e.device(ws, "Public", labels, "")
	own, ownToken := e.device(ws, "Own", labels, "")
	const delay = 25 * time.Minute
	var batch []map[string]any
	for ago := 5 * 24 * time.Hour; ago >= delay; ago -= 8 * time.Minute {
		if ago < 30*time.Hour && ago > 26*time.Hour {
			continue // four hours in which nothing came
		}
		batch = append(batch, map[string]any{"ts": now.Add(-ago).UnixMilli(), "values": map[string]any{"a": 1}})
	}
	for _, tok := range []string{token, ownToken} {
		e.as("Device "+tok).must(202, "POST", "/api/v1/ingest", batch)
	}
	for _, q := range []string{
		`UPDATE late_samples SET arrived_at = ts + interval '25 minutes'`,
		// Once the source was slow.
		`UPDATE late_samples SET arrived_at = ts + interval '3 hours' WHERE ts > now() - interval '60 hours' AND ts < now() - interval '58 hours'`,
		`UPDATE schema_migrations SET applied_at = now() - interval '60 days'`,
		`UPDATE resources SET created_at = now() - interval '5 days'`,
	} {
		if _, err := e.dbExec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.dbExec(`INSERT INTO feed_stations (resource_id, source, station) VALUES ($1, 'canada', 'x')`, id); err != nil {
		t.Fatal(err)
	}
	rep := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/reports", map[string]any{"name": "Contract", "spec": map[string]any{
		"kind": "delivery", "labels": labels, "period": "week", "recipients": []string{"ops@example.com"}}})["id"].(string)
	row := func(name string) []string {
		csv := e.root.must(200, "GET", "/api/v1/reports/"+rep+"/preview?current=true", nil)["csv"].(string)
		for _, l := range strings.Split(csv, "\n") {
			if strings.HasPrefix(l, name+",messages,") {
				return strings.Split(l, ",")
			}
		}
		t.Fatal(csv)
		return nil
	}
	num := func(s string) float64 {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	// every, missing, late, feed, uptime
	r := row("Public")
	if r[2] != "10m" || num(r[6]) < 22 || num(r[6]) > 25 || num(r[9]) < 14 || num(r[9]) > 16 || num(r[10]) < 93 || num(r[10]) > 96 || num(r[11]) < 96 || num(r[11]) > 97.5 {
		t.Error(r)
	}
	if r := row("Own"); r[2] != "8m" || r[10] != "0.00" {
		t.Error(r)
	}
	if _, err := e.dbExec(`UPDATE resources SET labels = labels || '{"late_after": "30m"}' WHERE id = $1`, own); err != nil {
		t.Fatal(err)
	}
	if r := row("Own"); num(r[10]) < 90 {
		t.Error(r)
	}
}
