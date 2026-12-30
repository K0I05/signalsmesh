package wxalert_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/wxalert"
	"github.com/K0I05/signalsmesh/internal/wxalert/wxalerttest"
)

var now = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func TestHazards(t *testing.T) {
	for name, want := range map[string]string{
		"freezing rain warning": "ice", "Flash Freeze Warning": "ice", "rainfall warning": "flood", "Flash Flood Watch": "flood", "Wind Chill Advisory": "cold", "extreme cold warning": "cold",
		"wind warning": "wind", "High Wind Watch": "wind", "Winter Storm Warning": "snow", "snow squall watch": "snow", "Blizzard Warning": "snow", "Dense Fog Advisory": "fog", "Gale Warning": "sea",
		"Red Flag Warning": "fire", "Tornado Warning": "tornado", "air quality warning": "air", "Tropical Storm Warning": "tropical", "Coastal Flood Advisory": "coast", "Freeze Warning": "cold", "911 Telephone Outage": "other",
	} {
		if got := wxalert.HazardOf(name); got != want {
			t.Errorf("%s: %s, not %s", name, got, want)
		}
	}
}

func TestReadCanada(t *testing.T) {
	s, c := wxalerttest.New(t)
	s.Canada(
		wxalerttest.Alert{ID: "a", Name: "freezing rain warning", Region: "NS", Colour: "orange", Text: "Ice  \nis coming.", Area: [4]float64{-64, 44, -63, 45}, Sent: now, Begins: now.Add(time.Hour), Ends: now.Add(9 * time.Hour)},
		wxalerttest.Alert{ID: "b", Name: "wind warning", Region: "NB", Area: [4]float64{-66, 45, -65, 46}, Sent: now},
		wxalerttest.Alert{ID: "c", Name: "special weather statement", Kind: "statement", Region: "NB", Area: [4]float64{-66, 45, -65, 46}, Sent: now},
		wxalerttest.Alert{ID: "d", Name: "fog advisory", Status: "ended", Region: "NB", Area: [4]float64{-66, 45, -65, 46}, Sent: now})
	list, mark, changed, err := c.Read(t.Context(), wxalert.Canada, nil, "")
	if err != nil || !changed || len(list) != 3 {
		t.Fatal(list, changed, err)
	}
	a := list[0]
	if a.Level != wxalert.Severe || a.Hazard != "ice" || a.In("fr").Name != "Fr freezing rain warning" || a.In("en").Text != "Ice  \nis coming." || a.In("en").Severity != "orange" || a.Regions[0] != "CA-NS" ||
		!a.Until().Equal(now.Add(9*time.Hour)) || !a.Begins.Equal(now.Add(time.Hour)) || !a.Shape.Has([2]float64{-63.5, 44.5}) {
		t.Errorf("%+v", a)
	}
	if list[1].Level != wxalert.Moderate || list[2].Level != wxalert.Minor || list[1].Over(now.Add(1000*time.Hour)) {
		t.Errorf("%+v", list[1:])
	}
	// While nothing changed there, the areas are not read again.
	s.Requests()
	if _, again, changed, err := c.Read(t.Context(), wxalert.Canada, nil, mark); err != nil || changed || again != mark || len(s.Requests()) != 1 {
		t.Error("read again", changed, err)
	}
	s.Canada()
	if list, _, changed, err := c.Read(t.Context(), wxalert.Canada, nil, mark); err != nil || !changed || len(list) != 0 {
		t.Error(list, changed, err)
	}
	// An alert whose area is missing must not vanish without a word.
	s.Canada(wxalerttest.Alert{ID: "a", Name: "wind warning", Region: "NS", Sent: now})
	if _, _, _, err := c.Read(t.Context(), wxalert.Canada, nil, ""); err == nil {
		t.Error("no error for an alert without an area")
	}
	s.Down(true)
	if _, _, _, err := c.Read(t.Context(), wxalert.Canada, nil, mark); err == nil {
		t.Error("no error while it is down")
	}
}

