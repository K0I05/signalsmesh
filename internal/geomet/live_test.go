package geomet

import (
	"net/http"
	"os"
	"testing"
	"time"
)

// TestLive asks the real service, only when told to:
//
//	GEOMET_LIVE=1 go test ./internal/geomet -run Live -v
func TestLive(t *testing.T) {
	if os.Getenv("GEOMET_LIVE") == "" {
		t.Skip("GEOMET_LIVE is not set")
	}
	c := &Client{HTTP: &http.Client{Timeout: 30 * time.Second}}
	run, err := c.Latest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p, name := Snap(44.65, -63.57)
	began := time.Now()
	w, err := c.Fetch(t.Context(), []Point{p}, run, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s, run %s, %d requests in %s", name, run, Requests(run, time.Now()), time.Since(began))
	for _, x := range w[0] {
		s := -1.0
		if x.Snow != nil {
			s = *x.Snow
		}
		t.Logf("%s air %.1f dew %.1f wind %.1f cloud %.2f precip %.2f snow %.2f sun %.0f sky %.0f", x.Time.Format("02 15:04"), x.Air, x.Dew, x.Wind, x.Cloud, x.Precip, s, *x.Solar, *x.Longwave)
	}
	far, _ := Snap(-33, 151)
	_, err = c.Fetch(t.Context(), []Point{far}, run, time.Now())
	t.Logf("far away: %v", err)
}
