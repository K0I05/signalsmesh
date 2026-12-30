package geomet

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

// The global model of Environment Canada, GDPS: a grid of 15 km over the
// whole world, for 10 days, twice a day. It is for things that take days,
// like the water in the soil, not for a single night.

const (
	globalStep  = 0.15 // degrees
	globalHours = 8 * 24
	globalSoon  = 3 // hours between temperatures
	globalSlow  = 6 // and between the rest
)

// globalLayers are what is asked for. The first one is so more often.
var globalLayers = []string{
	"AirTemp_2m",
	"DewPoint_2m",
	"WindSpeed_10m",
	"TotalCloudCover",
	"DownwardShortwaveRadiationFlux-Accum", // J/m2, adds up
	"Precip-Accum",                         // mm, adds up
}

func globalLayer(name string) string { return "GDPS_15km_" + name }

// LatestGlobal returns when the newest run began.
func (c *Client) LatestGlobal(ctx context.Context) (time.Time, error) {
	return c.latest(ctx, globalLayer(globalLayers[0]))
}

// GlobalRequests is how many requests FetchGlobal makes.
func GlobalRequests() int {
	return globalHours/globalSoon + (len(globalLayers)-1)*globalHours/globalSlow
}

// FetchGlobal returns the weather of the 8 days of a run at some points close
// to each other, every three hours.
func (c *Client) FetchGlobal(ctx context.Context, points []Point, run time.Time) ([][]roadcast.Weather, error) {
	if len(points) == 0 {
		return nil, errors.New("no place to ask for")
	}
	b := around(points)
	b = box{b.west - globalStep, b.south - globalStep, b.east + globalStep, b.north + globalStep}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	values := make([][][]float64, len(globalLayers)) // by layer, step and point
	free := make(chan struct{}, atOnce)
	var wg sync.WaitGroup
	for i, name := range globalLayers {
		step := globalSlow
		if i == 0 {
			step = globalSoon
		}
		values[i] = make([][]float64, globalHours/step+1)
		for j := 1; j < len(values[i]); j++ {
			free <- struct{}{}
			if ctx.Err() != nil {
				<-free
				break
			}
			wg.Go(func() {
				defer func() { <-free }()
				g, err := c.grid(ctx, globalLayer(name), b, globalStep, globalStep, run, run.Add(time.Duration(j*step)*time.Hour))
				if err != nil {
					cancel(err)
					return
				}
				at := make([]float64, len(points))
				for k, p := range points {
					at[k] = g.at(p)
				}
				values[i][j] = at
			})
		}
	}
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	out := make([][]roadcast.Weather, len(points))
	for k := range points {
		w, err := globalWeather(run, func(layer, step int) float64 { return values[layer][step][k] })
		if err != nil {
			return nil, err
		}
		out[k] = w
	}
	return out, nil
}

func globalWeather(run time.Time, value func(layer, step int) float64) ([]roadcast.Weather, error) {
	const air, dew, wind, cloud, sun, rain = 0, 1, 2, 3, 4, 5
	const more = globalSlow / globalSoon
	for i := range globalLayers {
		steps := globalHours / globalSlow
		if i == 0 {
			steps = globalHours / globalSoon
		}
		for j := 1; j <= steps; j++ {
			if v := value(i, j); math.IsNaN(v) || math.Abs(v) > 1e9 || i < 2 && math.Abs(v) > 100 {
				return nil, fmt.Errorf("the forecast service sent no usable %s", globalLayers[i])
			}
		}
	}
	// rate is what came per second in one of the longer steps.
	rate := func(layer, step int) float64 {
		before := 0.0
		if step > 1 {
			before = value(layer, step-1)
		}
		return max(0, value(layer, step)-before) / (globalSlow * 3600)
	}
	var out []roadcast.Weather
	for j := 1; j <= globalHours/globalSoon; j++ {
		slow := (j + more - 1) / more // the longer step that ends with this hour or after it
		at := func(layer int) float64 {
			v := value(layer, slow)
			if j%more != 0 && slow > 1 { // half way
				v = (v + value(layer, slow-1)) / 2
			}
			return v
		}
		heat := rate(sun, slow)
		w := roadcast.Weather{Time: run.Add(time.Duration(j*globalSoon) * time.Hour), Air: value(air, j), Wind: max(at(wind), 0),
			Cloud: min(max(at(cloud)/100, 0), 1), Precip: rate(rain, slow) * 3600, Solar: &heat}
		w.Dew = min(at(dew), w.Air)
		if w.Precip < 0.005 {
			w.Precip = 0
		}
		out = append(out, w)
	}
	return out, nil
}