func TestReadUS(t *testing.T) {
	s, c := wxalerttest.New(t)
	s.Zone("forecast/MEZ001", [4]float64{-69, 45, -68, 46})
	s.US(
		wxalerttest.Alert{ID: "urn:1", Name: "Ice Storm Warning", Region: "ME", Severity: "Severe", VTEC: "/O.CON.KCAR.IS.W.0003.261230T1200Z-261231T0000Z/", Zones: []string{"forecast/MEZ001", "../etc"}, Sent: now, Ends: now.Add(time.Hour)},
		wxalerttest.Alert{ID: "urn:2", Name: "Required Weekly Test", Status: "Test", Region: "ME", Sent: now},
		wxalerttest.Alert{ID: "urn:3", Name: "Gale Warning", Region: "AN", Severity: "Unknown", Area: [4]float64{-70, 43, -69, 44}, Sent: now, Ends: now.Add(time.Hour)},
		wxalerttest.Alert{ID: "urn:4", Name: "Tornado Warning", Region: "TX", Severity: "Extreme", Area: [4]float64{-100, 30, -99, 31}, Sent: now, Ends: now.Add(time.Hour)})
	list, mark, _, err := c.Read(t.Context(), wxalert.US, []string{"US-ME", "US-SEA", "CA-NS"}, "")
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	a, b := list[0], list[1]
	if a.Key != "nws|KCAR.IS.W.0003" || a.Level != 3 || a.Hazard != "ice" || !slices.Equal(a.Zones, []string{"forecast/MEZ001"}) || a.In("fr").Instruction != "Stay home." || a.ID != "urn:1" {
		t.Errorf("%+v", a)
	}
	if b.Level != 1 || b.Regions[0] != wxalert.USSea || len(b.Shape) != 1 {
		t.Errorf("%+v", b)
	}
	if u := s.Requests()[0]; !strings.Contains(u, "ME") || !strings.Contains(u, "AN") || strings.Contains(u, "NS") {
		t.Error(u)
	}
	// Asking for other states is another list.
	if list, _, changed, err := c.Read(t.Context(), wxalert.US, nil, mark); err != nil || !changed || len(list) != 3 {
		t.Error(list, changed, err)
	}
	if z, err := c.Zone(t.Context(), "forecast/MEZ001"); err != nil || !z.Has([2]float64{-68.5, 45.5}) {
		t.Error(z, err)
	}
	for _, name := range []string{"forecast/MEZ009", "../alerts"} {
		if _, err := c.Zone(t.Context(), name); !errors.Is(err, wxalert.ErrNoZone) {
			t.Error(name, err)
		}
	}
}

