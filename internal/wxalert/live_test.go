package wxalert

import (
	"net/http"
	"os"
	"testing"
	"time"
)

// TestLive asks the real services, only when told to:
//
//	WXALERT_LIVE=1 go test ./internal/wxalert -run Live -v
func TestLive(t *testing.T) {
	if os.Getenv("WXALERT_LIVE") == "" {
		t.Skip("WXALERT_LIVE is not set")
	}
	c := &Client{HTTP: &http.Client{Timeout: 30 * time.Second}}
	for _, s := range Sources {
		began := time.Now()
		list, mark, _, err := c.Read(t.Context(), s.ID, nil, "")
		if err != nil {
			t.Fatal(s.ID, err)
		}
		levels, hazards, other := map[int]int{}, map[string]int{}, map[string]bool{}
		zone := ""
		for _, a := range list {
			levels[a.Level]++
			hazards[a.Hazard]++
			if a.Hazard == "other" {
				other[a.In("en").Name] = true
			}
			if len(a.Shape) == 0 && len(a.Zones) == 0 {
				t.Error("no area", a.ID)
			}
			if len(a.Zones) > 0 {
				zone = a.Zones[0]
			}
			if a.In("en").Text == "" || a.In("en").Issuer == "" || a.Sent.IsZero() {
				t.Errorf("%+v", a)
			}
		}
		t.Logf("%s: %d alerts in %s, levels %v, hazards %v, other %v", s.ID, len(list), time.Since(began).Round(time.Millisecond), levels, hazards, other)
		if _, _, changed, err := c.Read(t.Context(), s.ID, nil, mark); err != nil {
			t.Error(err)
		} else {
			t.Log("changed meanwhile:", changed)
		}
		if zone != "" {
			z, err := c.Zone(t.Context(), zone)
			t.Log(zone, len(z), z.Box(), err)
		}
	}
}
