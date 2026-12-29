package api

import (
	"net/url"
	"testing"
	"time"
)

func TestStates(t *testing.T) {
	e := newEnv(t, "api_states")
	ws := e.workspace("Site", "site")
	partner := e.workspace("Partner", "partner")
	d, tok := e.device(ws, "station", nil, "")
	dev := e.as("Device " + tok)
	loc, err := time.LoadLocation("America/Halifax")
	if err != nil {
		t.Skip(err)
	}
	// Clocks went back on 1 November 2026, so that day has 25 hours.
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, loc)
	send := func(stream string, at time.Duration, v any) {
		t.Helper()
		dev.must(202, "POST", "/api/v1/ingest", []map[string]any{{"ts": day.Add(at).UnixMilli(), "values": map[string]any{stream: v}}})
	}
	h := time.Hour
	for i, v := range []float64{5, 12, 12, 20, 5} { // from half an hour before midnight, an hour apart
		send("wind", -h/2+time.Duration(i)*h, v)
	}
	ask := func(c client, stream, rules string, to time.Duration, more string) map[string]float64 {
		t.Helper()
		q := "?from=" + url.QueryEscape(day.UTC().Format(time.RFC3339)) + "&to=" + url.QueryEscape(day.Add(to).UTC().Format(time.RFC3339)) + "&states=" + url.QueryEscape(rules)
		out := map[string]float64{}
		for _, x := range c.must(200, "GET", "/api/v1/devices/"+d+"/streams/"+stream+q+more, nil)["states"].([]any) {
			s := x.(map[string]any)
			k := "other"
			if r, ok := s["rule"]; ok {
				k = "rule " + string(rune('0'+int(r.(float64))))
			} else if v, ok := s["value"]; ok {
				switch v := v.(type) {
				case string:
					k = v
				case float64:
					k = string(rune('0' + int(v)))
				}
			}
			if more != "" {
				ts, _ := time.Parse(time.RFC3339, s["ts"].(string))
				k = ts.In(loc).Format("01-02 15h ") + k
			}
			out[k] += s["seconds"].(float64) / 3600
		}
		return out
	}
	same := func(name string, got, want map[string]float64) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("%s: %v, want %v", name, got, want)
			return
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %v, want %v", name, got, want)
				return
			}
		}
	}
	rules := `[{"op":">=","value":17},{"op":">=","value":10}]`
	// The reading before midnight still holds, and the last one for 3.5 hours.
	same("rules", ask(e.root, "wind", rules, 25*h, ""), map[string]float64{"other": 0.5 + 3.5, "rule 1": 2, "rule 0": 1})
	same("end of the period", ask(e.root, "wind", rules, 4*h, ""), map[string]float64{"other": 0.5 + 0.5, "rule 1": 2, "rule 0": 1})
	same("hold", ask(e.root, "wind", rules, 25*h, "&hold=30m&bucket=24h&tz=America/Halifax"), map[string]float64{"11-01 00h other": 0.5, "11-01 00h rule 1": 1, "11-01 00h rule 0": 0.5})
	same("hours", ask(e.root, "wind", rules, 2*h, "&bucket=1h&tz=America/Halifax"), map[string]float64{
		"11-01 00h other": 0.5, "11-01 00h rule 1": 0.5, "11-01 01h rule 1": 1})

	// Texts are categories of their own, and long ones are split over days.
	send("road", 0, "dry")
	send("road", 23*h, "wet")
	send("road", 26*h, "ice")
	same("texts by day", ask(e.root, "road", "", 28*h, "&bucket=24h&tz=America/Halifax&hold=48h"), map[string]float64{
		"11-01 00h dry": 23, "11-01 00h wet": 2, "11-02 00h wet": 1, "11-02 00h ice": 2})
	same("text rules", ask(e.root, "road", `[{"op":"!=","value":"dry"},{"op":"default"}]`, 28*h, "&hold=48h"), map[string]float64{"11-01 00h rule 1": 23, "11-01 00h rule 0": 5})
	send("pump", 0, true)
	send("pump", h, false)
	send("pump", 2*h, true)
	same("yes or no", ask(e.root, "pump", `[{"op":"=","value":true}]`, 2*h, ""), map[string]float64{"rule 0": 1, "other": 1})
	same("numbers", ask(e.root, "pump", "", 2*h, ""), map[string]float64{"1": 1, "0": 1})

	path := "/api/v1/devices/" + d + "/streams/wind?states="
	for _, bad := range []string{"x", `[{"op":">","value":"a"}]`, `[{"op":"~","value":1}]`, `[{"op":"="}]`} {
		e.root.must(400, "GET", path+url.QueryEscape(bad), nil)
	}
	e.root.must(400, "GET", path+"&hold=soon", nil)
	e.root.must(400, "GET", path+"&bucket=1ms", nil)

	// A share that starts now shows nothing of the reading before it.
	out := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "ops@partner"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+partner+"/members", map[string]any{"email": "ops@partner", "role": "admin"})
	ops := e.as("Bearer " + out["token"].(string))
	ops.must(404, "GET", path, nil)
	now := time.Now()
	dev.must(202, "POST", "/api/v1/ingest", []map[string]any{{"ts": now.Add(-time.Minute).UnixMilli(), "values": map[string]any{"wind": 20.0}}})
	e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": d,
		"granteeKind": "workspace", "granteeId": partner, "permissions": []string{"view", "read_data"}, "dataFrom": now.UTC().Format(time.RFC3339)})
	if got := ops.must(200, "GET", path, nil)["states"].([]any); len(got) != 0 {
		t.Errorf("a share from now on shows an older reading: %v", got)
	}
	if got := e.root.must(200, "GET", path, nil)["states"].([]any); len(got) != 1 || got[0].(map[string]any)["value"] != 20.0 {
		t.Errorf("the owner sees %v", got)
	}
}
