package ntcip_test

import (
	"math"
	"testing"

	"github.com/K0I05/its-simulators/sim/esssim"
	"github.com/K0I05/signalsmesh/internal/ntcip"
)

func TestReadWind(t *testing.T) {
	eachStation(t, func(t *testing.T, cfg esssim.Config) {
		s, c := simStation(t, cfg)
		stationDo(t, s, esssim.Action{Do: "set", Text: "windSpeed", Value: 12}, esssim.Action{Do: "skip", Value: 11})
		w, err := c.ReadWind()
		if err != nil {
			t.Fatal(err)
		}
		if w.Gust == nil || w.Average == nil || w.GustDirection == nil {
			t.Fatalf("missing: %+v", w)
		}
		// The same as the full reading, but in the station's units.
		if all := readStation(t, c); math.Abs(all["wind_gust"].(float64)*10-float64(*w.Gust)) > 30 || *w.Gust < *w.Average {
			t.Errorf("gust %d, average %d, all %v", *w.Gust, *w.Average, all["wind_gust"])
		}
		stationDo(t, s, esssim.Action{Do: "sensor", Text: "wind"})
		if w, err = c.ReadWind(); err != nil || w.Gust == nil || *w.Gust != ntcip.NoWind || *w.GustDirection != ntcip.NoHeading {
			t.Errorf("a failed sensor: %+v, %v", w, err)
		}
		stationDo(t, s, esssim.Action{Do: "communications"})
		if _, err = c.ReadWind(); err == nil {
			t.Error("no error without an answer")
		}
	})
}
