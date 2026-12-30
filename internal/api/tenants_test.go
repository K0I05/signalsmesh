package api

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestTenants(t *testing.T) {
	e := newEnv(t, "api_tenants")
	ws, law, bank, far := e.workspace("Tower", "tower"), e.workspace("Law firm", "law"), e.workspace("Bank", "bank"), e.workspace("Far", "far")
	admin, editor, viewer := e.member(ws, "admin"), e.member(ws, "editor"), e.member(ws, "viewer")
	lawyer, banker, stranger := e.member(law, "viewer"), e.member(bank, "admin"), e.member(far, "admin")
	now := time.Now().UTC().Truncate(time.Microsecond)
	e.eng.Now = func() time.Time { return now }
	day := func(back int) string { return now.AddDate(0, 0, -back).Format(time.DateOnly) }

	main, _ := e.device(ws, "Main meter", nil, "")
	five, _ := e.device(ws, "Meter of floor 5", nil, "")
	six, _ := e.device(ws, "Meter of floor 6", nil, "")
	theirs, _ := e.device(far, "Far meter", nil, "")
	var values []store.ResourceValues
	n := 0.0
	for at := now.AddDate(0, 0, -50); !at.After(now); at = at.Add(30 * time.Minute) {
		n++
		for id, by := range map[string]float64{main: 10, five: 2, six: 3} {
			values = append(values, store.ResourceValues{ResourceID: id, TS: at, Values: map[string]any{"energy": n * by}})
		}
	}
	if err := e.db.WriteMany(t.Context(), values); err != nil {
		t.Fatal(err)
	}
	id := editor.must(201, "POST", "/api/v1/assets", map[string]any{"workspaceId": ws, "name": "Tower"})["id"].(string)
	meter := func(id string) map[string]any {
		return map[string]any{"device": id, "stream": "energy", "fuel": "electricity"}
	}
	setup := map[string]any{"enabled": true, "type": "office", "area": 1000, "region": "CA-NS", "tz": "UTC", "hours": []any{}, "meters": []any{meter(main)}, "tariffs": map[string]any{"electricity": map[string]any{"price": 0.2}}}
	editor.must(200, "PUT", "/api/v1/resources/"+id+"/attributes/server", map[string]any{"building": setup})

	all := "/api/v1/buildings/" + id + "/tenants"
	tenant := func(name, ws, starts, ends string, meters ...any) map[string]any {
		return map[string]any{"name": name, "place": "Floor 5", "area": 100, "workspaceId": ws, "starts": starts, "ends": ends, "meters": meters}
	}
	// Whoever adds a tenant lets another workspace see something.
	editor.must(403, "POST", all, tenant("Law firm", law, day(20), "", meter(five)))
	stranger.must(404, "POST", all, tenant("Law firm", law, day(20), "", meter(five)))
	admin.must(400, "POST", all, tenant("Law firm", law, day(20), "", meter(theirs)))
	admin.must(400, "POST", all, tenant("Law firm", ws, day(20), "", meter(five)))
	admin.must(400, "POST", all, tenant("Law firm", law, "", "", meter(five)))
	wrong := meter(main)
	wrong["unit"] = "MWh"
	admin.must(400, "POST", all, tenant("Law firm", law, day(20), "", wrong))

	one := admin.must(201, "POST", all, tenant("Law firm", law, day(20), "", meter(five)))["id"].(string)
	admin.must(409, "POST", all, tenant("Bank", bank, day(40), day(20), meter(five)))
	two := admin.must(201, "POST", all, tenant("Bank", bank, day(40), day(21), meter(five)))["id"].(string)
	admin.must(201, "POST", all, tenant("Studio", "", day(45), "", meter(six)))
	run := func() {
		t.Helper()
		if err := e.eng.RunRoads(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	run()

	// The people of the building see everybody, and what is left over.
	v := viewer.must(200, "GET", all, nil)
	items, whole := v["items"].([]any), v["whole"].(map[string]any)
	if len(items) != 3 || v["canEdit"] != false || items[0].(map[string]any)["name"] != "Law firm" || items[2].(map[string]any)["there"] != false || v["names"].(map[string]any)[five] != "Meter of floor 5" {
		t.Fatal(v)
	}
	// 48 readings a day, and the floor had a tenant on each of the 30 days.
	if whole["days"] != 30.0 || math.Abs(whole["used"].(float64)-30*480) > 1 || math.Abs(whole["rest"].(map[string]any)["electricity"].(float64)-30*(480-96-144)) > 1 {
		t.Fatal(whole)
	}
	if l := items[0].(map[string]any)["last"].(map[string]any); l["days"] != 20.0 || math.Abs(l["used"].(float64)-20*96) > 1 || math.Abs(l["perArea"].(float64)-0.96) > 0.01 {
		t.Fatal(l)
	}
	lawyer.must(404, "GET", all, nil)
	lawyer.must(404, "GET", "/api/v1/buildings/"+id, nil)
	lawyer.must(404, "GET", "/api/v1/resources/"+id, nil)

	// A tenant sees its own days, and nothing about anybody else.
	if l := lawyer.must(200, "GET", "/api/v1/tenancies?workspace="+law, nil)["items"].([]any); len(l) != 1 || l[0].(map[string]any)["building"] != "Tower" || l[0].(map[string]any)["id"] != one {
		t.Fatal(l)
	}
	if l := stranger.must(200, "GET", "/api/v1/tenancies", nil)["items"].([]any); len(l) != 0 {
		t.Fatal(l)
	}
	lawyer.must(404, "GET", "/api/v1/tenancies/"+two, nil)
	stranger.must(404, "GET", "/api/v1/tenancies/"+one, nil)
	mine := lawyer.must(200, "GET", "/api/v1/tenancies/"+one, nil)
	days := mine["days"].([]any)
	if len(days) != 21 || days[0].(map[string]any)["day"] != day(20) || math.Abs(mine["last"].(map[string]any)["cost"].(float64)-20*96*0.2) > 0.1 || len(mine["rates"].(map[string]any)) != 1 {
		t.Fatal(mine)
	}
	if s := mine["shape"].(map[string]any); math.Abs(s["closed"].([]any)[3].(float64)-4) > 0.01 || s["open"].([]any)[3] != nil {
		t.Fatal(s)
	}
	text, _ := json.Marshal(mine)
	for _, secret := range []string{main, five, six, id, "Bank", "Studio", ws} {
		if strings.Contains(string(text), secret) {
			t.Errorf("a tenant learns %s", secret)
		}
	}
	if d := banker.must(200, "GET", "/api/v1/tenancies/"+two, nil)["days"].([]any); len(d) != 20 || d[19].(map[string]any)["day"] != day(21) {
		t.Fatal(d)
	}
	viewer.must(200, "GET", "/api/v1/tenancies/"+one, nil)
	code, csv := lawyer.raw("GET", "/api/v1/tenancies/"+one+"/energy.csv", "")
	if lines := strings.Split(strings.TrimSpace(csv), "\n"); code != 200 || !strings.HasPrefix(csv, "day,days with readings,days,Electricity (kWh)") || len(lines) != 21 || !strings.HasPrefix(lines[1], day(20)+",1,1,96.0,96.0,19.20,19.20,") {
		t.Fatal(code, csv)
	}
	if code, csv = lawyer.raw("GET", "/api/v1/tenancies/"+one+"/energy.csv?by=month", ""); code != 200 || !strings.HasPrefix(csv, "month,") {
		t.Fatal(code, csv)
	}
	if code, _ = stranger.raw("GET", "/api/v1/tenancies/"+one+"/energy.csv", ""); code != 404 {
		t.Fatal(code)
	}

	// Days that are no longer its own are gone at once.
	admin.must(404, "PUT", all+"/"+ws, tenant("Law firm", law, day(10), "", meter(five)))
	admin.must(200, "PUT", all+"/"+one, tenant("Law firm", law, day(10), "", meter(five)))
	if d := lawyer.must(200, "GET", "/api/v1/tenancies/"+one, nil)["days"].([]any); len(d) != 11 || d[0].(map[string]any)["day"] != day(10) {
		t.Fatal(d)
	}
	// Other meters: nothing of the old ones stays.
	admin.must(409, "PUT", all+"/"+one, tenant("Law firm", law, day(10), "", meter(six)))
	admin.must(200, "PUT", all+"/"+one, tenant("Law firm", law, day(10), "", meter(main)))
	if d := lawyer.must(200, "GET", "/api/v1/tenancies/"+one, nil)["days"].([]any); len(d) != 0 {
		t.Fatal(d)
	}
	run()
	if d := lawyer.must(200, "GET", "/api/v1/tenancies/"+one, nil)["last"].(map[string]any); math.Abs(d["used"].(float64)-10*480) > 1 {
		t.Fatal(d)
	}
	editor.must(403, "DELETE", all+"/"+one, nil)
	admin.must(204, "DELETE", all+"/"+one, nil)
	lawyer.must(404, "GET", "/api/v1/tenancies/"+one, nil)
}
