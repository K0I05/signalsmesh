package api

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/engine"
)

type kept []engine.Event

func (k *kept) Notify(_ context.Context, _ engine.AlarmNotify, ev engine.Event) error {
	*k = append(*k, ev)
	return nil
}

func TestRelations(t *testing.T) {
	e := newEnv(t, "api_relations")
	ws, other := e.workspace("Town", "town"), e.workspace("Rink operator", "rink")
	editor, viewer, admin := e.member(ws, "editor"), e.member(ws, "viewer"), e.member(ws, "admin")
	partner, stranger := e.member(other, "editor"), e.member(e.workspace("Else", "else"), "viewer")
	now := time.Now().UTC()
	e.eng.Now = func() time.Time { return now }
	told := &kept{}
	e.eng.Notify = told

	asset := func(name string, labels map[string]string) string {
		return editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": name, "labels": labels})["id"].(string)
	}
	arena := asset("Arena", map[string]string{"kind": "building"})
	pad, skating := asset("Ice pad", map[string]string{"building": "arena"}), asset("Public skating", map[string]string{"kind": "event"})
	pump, pumpToken := e.device(ws, "Brine pump", nil, "")
	sensor, sensorToken := e.device(ws, "Ice sensor", map[string]string{"measures": "ice-pad"}, "")

	add := func(from, kind, to, medium string) map[string]any {
		return map[string]any{"from": from, "to": to, "kind": kind, "medium": medium}
	}
	cools := add(pump, "feeds", pad, "cooling")
	cools["startsAt"] = now.Add(-time.Hour).Format(time.RFC3339)
	feeds := editor.must(201, "POST", "/api/v1/relations", cools)["id"].(string)
	editor.must(201, "POST", "/api/v1/relations", add(pad, "serves", skating, ""))
	editor.must(409, "POST", "/api/v1/relations", add(pump, "feeds", pad, "cooling"))
	editor.must(400, "POST", "/api/v1/relations", add(pump, "feeds", pump, ""))
	editor.must(400, "POST", "/api/v1/relations", add(pump, "likes", pad, ""))
	editor.must(400, "POST", "/api/v1/relations", add(pump, "controls", pad, "power"))
	viewer.must(403, "POST", "/api/v1/relations", add(arena, "contains", pump, ""))
	partner.must(400, "POST", "/api/v1/relations", add(arena, "contains", pump, ""))

	// The label suggests what the sensor measures and where the pad is.
	sug := editor.must(200, "GET", "/api/v1/relations/suggestions?workspace="+ws, nil)
	if l := items(sug); len(l) != 2 || sug["total"] != 2.0 {
		t.Fatal(sug)
	}
	viewer.must(403, "GET", "/api/v1/relations/suggestions?workspace="+ws, nil)
	editor.must(201, "POST", "/api/v1/relations", add(sensor, "measures", pad, ""))
	refuse := map[string]any{"from": arena, "to": pad, "kind": "contains"}
	partner.must(404, "POST", "/api/v1/relations/suggestions/refuse", refuse)
	editor.must(204, "POST", "/api/v1/relations/suggestions/refuse", refuse)
	if l := items(editor.must(200, "GET", "/api/v1/relations/suggestions?workspace="+ws, nil)); len(l) != 0 {
		t.Fatal(l)
	}

	// Nothing is inside itself.
	in := editor.must(201, "POST", "/api/v1/relations", add(arena, "contains", pad, ""))["id"].(string)
	editor.must(400, "POST", "/api/v1/relations", add(pad, "contains", arena, ""))

	a := viewer.must(200, "GET", "/api/v1/resources/"+pump+"/affects", nil)
	if n := names(a); !slices.Equal(n, []string{"Ice pad", "Public skating"}) || a["hidden"] != 0.0 {
		t.Fatal(a)
	}
	l := viewer.must(200, "GET", "/api/v1/relations?workspace="+ws, nil)
	if len(items(l)) != 4 || len(l["things"].(map[string]any)) != 5 || items(l)[0]["canEdit"] != false {
		t.Fatal(l)
	}

	// Someone who sees the pump learns that it feeds something, not what.
	stranger.must(404, "GET", "/api/v1/resources/"+pump+"/relations", nil)
	admin.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": pump, "granteeKind": "workspace", "granteeId": other, "permissions": []string{"view", "read_data"}})
	p := partner.must(200, "GET", "/api/v1/resources/"+pump+"/relations", nil)
	if l := items(p); len(l) != 1 || l[0]["from"] != pump || l[0]["to"] != nil || l[0]["canEdit"] != false || len(p["things"].(map[string]any)) != 1 {
		t.Fatal(p)
	}
	p = partner.must(200, "GET", "/api/v1/resources/"+pump+"/affects", nil)
	if l := items(p); len(l) != 2 || p["hidden"] != 2.0 || l[0]["name"] != nil || l[0]["id"] != nil || l[1]["from"] != nil {
		t.Fatal(p)
	}
	partner.must(403, "DELETE", "/api/v1/relations/"+feeds, nil)
	partner.must(404, "DELETE", "/api/v1/relations/"+in, nil)
	if l := items(partner.must(200, "GET", "/api/v1/relations", nil)); len(l) != 0 {
		t.Fatal(l)
	}

	// The pump stops, and the ice gets warm.
	rule := func(name, stream, op string, value float64, severity string, device string) {
		editor.must(201, "POST", "/api/v1/workspaces/"+ws+"/alarm-rules", map[string]any{"name": name, "enabled": true, "spec": map[string]any{
			"source": map[string]any{"deviceId": device, "stream": stream}, "condition": map[string]any{"op": op, "value": value}, "severity": severity,
			"notify": map[string]any{"emails": []string{"rink@example.com"}}}})
	}
	rule("Pump stopped", "running", "eq", 0, "critical", pump)
	rule("Ice too warm", "temperature", "gt", -4, "major", sensor)
	send := func(token string, values map[string]any) {
		e.as("Device "+token).must(202, "POST", "/api/v1/ingest", map[string]any{"ts": now.UnixMilli(), "values": values})
	}
	send(pumpToken, map[string]any{"running": 0})
	if err := e.eng.RunAlarms(t.Context()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(20 * time.Minute)
	send(sensorToken, map[string]any{"temperature": -3})
	if err := e.eng.RunAlarms(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(*told) != 2 || !slices.Equal((*told)[0].Affects, []string{"Ice pad", "Public skating"}) || (*told)[0].Cause != nil ||
		(*told)[1].Cause == nil || (*told)[1].Cause.Rule != "Pump stopped" || !slices.Equal((*told)[1].Affects, []string{"Ice pad", "Public skating"}) {
		t.Fatalf("%+v", *told)
	}
	al := items(viewer.must(200, "GET", "/api/v1/workspaces/"+ws+"/alarms?open=true", nil))
	if len(al) != 2 || al[1]["cause"] != nil || al[1]["ruleName"] != "Pump stopped" || al[0]["cause"].(map[string]any)["id"] != al[1]["id"] ||
		al[1]["affects"].(map[string]any)["names"].([]any)[1] != "Public skating" {
		t.Fatal(al)
	}
	if l := viewer.must(200, "GET", "/api/v1/resources/"+sensor+"/affects", nil)["causes"].([]any); len(l) != 1 || l[0].(map[string]any)["ruleName"] != "Pump stopped" {
		t.Fatal(l)
	}
	things := viewer.must(200, "GET", "/api/v1/relations?workspace="+ws, nil)["things"].(map[string]any)
	if things[pump].(map[string]any)["alarm"] != "critical" || things[pad].(map[string]any)["alarm"] != nil {
		t.Fatal(things)
	}
	if things := partner.must(200, "GET", "/api/v1/resources/"+pump+"/relations", nil)["things"].(map[string]any); things[pump].(map[string]any)["alarm"] != nil {
		t.Fatal("a share does not tell alarms", things)
	}

	// Ended is kept, and explains nothing any more.
	editor.must(400, "PATCH", "/api/v1/relations/"+feeds, map[string]any{"endsAt": now.Add(-time.Hour * 24).Format(time.RFC3339)})
	editor.must(200, "PATCH", "/api/v1/relations/"+feeds, map[string]any{"endsAt": time.Now().Format(time.RFC3339Nano), "note": "replaced"})
	now = now.Add(time.Minute)
	al = items(viewer.must(200, "GET", "/api/v1/workspaces/"+ws+"/alarms?open=true", nil))
	if al[0]["cause"] != nil || al[1]["affects"] != nil {
		t.Fatal(al)
	}
	if n, all := len(items(viewer.must(200, "GET", "/api/v1/relations?workspace="+ws, nil))), len(items(viewer.must(200, "GET", "/api/v1/relations?ended=true&workspace="+ws, nil))); n != 3 || all != 4 {
		t.Fatal(n, all)
	}
	again := editor.must(201, "POST", "/api/v1/relations", add(pump, "feeds", pad, "cooling"))["id"].(string)
	editor.must(409, "PATCH", "/api/v1/relations/"+feeds, map[string]any{"endsAt": ""}) // both at once

	// The table out and in again.
	csv := func() string {
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/relations/export.csv?ended=true&workspace="+ws, nil)
		req.Header.Set("Authorization", viewer.auth)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	table := csv()
	if strings.Count(table, "\n") != 6 || !strings.Contains(table, "Brine pump,feeds,Ice pad,cooling,") || !strings.Contains(table, "replaced") {
		t.Fatal(table)
	}
	for _, x := range []string{feeds, again, in} {
		editor.must(204, "DELETE", "/api/v1/relations/"+x, nil)
	}
	imp := func(text string, dry bool) map[string]any {
		return editor.must(200, "POST", "/api/v1/relations/import?workspace="+ws, map[string]any{"csv": text, "dryRun": dry})
	}
	if r := imp(table, true); r["added"] != 3.0 || r["same"] != 2.0 {
		t.Fatal(r)
	}
	if r := imp(table, false); r["added"] != 3.0 || r["same"] != 2.0 || csv() == "" {
		t.Fatal(r)
	}
	if r := imp(table, false); r["added"] != 0.0 || r["same"] != 5.0 {
		t.Fatal(r)
	}
	r := imp("from,kind,to\nArena,contains,Brine pump\nNowhere,contains,Arena\nIce pad,contains,\n", false)
	if l := r["problems"].([]any); r["added"] != 0.0 || len(l) != 2 || l[0].(map[string]any)["line"] != 3.0 {
		t.Fatal(r)
	}
	if r := imp("from,kind,to\nArena,contains,Brine pump\nBrine pump,contains,Arena\n", false); r["added"] != 0.0 || len(r["problems"].([]any)) != 1 {
		t.Fatal(r)
	}
	for _, text := range []string{"", "a,b\n1,2", "from,kind\n", "from,kind,to\n\"x"} {
		if r := imp(text, false); len(r["problems"].([]any)) == 0 {
			t.Fatal(text, r)
		}
	}
	viewer.must(403, "POST", "/api/v1/relations/import?workspace="+ws, map[string]any{"csv": table})

	// Relations go with their things.
	editor.must(204, "DELETE", "/api/v1/devices/"+pump, nil)
	if n := len(items(viewer.must(200, "GET", "/api/v1/relations?workspace="+ws, nil))); n != 3 {
		t.Fatal(n)
	}
}
