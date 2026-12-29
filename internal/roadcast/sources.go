package roadcast

import (
	"math"
	"slices"
	"time"
)

// Where the weather of a forecast comes from.
const (
	Public  = "public"  // Environment Canada
	NWS     = "nws"     // the National Weather Service of the United States
	Airport = "airport" // that of an airport near by, on top of one of the above
	Own     = "own"     // sent by someone for this station
	Station = "station" // what the station measured alone
	// Between is not used at the station itself: it is what the stations
	// around say, as for a stretch of road without a station.
	Between = "between"
)

// Sources are those that Setup.Weather can name. When there is nothing to
// choose by, the first that has a forecast is taken.
var Sources = []string{Public, NWS, Own, Airport, Station}

// Overlay puts what an airport expects, which is wind, clouds and
// precipitation, on top of a full forecast.
func Overlay(base, airport []Weather) []Weather {
	out := slices.Clone(base)
	for i, w := range out {
		j, _ := slices.BinarySearchFunc(airport, w.Time, func(a Weather, t time.Time) int { return a.Time.Compare(t) })
		if j == len(airport) || airport[j].Time.Sub(w.Time) >= time.Hour {
			continue // before it begins, or after it ends
		}
		if airport[j].Time.After(w.Time) {
			if j == 0 {
				continue
			}
			j--
		}
		a := airport[j]
		out[i].Wind = a.Wind
		if math.Abs(a.Cloud-w.Cloud) > 0.25 { // what comes from the sky changes too
			out[i].Cloud, out[i].Solar, out[i].Longwave = a.Cloud, nil, nil
		}
		// Airports say what falls, and only roughly how much.
		out[i].Snow = a.Snow
		if a.Precip == 0 || w.Precip == 0 {
			out[i].Precip = a.Precip
		}
	}
	return out
}

// Day is how the forecasts of a source did on one day.
type Day struct {
	Source string
	Day    time.Time
	N      int
	Off    float64 // sum of how far off, °C
}

const (
	bestDays   = 5    // days that two sources must have in common
	bestHours  = 12   // comparisons in each of them
	bestMargin = 0.95 // how much smaller the error must be, so that it does not go back and forth
)

// Best returns which of some sources did best, looking only at days that both
// have. now is the one in use; it stays unless another is clearly better.
func Best(now string, have []string, days []Day) string {
	if len(have) == 0 {
		return ""
	}
	if !slices.Contains(have, now) {
		now = have[0]
		for _, s := range Sources {
			if slices.Contains(have, s) {
				now = s
				break
			}
		}
	}
	by := map[string]map[time.Time]Day{}
	for _, d := range days {
		if d.N < bestHours {
			continue
		}
		if by[d.Source] == nil {
			by[d.Source] = map[time.Time]Day{}
		}
		by[d.Source][d.Day] = d
	}
	best, share := now, bestMargin
	for _, s := range have {
		if s == now {
			continue
		}
		var mine, its Day
		common := 0
		for day, d := range by[s] {
			if n, ok := by[now][day]; ok {
				common++
				its.N, its.Off = its.N+d.N, its.Off+d.Off
				mine.N, mine.Off = mine.N+n.N, mine.Off+n.Off
			}
		}
		if common < bestDays || mine.Off == 0 {
			continue
		}
		if r := (its.Off / float64(its.N)) / (mine.Off / float64(mine.N)); r < share {
			best, share = s, r
		}
	}
	return best
}