// An answer that is not a list must not look like the end of all alerts.
func TestBrokenAnswers(t *testing.T) {
	for _, body := range []string{``, `{}`, `<html>`, `{"features": null}`, `{"numberMatched": 5000, "features": []}`, `{"features": [{"id": "x", "properties": {}}]}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		c := &wxalert.Client{HTTP: srv.Client(), CanadaURL: srv.URL, USURL: srv.URL}
		for _, source := range []string{wxalert.Canada, wxalert.US} {
			if list, _, _, err := c.Read(t.Context(), source, nil, ""); err == nil {
				t.Errorf("%s took %q for %v", source, body, list)
			}
		}
		srv.Close()
	}
}

func TestAreas(t *testing.T) {
	// A square with a hole, and a small island.
	s, err := wxalert.ParseShape(json.RawMessage(`{"type": "MultiPolygon", "coordinates": [
		[[[-64,44],[-63,44],[-63,45],[-64,45],[-64,44]], [[-63.6,44.4],[-63.4,44.4],[-63.4,44.6],[-63.6,44.6],[-63.6,44.4]]],
		[[[-60,44],[-59.9,44],[-59.9,44.1],[-60,44.1],[-60,44]]]]}`))
	if err != nil {
		t.Fatal(err)
	}
	a := s.Area()
	for _, x := range []struct {
		name   string
		line   [][2]float64
		within float64
		want   bool
	}{
		{"inside", [][2]float64{{-63.8, 44.2}}, 0, true},
		{"in the hole", [][2]float64{{-63.5, 44.5}}, 0, false},
		{"in the hole, near the edge", [][2]float64{{-63.5, 44.59}}, 2, true},
		{"on the island", [][2]float64{{-59.95, 44.05}}, 0, true},
		{"outside", [][2]float64{{-62.9, 44.5}}, 0, false},
		{"8 km outside", [][2]float64{{-62.9, 44.5}}, 9, true},
		{"8 km outside, 7 count", [][2]float64{{-62.9, 44.5}}, 7, false},
		{"a road through it, with both ends outside", [][2]float64{{-65, 44.3}, {-62, 44.3}}, 0, true},
		{"a road past it", [][2]float64{{-65, 43.5}, {-62, 43.5}}, 0, false},
	} {
		if got := a.Touches(x.line, x.within); got != x.want {
			t.Errorf("%s: %v", x.name, got)
		}
	}
	if g := s.Simplify(0.5); len(g) != 1 || len(g[0]) != 1 || !g.Has([2]float64{-63.8, 44.2}) {
		t.Error(g)
	}
	for _, raw := range []string{`null`, `{"type": "Point", "coordinates": [1, 2]}`, `{"type": "Polygon", "coordinates": [[[1, 2]]]}`} {
		if s, err := wxalert.ParseShape(json.RawMessage(raw)); err == nil && len(s) > 0 {
			t.Error(raw, s)
		}
	}
}

func TestSettings(t *testing.T) {
	good := `{"alerts": {"enabled": true, "sources": ["eccc"], "regions": ["CA-NS"], "skip": ["fog"], "from": 2, "places": {"assets": true, "devices": false, "labels": {"kind": "road"}}, "begun": true, "alarm": {}, "notify": {}}, "radar": {}}`
	s, err := wxalert.ParseSettings([]byte(good))
	if err != nil || s.Radar.Source != wxalert.RadarCanada || s.Alerts.Language != "en" {
		t.Fatal(s, err)
	}
	x := wxalert.Alert{Source: wxalert.Canada, Level: 2, Hazard: "ice", Regions: []string{"CA-NS"}, Begins: now.Add(time.Hour)}
	if !s.Alerts.Wants(x) || s.Alerts.ActsNow(x, now) || !s.Alerts.ActsNow(x, now.Add(time.Hour)) {
		t.Error("wants")
	}
	for name, change := range map[string]func(*wxalert.Alert){"source": func(a *wxalert.Alert) { a.Source = wxalert.US }, "level": func(a *wxalert.Alert) { a.Level = 1 }, "kind": func(a *wxalert.Alert) { a.Hazard = "fog" }, "region": func(a *wxalert.Alert) { a.Regions = []string{"CA-NB"} }} {
		y := x
		if change(&y); s.Alerts.Wants(y) {
			t.Error("wants another", name)
		}
	}
	if p := s.Alerts.Places; !p.Chooses(true, map[string]string{"kind": "road", "a": "b"}) || p.Chooses(true, nil) || p.Chooses(false, map[string]string{"kind": "road"}) {
		t.Error("places")
	}
	for _, bad := range []string{`{`, `{"alerts": {"enabled": true}}`, `{"alerts": {"sources": ["x"]}}`, `{"alerts": {"regions": ["CA-XX"]}}`, `{"alerts": {"skip": ["x"]}}`, `{"alerts": {"from": 5}}`, `{"alerts": {"within": 101}}`,
		`{"alerts": {"language": "de"}}`, `{"alerts": {"notify": {"from": 1}}}`, `{"alerts": {"notify": {"emails": ["A <a@example.com>"]}}}`, `{"radar": {"source": "x"}}`, `{"radar": {"within": 99}}`, `{"radar": {"from": "none"}}`, `{"x": 1}`} {
		if _, err := wxalert.ParseSettings([]byte(bad)); err == nil {
			t.Error("took", bad)
		}
	}
}
