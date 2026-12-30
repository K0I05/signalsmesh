package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/nexrad"
)

// While the service does not answer, maps keep the pictures that are known.
func TestUSRadarBreaks(t *testing.T) {
	now := time.Date(2026, 12, 30, 1, 37, 0, 0, time.UTC)
	newest := now.Truncate(nexrad.Every)
	var down atomic.Bool
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		if down.Load() {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = fmt.Fprintf(w, `{"meta": {"valid": %q}}`, newest.Format(time.RFC3339))
	}))
	defer srv.Close()
	s := &Server{eng: &engine.Engine{Nexrad: nexrad.New(srv.URL)}, radar: newRadarMaps(), now: func() time.Time { return now }}
	frame := geomet.Frame{Time: newest}

	down.Store(true)
	if err := s.hasUSFrame(t.Context(), frame); err == nil || errors.Is(err, geomet.ErrNoFrame) {
		t.Error("nothing is known yet, but:", err)
	}
	down.Store(false)
	now = now.Add(radarFresh)
	if at, err := s.usRadar(t.Context()); err != nil || !at.Equal(newest) {
		t.Fatal(at, err)
	}
	down.Store(true)
	now = now.Add(10 * time.Minute)
	n := asked.Load()
	if err := s.hasUSFrame(t.Context(), frame); err != nil || asked.Load() != n {
		t.Error("a known picture should need no question:", err, asked.Load()-n)
	}
	if at, err := s.usRadar(t.Context()); err != nil || !at.Equal(newest) || asked.Load() == n {
		t.Error("should ask and keep what is known:", at, err)
	}
	now = now.Add(engine.RadarLost)
	if at, err := s.usRadar(t.Context()); err == nil {
		t.Error("too old, but it gives", at)
	}
}
