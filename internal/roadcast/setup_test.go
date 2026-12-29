package roadcast

import (
	"slices"
	"testing"
)

func TestSetup(t *testing.T) {
	for _, bad := range []string{`[]`, `{"enabled": true, "weather": "mine"}`, `{"sensor": 100}`, `{"surface": "sand"}`, `{"skyView": 2}`, `{"traffic": -1}`,
		`{"streams": {"rode": "x"}}`, `{"streams": {"road": " "}}`, `{"belowDepth": 40}`, `{"on": true}`} {
		if _, err := ParseSetup([]byte(bad)); err == nil {
			t.Error(bad)
		}
	}
	s, err := ParseSetup([]byte(`{"enabled": true, "sensor": 2, "streams": {"grip": "marwis.friction"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if r := s.Reads(); !slices.Contains(r, "pavement2.surface_temperature") || !slices.Contains(r, "marwis.friction") || slices.Contains(r, "pavement2.friction") {
		t.Fatal(r)
	}
	nums := map[string]float64{"pavement2.surface_temperature": -1.5, "marwis.friction": 45, "temperature": 1, "humidity": 80, "cloud_cover": 4, "wind_speed": 3, "pavement2.freeze_point": 999}
	words := map[string]string{"pavement2.condition": "ice_warning", "precipitation_type": "snow_slight"}
	r := s.Reading(func(k string) *float64 {
		if v, ok := nums[k]; ok {
			return &v
		}
		return nil
	}, func(k string) string { return words[k] })
	if *r.Road != -1.5 || *r.Grip != 0.45 || *r.Dew > -1.9 || *r.Dew < -2.2 || *r.Cloud != 0.5 || *r.Wind != 3 || r.FreezesAt != nil || r.Condition != Ice || !*r.Snowing {
		t.Fatalf("%+v", r)
	}
}
