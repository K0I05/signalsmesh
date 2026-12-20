package ingest

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	now := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	s, err := Parse([]byte(`{"temperature": 21.5, "door": true, "mode": "eco"}`), now)
	if err != nil || s.TS != now || s.Values["temperature"] != 21.5 || s.Values["door"] != true || s.Values["mode"] != "eco" {
		t.Fatalf("flat: %+v %v", s, err)
	}
	s, err = Parse([]byte(`{"ts": 1798772645000, "values": {"kwh": 12}}`), now)
	if err != nil || s.TS.UnixMilli() != 1798772645000 || s.Values["kwh"] != 12.0 {
		t.Fatalf("envelope ms: %+v %v", s, err)
	}
	s, err = Parse([]byte(`{"ts": "2027-01-01T00:00:00Z", "values": {"kwh": 1}}`), now)
	if err != nil || s.TS.Year() != 2027 {
		t.Fatalf("envelope rfc3339: %+v %v", s, err)
	}
	for _, bad := range []string{`[]`, `{}`, `{"bad name": 1}`, `{"ts": "yesterday", "values": {"a": 1}}`, `not json`} {
		if _, err := Parse([]byte(bad), now); err == nil {
			t.Errorf("expected error for %s", bad)
		}
	}
}
