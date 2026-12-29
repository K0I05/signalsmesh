package wzdx

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
)

var now = time.Date(2026, 12, 28, 21, 30, 0, 0, time.UTC)

func zone() model.WorkZone {
	yes, began := true, now.Add(-time.Hour)
	return model.WorkZone{Resource: model.Resource{ID: "z1", Name: "Bridge deck", CreatedAt: now, Labels: map[string]string{"secret": "label"}}, UpdatedAt: now, Spec: model.WorkZoneSpec{
		Roads: []string{"Highway 102"}, Direction: "northbound", Description: "Night work", Path: [][2]float64{{44.8, -63.6}, {44.9, -63.5}},
		Starts: now.Add(-2 * time.Hour), Ends: now.Add(6 * time.Hour), BeganAt: &began, Workers: &yes, WorkersAt: &began, SpeedKPH: 70, Publish: true,
		Lanes: []model.WorkLane{{Type: "general", Status: "closed"}, {Type: "general", Status: "open"}, {Type: "shoulder", Status: "closed"}},
		Work:  []string{"surface-work"}, From: "Exit 5", To: "Exit 6", Devices: []string{"device-id"}}}
}

// What is written can be read again, and has what WZDx 4.2 requires.
func TestThereAndBack(t *testing.T) {
	hidden, done, late := zone(), zone(), zone()
	hidden.ID, hidden.Spec.Publish = "hidden", false
	done.ID, done.Spec.EndedAt = "done", &now
	late.ID, late.Spec.Ends = "late", now.Add(-time.Hour)
	raw, err := Encode(Publisher{ID: "src", Name: "Roads Dept", ContactEmail: "wz@example.com", Every: time.Minute}, []model.WorkZone{zone(), hidden, done, late}, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"device-id", "label", "hidden", "done", "license"} {
		if strings.Contains(string(raw), private) {
			t.Errorf("%s is in %s", private, raw)
		}
	}
	var out struct {
		Info     map[string]any `json:"feed_info"`
		Type     string         `json:"type"`
		Features []struct {
			ID         string                     `json:"id"`
			Type       string                     `json:"type"`
			Properties map[string]json.RawMessage `json:"properties"`
			Geometry   struct {
				Type        string      `json:"type"`
				Coordinates [][]float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"update_date", "publisher", "version", "data_sources"} {
		if out.Info[k] == nil {
			t.Errorf("feed_info has no %s", k)
		}
	}
	if out.Type != "FeatureCollection" || len(out.Features) != 2 {
		t.Fatalf("%s", raw)
	}
	f := out.Features[0]
	for _, k := range []string{"core_details", "start_date", "end_date", "is_start_date_verified", "is_end_date_verified", "is_start_position_verified", "is_end_position_verified", "location_method", "vehicle_impact"} {
		if f.Properties[k] == nil {
			t.Errorf("no %s", k)
		}
	}
	if f.Geometry.Coordinates[0][0] != -63.6 || string(f.Properties["vehicle_impact"]) != `"some-lanes-closed"` || string(f.Properties["is_start_date_verified"]) != "true" ||
		string(f.Properties["start_date"]) != `"2026-12-28T20:30:00Z"` {
		t.Errorf("%s", raw)
	}
	// Work that runs late stays in the feed.
	if got := string(out.Features[1].Properties["end_date"]); got != `"2026-12-28T23:00:00Z"` {
		t.Errorf("late: %s", got)
	}
	in, err := Decode(raw, now)
	if err != nil || len(in.Zones) != 2 || in.Skipped != 0 || in.Publisher != "Roads Dept" {
		t.Fatalf("%v %+v", err, in)
	}
	z, want := in.Zones[0], zone().Spec
	if z.Ref != "z1" || z.Name != "Bridge deck" || z.Spec.Path[1] != want.Path[1] || z.Spec.SpeedKPH != 70 || len(z.Spec.Lanes) != 3 || !*z.Spec.Workers || z.Spec.From != "Exit 5" || z.Spec.Direction != "northbound" {
		t.Errorf("%+v", z)
	}
}

// A part of the feed of the Kentucky Transportation Cabinet (public domain,
// CC0), as it was on 2026-12-28.
func TestRealFeed(t *testing.T) {
	raw, err := os.ReadFile("testdata/kytc.json")
	if err != nil {
		t.Fatal(err)
	}
	f, err := Decode(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	if f.Version != "4.1" || !strings.Contains(f.Publisher, "Kentucky") || len(f.Zones) != 4 || f.Skipped != 0 {
		t.Fatalf("%+v", f)
	}
	for _, z := range f.Zones {
		if len(z.Spec.Path) < 2 || z.Spec.Path[0][0] < 36 || z.Spec.Path[0][0] > 40 || z.Name == "" || z.Spec.State(now) != model.WorkActive || z.Spec.Effect() == "unknown" {
			t.Errorf("%+v, %s, %s", z, z.Spec.State(now), z.Spec.Effect())
		}
	}
}

func TestOddFeeds(t *testing.T) {
	for raw, want := range map[string]string{
		`<html>`: "not JSON", `{}`: "no feed_info", `[]`: "not JSON", `null`: "no feed_info",
		`{"road_event_feed_info": {"version": "3.1"}, "features": []}`: "version 3.1",
	} {
		if _, err := Decode([]byte(raw), now); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", raw, err)
		}
	}
	entry := func(id, core, props, geo string) string {
		return `{"id": ` + id + `, "properties": {"core_details": {` + core + `}, "start_date": "2026-12-01T00:00:00Z"` + props + `}, "geometry": ` + geo + `}`
	}
	line := `{"type": "LineString", "coordinates": [[-63, 44, 12.5], [-63.1, 44.1, 13]]}`
	list := []string{
		entry(`7`, `"event_type": "work-zone", "road_names": "not a list", "direction": "up"`, `, "end_date": "", "vehicle_impact": 3, "lanes": [{"order": 2, "status": "open"}, {"order": 1, "status": "closed", "type": "x"}, {"status": "?"}]`, line),
		entry(`"detour"`, `"event_type": "detour"`, ``, line),
		entry(`"nowhere"`, ``, ``, `{"type": "LineString", "coordinates": [[-63, 144], [1, 2]]}`),
		entry(`"nowhere"`, ``, ``, `null`),
		entry(`"point"`, `"name": "A\u0000B"`, ``, `{"type": "Point", "coordinates": [-63, 44]}`),
		entry(`"over"`, ``, `, "end_date": "2026-12-02T00:00:00Z"`, line),
		entry(`7`, ``, ``, line), `3`, `{"id": "x"}`,
	}
	f, err := Decode([]byte(`{"feed_info": {"version": 4}, "features": [`+strings.Join(list, ",")+`]}`), now)
	if err != nil || len(f.Zones) != 2 || f.Skipped != 5 {
		t.Fatalf("%v %+v", err, f)
	}
	z := f.Zones[0]
	if z.Ref != "7" || z.Name != "Work zone 7" || z.Spec.Effect() != "some-lanes-closed" || z.Spec.State(now) != model.WorkActive || z.Spec.Lanes[0].Status != "closed" {
		t.Errorf("%+v", z)
	}
	if f.Zones[1].Name != "AB" {
		t.Errorf("%q", f.Zones[1].Name)
	}
	// A long line is thinned out and keeps its ends.
	var at []string
	for range 5000 {
		at = append(at, "[-63, 44]")
	}
	at = append(at, "[-60, 40]")
	f, err = Decode([]byte(`{"feed_info": {}, "features": [`+entry(`"long"`, ``, ``, `{"type": "LineString", "coordinates": [`+strings.Join(at, ",")+`]}`)+`]}`), now)
	if err != nil || len(f.Zones) != 1 {
		t.Fatal(err)
	}
	if p := f.Zones[0].Spec.Path; len(p) > model.MaxWorkPath || len(p) < 200 || p[len(p)-1] != [2]float64{40, -60} {
		t.Errorf("%d corners, the last %v", len(p), p[len(p)-1])
	}
}
