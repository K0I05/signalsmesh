package packs

import (
	"encoding/json"
	"testing"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/K0I05/signalsmesh/internal/quality"
)

// roadChecks returns the quality checks of the road weather pack.
func roadChecks(t *testing.T) *quality.Spec {
	t.Helper()
	b, err := Bundle("road-weather")
	if err != nil {
		t.Fatal(err)
	}
	var x struct {
		Calculations []struct {
			Spec struct {
				Quality json.RawMessage `json:"quality"`
			} `json:"spec"`
		} `json:"calculations"`
	}
	if err := yaml.Unmarshal(b, &x); err != nil {
		t.Fatal(err)
	}
	s, err := quality.Decode(x.Calculations[0].Spec.Quality)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRoadWeatherChecks(t *testing.T) {
	p := &quality.Profile{Spec: roadChecks(t)}
	at := time.Date(2026, 1, 10, 6, 0, 0, 0, time.UTC)
	last := map[string]quality.Last{}
	good := map[string]any{"temperature": -4.0, "dewpoint": -5.5, "humidity": 89.0, "wind_speed": 4.0, "wind_avg_speed": 4.2, "wind_gust": 7.1,
		"wind_direction": 270.0, "pressure": 1009.0, "visibility": 12000.0, "precipitation_rate": 0.0,
		"pavement1.surface_temperature": -2.0, "pavement1.condition": "dry", "pavement1.sensor": "ok",
		"pavement2.surface_temperature": -2.4, "pavement2.condition": "dry", "pavement2.sensor": "ok",
		"road_surface_min": -2.4, "road_icy": false}
	for stream, r := range p.Check(at, at, good, last) {
		if r.Mark != quality.Good {
			t.Errorf("%s: %v %v in an ordinary report", stream, r.Mark, r.Checks)
		}
	}
	good["pavement2.sensor"], good["temperature"] = "cut cable", 727.9
	at = at.Add(5 * time.Minute)
	r := p.Check(at, at, good, last)
	for stream, want := range map[string]quality.Mark{"temperature": quality.Bad, "dewpoint": quality.Good, "pavement1.surface_temperature": quality.Good,
		"pavement2.surface_temperature": quality.Bad, "pavement2.condition": quality.Bad, "road_icy": quality.Suspect, "road_surface_min": quality.Suspect} {
		if r[stream].Mark != want {
			t.Errorf("%s: %v %v, want %v", stream, r[stream].Mark, r[stream].Checks, want)
		}
	}
}
