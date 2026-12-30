// Package geomettest stands in for the GeoMet service in tests.
package geomettest

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

// Service answers with the weather that At gives, which is per hour for what
// falls. Set Solar and Longwave.
type Service struct {
	Run      func() time.Time
	At       func(lat, lon float64, t time.Time) roadcast.Weather
	Requests atomic.Int64
	Down     atomic.Bool
	// Echo is what the radar sees and has for the time ahead; nil is no
	// radar. Radar is when its newest picture was made.
	Echo  func(lat, lon float64, t time.Time) Echo
	Radar func() time.Time
	// TypeLate is how much older the newest picture is that tells rain from
	// snow.
	TypeLate time.Duration
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Requests.Add(1)
	if s.Down.Load() {
		http.Error(w, "down", http.StatusNotFound)
		return
	}
	q := r.URL.Query()
	if s.radar(w, q) {
		return
	}
	run := s.Run().UTC()
	if q.Get("REQUEST") == "GetCapabilities" {
		_, _ = fmt.Fprintf(w, `<?xml version="1.0"?><WMS_Capabilities><Layer><Name>%s</Name><Dimension name="time" default="x">x</Dimension><Dimension name="reference_time" units="ISO8601" default="%s">x</Dimension></Layer></WMS_Capabilities>`,
			q.Get("LAYER"), run.Format(time.RFC3339))
		return
	}
	var west, east, south, north float64
	sub := q["SUBSET"]
	at, err := time.Parse(time.RFC3339, q.Get("TIME"))
	ref, err2 := time.Parse(time.RFC3339, q.Get("DIM_REFERENCE_TIME"))
	name, global := strings.CutPrefix(q.Get("COVERAGEID"), "GDPS_15km_")
	name = strings.TrimPrefix(name, "HRDPS.CONTINENTAL_")
	longest := 48 * time.Hour
	dx, dy := 0.03, 0.0225
	if global {
		longest, dx, dy = 240*time.Hour, 0.15, 0.15
	}
	if len(sub) != 2 || err != nil || err2 != nil || !ref.Equal(run) || !at.After(run) || at.Sub(run) > longest {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	_, _ = fmt.Sscanf(sub[0], "x(%f,%f)", &west, &east)
	_, _ = fmt.Sscanf(sub[1], "y(%f,%f)", &south, &north)
	if south < 20 && !global {
		w.Header().Set("Content-Type", "text/xml")
		_, _ = fmt.Fprint(w, `<ows:Exception exceptionCode="ExtentError"/>`)
		return
	}
	nx, ny := int(math.Round((east-west)/dx)), int(math.Round((north-south)/dy))
	var values []float32
	for y := range ny {
		for x := range nx {
			values = append(values, float32(s.value(name, north-(float64(y)+0.5)*dy, west+(float64(x)+0.5)*dx, run, at)))
		}
	}
	w.Header().Set("Content-Type", "image/tiff")
	_, _ = w.Write(TIFF(nx, ny, west, north, dx, dy, values))
}

func (s *Service) value(name string, lat, lon float64, run, at time.Time) float64 {
	now := s.At(lat, lon, at)
	switch name {
	case "TT", "AirTemp_2m":
		return now.Air
	case "TD", "DewPoint_2m":
		return now.Dew
	case "WSPD", "WindSpeed_10m":
		return now.Wind
	case "NT", "TotalCloudCover":
		return now.Cloud * 100
	}
	sum := 0.0
	for t := run.Add(30 * time.Minute); t.Before(at); t = t.Add(time.Hour) {
		w := s.At(lat, lon, t)
		switch name {
		case "N4", "DownwardShortwaveRadiationFlux-Accum":
			sum += *w.Solar * 3600
		case "AD":
			sum += *w.Longwave * 3600
		case "PR", "Precip-Accum":
			sum += w.Precip
		case "SN":
			if w.Snow != nil {
				sum += w.Precip * *w.Snow
			}
		}
	}
	return sum
}

// TIFF makes a map like those of the service.
func TIFF(w, h int, west, north, dx, dy float64, values []float32) []byte {
	le := binary.LittleEndian
	type entry struct {
		tag, kind uint16
		count     uint32
		value     uint32
	}
	const head = 8
	entries := []entry{{256, 3, 1, uint32(w)}, {257, 3, 1, uint32(h)}, {258, 3, 1, 32}, {259, 3, 1, 1}, {273, 4, 1, 0}, {277, 3, 1, 1},
		{279, 4, 1, uint32(4 * len(values))}, {339, 3, 1, 3}, {33550, 12, 3, 0}, {33922, 12, 6, 0}}
	after := uint32(head + 2 + 12*len(entries) + 4)
	entries[8].value, entries[9].value, entries[4].value = after, after+24, after+72
	var b bytes.Buffer
	put := func(v any) { _ = binary.Write(&b, le, v) }
	b.WriteString("II*\x00")
	put(uint32(head))
	put(uint16(len(entries)))
	for _, e := range entries {
		put(e)
	}
	put(uint32(0))
	put([]float64{dx, dy, 0, 0, 0, 0, west, north, 0})
	put(values)
	return b.Bytes()
}
