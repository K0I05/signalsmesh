package api

import (
	"os"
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
	if len(rows) != 5 || rows["Bridge wind_speed"] == nil || rows["Bridge air_temperature"] == nil || rows["Never installed messages"] == nil {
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
	for _, w := range []string{"Data delivery by day", "Never installed", "below the target of 98", "Data came late"} {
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
	if s := strings.Join(names, " "); s != "contract-2026-11-01.csv contract-2026-11-01-outages.csv contract-2026-11-01-days.csv contract-2026-11-01.pdf" {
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
	// Sent again long after it came in time.
	// An update can't move a row into another chunk of a hypertable, which it
	// has to in the first hours of a chunk's first day.
	if _, err := e.dbExec(`WITH old AS (DELETE FROM stream_points WHERE ts > now() - interval '1 minute' RETURNING *)
		INSERT INTO stream_points SELECT (jsonb_populate_record(NULL::stream_points, to_jsonb(old) || jsonb_build_object('ts', ts - interval '2 hours'))).* FROM old`); err != nil {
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
