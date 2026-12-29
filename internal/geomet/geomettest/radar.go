package geomettest

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/geomet"
)

// Echo is what the radar has at a place: what falls and how much of it, in
// mm/h, or cm/h of snow. Unseen says that no radar sees it.
type Echo struct {
	Fall   geomet.Fall
	Rate   float64
	Unseen bool
}

const ahead = 72 * time.Minute

// radar answers about the radar layers. It reports whether it did.
func (s *Service) radar(w http.ResponseWriter, q url.Values) bool {
	name := q.Get("LAYER") + q.Get("LAYERS")
	if s.Echo == nil || !strings.HasPrefix(strings.ToLower(name), "radar_") {
		return false
	}
	newest := s.Radar().UTC()
	if name == "Radar_1km_SfcPrecipType" {
		newest = newest.Add(-s.TypeLate)
	}
	oldest := newest.Add(-3 * time.Hour)
	projected := strings.HasSuffix(name, "-Extrapolation")
	stamp := func(t time.Time) string { return t.Format(time.RFC3339) }
	if q.Get("REQUEST") == "GetCapabilities" {
		_, _ = fmt.Fprint(w, `<?xml version="1.0"?><WMS_Capabilities><Layer>`)
		if projected {
			_, _ = fmt.Fprintf(w, `<Dimension name="time" default="%s">%s/%s/PT6M</Dimension><Dimension name="reference_time" default="%s">%s/%s/PT6M</Dimension>`,
				stamp(newest), stamp(newest), stamp(newest.Add(ahead)), stamp(newest), stamp(oldest), stamp(newest))
		} else {
			_, _ = fmt.Fprintf(w, `<Dimension name="time" default="%s">%s/%s/PT6M</Dimension>`, stamp(newest), stamp(oldest), stamp(newest))
		}
		_, _ = fmt.Fprint(w, `</Layer></WMS_Capabilities>`)
		return true
	}
	at, err := time.Parse(time.RFC3339, q.Get("TIME"))
	run, _ := time.Parse(time.RFC3339, q.Get("DIM_REFERENCE_TIME"))
	wide, _ := strconv.Atoi(q.Get("WIDTH"))
	high, _ := strconv.Atoi(q.Get("HEIGHT"))
	var a, b, c, d float64
	n, _ := fmt.Sscanf(q.Get("BBOX"), "%f,%f,%f,%f", &a, &b, &c, &d)
	if err != nil || n != 4 || wide < 1 || high < 1 || wide*high > 4e6 || !projected && (at.Before(oldest) || at.After(newest)) || projected && (!run.Equal(newest) || at.After(newest.Add(ahead))) {
		w.Header().Set("Content-Type", "text/xml")
		_, _ = fmt.Fprint(w, `<ogc:ServiceException code="NoMatch"/>`)
		return true
	}
	place := func(x, y float64) (lat, lon float64) { return c - y*(c-a), b + x*(d-b) } // EPSG:4326
	if q.Get("CRS") == "EPSG:3857" {
		place = func(x, y float64) (lat, lon float64) {
			const r = 6378137
			return (2*math.Atan(math.Exp((d-y*(d-b))/r)) - math.Pi/2) * 180 / math.Pi, (a + x*(c-a)) / r * 180 / math.Pi
		}
	}
	im := image.NewNRGBA(image.Rect(0, 0, wide, high))
	for y := range high {
		for x := range wide {
			lat, lon := place((float64(x)+0.5)/float64(wide), (float64(y)+0.5)/float64(high))
			if e := s.Echo(lat, lon, at); e.Unseen {
				if strings.HasPrefix(name, "RADAR_COVERAGE") {
					im.SetNRGBA(x, y, color.NRGBA{120, 120, 120, 255})
				}
			} else if s := shade(name, e); s != nil {
				im.SetNRGBA(x, y, *s)
			}
		}
	}
	w.Header().Set("Content-Type", "image/png")
	_ = png.Encode(w, im)
	return true
}

func shade(layer string, e Echo) *color.NRGBA {
	var scale []geomet.Step
	want := e.Rate
	switch {
	case strings.HasPrefix(layer, "RADAR_COVERAGE"):
		return nil
	case layer == "Radar_1km_SfcPrecipType":
		scale, want = geomet.Scales[geomet.Kind], float64(e.Fall)
	case strings.Contains(layer, "Snow") || strings.Contains(layer, "RSNO"):
		scale = geomet.Scales[geomet.Snow]
	default:
		scale = geomet.Scales[geomet.Rain]
	}
	if e.Fall == geomet.NoFall {
		return nil
	}
	var out *color.NRGBA
	for i := range scale {
		if scale[i].From <= want {
			if layer == "Radar_1km_SfcPrecipType" && scale[i].From != want {
				continue
			}
			out = &scale[i].Color
		}
	}
	return out
}
