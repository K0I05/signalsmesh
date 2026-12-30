package main

import (
	"fmt"
	"hash/fnv"
	"math"
	"time"
)

// The waste bins along the harbour. The truck comes every fourth
// morning and empties all of them, whether they are full or not.
type townBin struct {
	name      string
	pace      float64 // % a day
	north, by float64 // where, from the middle of the town
}

var townBins = []townBin{
	{"Ferry terminal", 27, -0.0052, 0.0016}, {"Boardwalk north", 21, -0.0044, 0.0031}, {"Boardwalk south", 23.5, -0.0066, 0.0022},
	{"Playground", 15, -0.0021, 0.0047}, {"Bandstand", 9, -0.0036, 0.0058}, {"Fish market", 26, -0.0078, 0.0009},
	{"Library steps", 6, 0.0018, 0.0021}, {"Bus stop Mill Road", 11.5, 0.0041, 0.0038}, {"Bus stop Quay Street", 14, -0.0009, 0.0005},
	{"Dog park", 7.5, 0.0057, 0.0062}, {"Lookout", 4, 0.0036, 0.0085}, {"Lighthouse path", 5, -0.0012, 0.0093},
}

// binDay is which of four days the truck comes, counted from 1970.
const binDay = 2

type binsPlay struct{ zone *time.Location }

func binName(b townBin) string { return "Bin " + b.name }

func binThings() []townThing {
	out := []townThing{{name: "Waterfront", labels: map[string]string{"kind": "waste-area"}}}
	for _, b := range townBins {
		out = append(out, townDevice(binName(b), "waste-bin", "waste", "waterfront"))
	}
	return out
}

func binPast() []string {
	var out []string
	for _, b := range townBins {
		out = append(out, binName(b))
	}
	return out
}

// fill is how full a bin is. People throw things away by day, and more on
// some days than on others.
func (p *binsPlay) fill(b townBin, t time.Time) float64 {
	t = t.In(p.zone)
	came := time.Date(t.Year(), t.Month(), t.Day(), 6, 40, 0, 0, p.zone)
	for t.Before(came) || (came.Unix()/86400)%4 != binDay {
		came = time.Date(came.Year(), came.Month(), came.Day()-1, 6, 40, 0, 0, p.zone)
	}
	sum := 0.0
	for d := came; d.Before(t); {
		next := time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, p.zone)
		end := next
		if t.Before(end) {
			end = t
		}
		h := fnv.New32a()
		fmt.Fprint(h, b.name, d.Format(time.DateOnly))
		busy := func(at time.Time) float64 { // share of the day's waste, from 7 to 22
			x := min(1, max(0, (float64(at.Hour())+float64(at.Minute())/60-7)/15))
			return x * x * (3 - 2*x)
		}
		to := 1.0
		if end.Before(next) {
			to = busy(end)
		}
		sum += b.pace * (0.7 + 0.6*float64(h.Sum32()%100)/99) * (to - busy(d))
		d = next
	}
	return math.Round(min(100, 2+sum)*10) / 10
}

func (p *binsPlay) at(t time.Time) map[string]map[string]any {
	all := map[string]map[string]any{}
	for i, b := range townBins {
		all[binName(b)] = map[string]any{"fill": p.fill(b, t), "temperature": float64(4 + i%5), "battery": float64(98 - i)}
	}
	return all
}

func (p *binsPlay) setups(place map[string]any, tz string) map[string]map[string]any {
	area := map[string]any{"enabled": true, "bins": map[string]any{"waste": "waterfront"}, "stream": "fill", "tz": tz}
	all := map[string]map[string]any{"Waterfront": {"waste": area}}
	lat, ok1 := place["latitude"].(float64)
	lon, ok2 := place["longitude"].(float64)
	if ok1 && ok2 {
		area["start"] = []float64{lat + 0.0061, lon - 0.0032}
		for _, b := range townBins {
			all[binName(b)] = map[string]any{"latitude": lat + b.north, "longitude": lon + b.by}
		}
	}
	return all
}
