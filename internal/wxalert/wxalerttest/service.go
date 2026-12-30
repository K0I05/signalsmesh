// Package wxalerttest is a stand-in for the services of weather alerts.
package wxalerttest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/wxalert"
)

// Alert is one that a service has. Canada takes the colour and the area, the
// US the severity, and either an area or zones.
type Alert struct {
	ID, Name, Region, Colour, Severity, Text string
	Kind                                     string // of Canada: warning if empty
	Status                                   string
	VTEC                                     string
	Area                                     [4]float64 // west, south, east, north; none if all are 0
	Zones                                    []string
	Sent, Begins, Ends                       time.Time
}

// Service answers for both.
type Service struct {
	mu       sync.Mutex
	canada   []Alert
	us       []Alert
	zones    map[string][4]float64
	down     bool
	requests []string
}

// New starts one, and a client of it.
func New(t *testing.T) (*Service, *wxalert.Client) {
	s := &Service{zones: map[string][4]float64{}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return s, &wxalert.Client{HTTP: srv.Client(), CanadaURL: srv.URL + "/ca", USURL: srv.URL + "/us"}
}

// Canada and US replace what the service has.
func (s *Service) Canada(list ...Alert) { s.mu.Lock(); defer s.mu.Unlock(); s.canada = list }

// US replaces what the US service has.
func (s *Service) US(list ...Alert) { s.mu.Lock(); defer s.mu.Unlock(); s.us = list }

// Zone gives a zone of the US its area.
func (s *Service) Zone(name string, box [4]float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.zones[name] = box
}

// Down has the service answer with errors, or work again.
func (s *Service) Down(v bool) { s.mu.Lock(); defer s.mu.Unlock(); s.down = v }

// Requests returns the addresses asked for since the last call.
func (s *Service) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.requests
	s.requests = nil
	return out
}

func box(b [4]float64) any {
	if b == [4]float64{} {
		return nil
	}
	return map[string]any{"type": "Polygon", "coordinates": [][][2]float64{{{b[0], b[1]}, {b[2], b[1]}, {b[2], b[3]}, {b[0], b[3]}, {b[0], b[1]}}}}
}

func at(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.URL.RequestURI())
	if s.down {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	features := []any{}
	add := func(id string, area any, p map[string]any) {
		features = append(features, map[string]any{"type": "Feature", "id": id, "geometry": area, "properties": p})
	}
	or := func(a, b string) string {
		if a != "" {
			return a
		}
		return b
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/ca/collections/weather-alerts/items"):
		light := r.URL.Query().Get("skipGeometry") == "true"
		for _, a := range s.canada {
			p := map[string]any{"status_en": or(a.Status, "issued"), "publication_datetime": at(a.Sent)}
			if light {
				add(a.ID, nil, p)
				continue
			}
			var colour any
			if a.Colour != "" {
				colour = a.Colour
			}
			for k, v := range map[string]any{"alert_code": "X", "alert_type": or(a.Kind, "warning"), "alert_name_en": a.Name, "alert_name_fr": "fr " + a.Name, "alert_text_en": a.Text, "alert_text_fr": "fr " + a.Text,
				"feature_name_en": "Area of " + a.ID, "feature_name_fr": "Zone " + a.ID, "risk_colour_en": colour, "risk_colour_fr": colour, "province": a.Region,
				"validity_datetime": at(a.Begins), "event_end_datetime": at(a.Ends), "expiration_datetime": at(a.Ends)} {
				p[k] = v
			}
			add(a.ID, box(a.Area), p)
		}
	case r.URL.Path == "/us/alerts/active":
		want := r.URL.Query().Get("area")
		for _, a := range s.us {
			if want != "" && !strings.Contains(","+want+",", ","+a.Region+",") {
				continue
			}
			zones := []string{}
			for _, z := range a.Zones {
				zones = append(zones, "https://api.weather.gov/zones/"+z)
			}
			vtec := []string{}
			if a.VTEC != "" {
				vtec = append(vtec, a.VTEC)
			}
			add("https://api.weather.gov/alerts/"+a.ID, box(a.Area), map[string]any{"areaDesc": "Area of " + a.ID, "geocode": map[string]any{"UGC": []string{a.Region + "Z001"}}, "affectedZones": zones,
				"sent": at(a.Sent), "effective": at(a.Sent), "onset": at(a.Begins), "expires": at(a.Ends), "ends": at(a.Ends), "status": or(a.Status, "Actual"), "messageType": "Alert", "severity": a.Severity,
				"certainty": "Likely", "event": a.Name, "senderName": "NWS Test", "headline": a.Name + " issued", "description": a.Text, "instruction": "Stay home.", "parameters": map[string]any{"VTEC": vtec}})
		}
	case strings.HasPrefix(r.URL.Path, "/us/zones/"):
		b, ok := s.zones[strings.TrimPrefix(r.URL.Path, "/us/zones/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "Feature", "geometry": box(b)})
		return
	default:
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "FeatureCollection", "numberMatched": len(features), "features": features})
}
