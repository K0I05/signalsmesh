package farm

import (
	"errors"
	"math"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/roadcast"
)

// CropWater is how a crop uses water, after FAO Irrigation and Drainage
// Paper 56.
type CropWater struct {
	Kc    [3]float64 `json:"kc"`    // use against a lawn: when young, in full growth and at the end (table 12)
	Root  float64    `json:"root"`  // depth of the roots that take up water, m (table 22, its careful end)
	Share float64    `json:"share"` // of the water in the soil that may be used before the crop suffers (table 22)
	Days  [4]int     `json:"days"`  // length of the four stages (table 11)
	Lives bool       `json:"lives"` // from year to year, so that its roots are there from the start
	Own   bool       `json:"own"`   // the paper has no days for it here: these are our own start
}

// Soil is one of the soils of table 19 of that paper, with the middle of what
// it says.
type Soil struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Holds float64 `json:"holds"` // water that plants can get at, mm per m of depth
	Full  float64 `json:"full"`  // what it holds when it stops draining, % of volume
}

// Soils go from coarse to fine.
var Soils = []Soil{
	{"sand", "Sand", 80, 12}, {"loamy-sand", "Loamy sand", 90, 15}, {"sandy-loam", "Sandy loam", 130, 23}, {"loam", "Loam", 155, 25},
	{"silt-loam", "Silt loam", 160, 29}, {"silt", "Silt", 180, 32}, {"silty-clay-loam", "Silty clay loam", 155, 33.5}, {"silty-clay", "Silty clay", 160, 36}, {"clay", "Clay", 160, 36},
}

// How a rain gauge counts.
const (
	RainAmount = "amount" // mm since the reading before
	RainTotal  = "total"  // a counter that goes up
	RainHour   = "hour"   // mm in the last hour
	RainRate   = "rate"   // mm/h
)

// RainKinds lists them.
var RainKinds = []string{RainAmount, RainTotal, RainHour, RainRate}

// MeterUnits are those of a water meter, in m3.
var MeterUnits = map[string]float64{"m3": 1, "L": 0.001, "gal": 0.003785411784}

const (
	shortRoot  = 0.2 // m, how deep the roots of a seedling go
	mostWater  = 24 * 60
	usualWater = 12 * 60
)

// Water is what the server needs to know to count the water in the soil of a
// field and to water it.
type Water struct {
	Enabled bool        `json:"enabled"`
	Start   string      `json:"start"`           // the day it was planted, or began to grow
	Full    string      `json:"full,omitempty"`  // the day from whose morning on it is counted, if not Start
	Short   float64     `json:"short,omitempty"` // how much was missing in the soil that morning, mm
	Soil    string      `json:"soil,omitempty"`
	Holds   *float64    `json:"holds,omitempty"` // own values instead of those of the soil
	FullAt  *float64    `json:"fullAt,omitempty"`
	Kc      *[3]float64 `json:"kc,omitempty"` // and of the crop
	Root    *float64    `json:"root,omitempty"`
	Share   *float64    `json:"share,omitempty"`
	Days    *[4]int     `json:"days,omitempty"`
	Height  float64     `json:"height,omitempty"` // above the sea, m
	WindAt  float64     `json:"windAt,omitempty"` // how high the station's wind is measured, m

	Rain     string `json:"rain,omitempty"` // the station's stream, if not one with a usual name
	RainKind string `json:"rainKind,omitempty"`
	Sun      string `json:"sun,omitempty"` // W/m2

	Probe       string `json:"probe,omitempty"` // a device in the soil
	ProbeStream string `json:"probeStream,omitempty"`

	Rate   float64 `json:"rate,omitempty"`   // what the sprinklers or drips give, mm/h
	Use    float64 `json:"use,omitempty"`    // the part of it that gets to the roots, %
	Most   float64 `json:"most,omitempty"`   // the longest that a valve may stay open, minutes
	Valve  string  `json:"valve,omitempty"`  // the device that opens
	Order  string  `json:"order,omitempty"`  // its command
	Param  string  `json:"param,omitempty"`  // and what it calls the time
	Unit   string  `json:"unit,omitempty"`   // s or min
	Pump   string  `json:"pump,omitempty"`   // fields with the same one are watered one after another
	Meter  string  `json:"meter,omitempty"`  // the device that counts the water
	Counts string  `json:"counts,omitempty"` // its stream
	In     string  `json:"in,omitempty"`     // m3, L or gal
}

// check fills in what is usual and says what is wrong.
func (w *Water) check(crop Crop, known bool) error {
	bad := func(msg string) error { return errors.New("water: " + msg) }
	within := func(v, low, high float64) bool { return v >= low && v <= high }
	if _, err := time.Parse(time.DateOnly, w.Start); err != nil && (w.Enabled || w.Start != "") {
		return bad("start is the day it was planted or began to grow, like 2026-05-14")
	}
	if w.Full != "" {
		if _, err := time.Parse(time.DateOnly, w.Full); err != nil {
			return bad("full is a day, like 2026-05-14")
		}
	}
	if w.Soil == "" {
		w.Soil = "loam"
	}
	if _, ok := soilOf(w.Soil); !ok {
		return bad("soil is not one that we know")
	}
	if w.Enabled && (!known || crop.Water == nil) && (w.Kc == nil || w.Root == nil || w.Share == nil || w.Days == nil) {
		return bad("for this crop, kc, root, share and days are needed")
	}
	if w.Kc != nil {
		for _, v := range w.Kc {
			if !within(v, 0.05, 1.5) {
				return bad("kc must be 0.05 to 1.5")
			}
		}
	}
	if w.Days != nil {
		sum := 0
		for _, v := range w.Days {
			if v < 0 || v > 366 {
				return bad("days must be 0 to 366")
			}
			sum += v
		}
		if sum < 10 || sum > 366 {
			return bad("days must add up to 10 to 366")
		}
	}
	if w.WindAt == 0 {
		w.WindAt = 2
	}
	if w.Order == "" {
		w.Order = "water"
	}
	if w.Param == "" {
		w.Param = "seconds"
	}
	if w.Unit == "" {
		w.Unit = "s"
	}
	if w.In == "" {
		w.In = "m3"
	}
	if w.Use == 0 {
		w.Use = 75
	}
	if w.Most == 0 {
		w.Most = usualWater
	}
	own := func(v *float64, low, high float64) bool { return v == nil || within(*v, low, high) }
	switch {
	case !own(w.Holds, 20, 400):
		return bad("holds must be 20 to 400 mm per m")
	case !own(w.FullAt, 5, 80):
		return bad("fullAt must be 5 to 80 %")
	case !own(w.Root, 0.1, 3):
		return bad("root must be 0.1 to 3 m")
	case !own(w.Share, 0.1, 0.8):
		return bad("share must be 0.1 to 0.8")
	case !within(w.Short, 0, 500):
		return bad("short must be 0 to 500 mm")
	case !within(w.Height, -450, 5000):
		return bad("height must be -450 to 5000 m")
	case !within(w.WindAt, 0.5, 100):
		return bad("windAt must be 0.5 to 100 m")
	case w.RainKind != "" && !slices.Contains(RainKinds, w.RainKind):
		return bad("rainKind is amount, total, hour or rate")
	case w.Rate != 0 && !within(w.Rate, 0.1, 100):
		return bad("rate must be 0.1 to 100 mm/h")
	case !within(w.Use, 20, 100):
		return bad("use must be 20 to 100 %")
	case !within(w.Most, 1, mostWater):
		return bad("most must be 1 to 1440 minutes")
	case w.Unit != "s" && w.Unit != "min":
		return bad("unit is s or min")
	case MeterUnits[w.In] == 0:
		return bad("in is m3, L or gal")
	case w.Valve != "" && w.Rate == 0:
		return bad("to open a valve, rate is needed: the mm/h that the field gets")
	case w.Meter != "" && w.Counts == "", w.Probe != "" && w.ProbeStream == "":
		return bad("the stream of the meter or of the probe is missing")
	}
	for _, s := range []string{w.Rain, w.Sun, w.Probe, w.ProbeStream, w.Valve, w.Order, w.Param, w.Pump, w.Meter, w.Counts} {
		if len(s) > 200 {
			return bad("a name is too long")
		}
	}
	return nil
}

func soilOf(id string) (Soil, bool) {
	for _, s := range Soils {
		if s.ID == id {
			return s, true
		}
	}
	return Soil{}, false
}

// Crop returns how the field's crop uses water, with the grower's own values.
func (w Water) Crop(crop string) CropWater {
	var out CropWater
	if c, ok := CropOf(crop); ok && c.Water != nil {
		out = *c.Water
	}
	if w.Kc != nil {
		out.Kc = *w.Kc
	}
	if w.Root != nil {
		out.Root = *w.Root
	}
	if w.Share != nil {
		out.Share = *w.Share
	}
	if w.Days != nil {
		out.Days = *w.Days
	}
	return out
}

// Ground returns what the soil holds, in mm per m, and in % when it is full.
func (w Water) Ground() (holds, full float64) {
	s, _ := soilOf(w.Soil)
	holds, full = s.Holds, s.Full
	if w.Holds != nil {
		holds = *w.Holds
	}
	if w.FullAt != nil {
		full = *w.FullAt
	}
	return holds, full
}

// First is the day that the count begins on.
func (w Water) First() string {
	if w.Full != "" {
		return w.Full
	}
	return w.Start
}

// at returns the crop coefficient and the depth of the roots so many days
// after the start, and whether the season is over.
func (c CropWater) at(day int) (kc, root float64, over bool) {
	young, dev, mid, late := c.Days[0], c.Days[1], c.Days[2], c.Days[3]
	switch {
	case day < young:
		kc = c.Kc[0]
	case day < young+dev:
		kc = c.Kc[0] + (c.Kc[1]-c.Kc[0])*float64(day-young)/float64(dev)
	case day < young+dev+mid:
		kc = c.Kc[1]
	case day < young+dev+mid+late:
		kc = c.Kc[1] + (c.Kc[2]-c.Kc[1])*float64(day-young-dev-mid)/float64(late)
	default:
		kc, over = c.Kc[2], true
	}
	root = c.Root
	if grown := young + dev; !c.Lives && day < grown {
		first := min(shortRoot, c.Root)
		root = first + (c.Root-first)*max(0, float64(day))/float64(grown)
	}
	return kc, root, over
}

// WaterDay is the water in the soil of a field on a day. What is short is
// what is missing until the soil is full.
type WaterDay struct {
	Day     string  `json:"day"`
	ETo     float64 `json:"eto"` // evaporation of a lawn, mm
	Kc      float64 `json:"kc"`
	Ks      float64 `json:"ks"`                // 1 while the crop has enough, less as it suffers
	Used    float64 `json:"used"`              // by the crop, mm
	Rain    float64 `json:"rain"`              // mm
	Water   float64 `json:"water"`             // given, mm
	Drained float64 `json:"drained"`           // that went below the roots, mm
	Short   float64 `json:"short"`             // at the end of the day, mm
	Limit   float64 `json:"limit"`             // from here on the crop suffers, mm
	Holds   float64 `json:"holds"`             // all that the roots can get at, mm
	Root    float64 `json:"root"`              // m
	From    string  `json:"from"`              // station, forecast, or guess
	Soil    float64 `json:"soil,omitempty"`    // short as the probe has it, mm
	Probe   bool    `json:"probe,omitempty"`   // whether there is one
	ByHand  bool    `json:"byHand,omitempty"`  // its rain was read by hand
	Over    bool    `json:"over,omitempty"`    // the season is over
	Ahead   bool    `json:"ahead,omitempty"`   // still to come
	NoGauge bool    `json:"noGauge,omitempty"` // its rain is that of a forecast
}

// Where the weather of a day is from.
const (
	FromStation, FromForecast, FromGuess = "station", "forecast", "guess"
)

// step goes on by one day: rain and water come first, and then the crop
// drinks. It returns what is short in the evening, how much the crop is held
// back, and what drained away. That is the soil water balance of FAO-56
// (equations 84 to 88), without water that runs off or comes up from below.
func step(short, rain, water, use, limit, holds float64) (end, ks, used, drained float64) {
	short -= rain + water
	drained = max(0, -short)
	short = min(max(0, short), holds)
	ks = 1
	if short > limit && holds > limit {
		ks = max(0, (holds-short)/(holds-limit))
	}
	used = use * ks
	return min(short+used, holds), ks, used, drained
}

// allowed is the share of the water that may be used, given how much the crop
// uses in a day (FAO-56, table 22).
func allowed(share, use float64) float64 {
	return min(0.8, max(0.1, share+0.04*(5-use)))
}

// firstOf returns the first that there is.
func firstOf(v ...*float64) *float64 {
	for _, x := range v {
		if x != nil {
			return x
		}
	}
	return nil
}

func merge(d Day, today string) (a Air, from string, gauge bool) {
	var seen, ahead Air
	if d.Seen != nil {
		seen = *d.Seen
	}
	if d.Ahead != nil {
		ahead = *d.Ahead
	}
	whole := d.Low != nil && d.High != nil && d.Hours >= enoughHours
	switch {
	case d.Day > today:
		return ahead, FromForecast, false
	case d.Day == today && !whole:
		// The day so far, and what is expected of it.
		a = ahead
		if a.Low != nil && d.Low != nil {
			low, high := min(*a.Low, *d.Low), max(*a.High, *d.High)
			a.Low, a.High = &low, &high
		}
		if seen.Rain != nil && (a.Rain == nil || *seen.Rain > *a.Rain) {
			a.Rain = seen.Rain
		}
		return a, FromForecast, seen.Rain != nil
	case whole:
		return Air{Low: d.Low, High: d.High, Dew: firstOf(seen.Dew, ahead.Dew), Wind: firstOf(seen.Wind, ahead.Wind), Sun: firstOf(seen.Sun, ahead.Sun), Rain: firstOf(seen.Rain, ahead.Rain)}, FromStation, seen.Rain != nil
	}
	a = ahead
	a.Rain = firstOf(seen.Rain, ahead.Rain)
	return a, FromForecast, seen.Rain != nil
}

// Count goes through the days of a field, the oldest first, and counts the
// water in its soil. It ends with the last day that there is a forecast for.
// Without rain, that of the days to come is left out. missing is how many
// days had no weather at all.
func (w Water) Count(days []Day, crop string, lat float64, today string, rain bool) (out []WaterDay, missing int) {
	c := w.Crop(crop)
	holds, full := w.Ground()
	start, err := time.Parse(time.DateOnly, w.Start)
	first, err2 := time.Parse(time.DateOnly, w.First())
	if err != nil || err2 != nil || w.First() > today {
		return nil, 0
	}
	by := map[string]Day{}
	for _, d := range days {
		by[d.Day] = d
	}
	short, last := w.Short, -1.0
	for t := first; ; t = t.AddDate(0, 0, 1) {
		name := t.Format(time.DateOnly)
		d, ok := by[name]
		d.Day = name
		a, from, gauge := merge(d, today)
		eto, known := Reference(a, lat, w.Height, t.YearDay())
		if !known {
			if name > today {
				return out, missing
			}
			if name < today {
				missing++
			}
			from = FromGuess
			if eto = last; last < 0 {
				eto = usualEvaporation(lat, t.YearDay())
			}
		} else {
			last = eto
		}
		kc, root, over := c.at(int(t.Sub(start).Hours()/24 + 0.5))
		x := WaterDay{Day: name, ETo: eto, Kc: kc, From: from, Root: root, Holds: holds * root, Over: over, Ahead: name > today, NoGauge: !gauge}
		use := kc * eto
		x.Limit = allowed(c.Share, use) * x.Holds
		if a.Rain != nil && (rain || name < today) {
			x.Rain = *a.Rain
		} else if !rain && name == today && d.Seen != nil && d.Seen.Rain != nil {
			x.Rain = *d.Seen.Rain
		}
		if ok && d.Hand != nil && name <= today {
			x.Rain, x.ByHand, x.NoGauge = *d.Hand, true, false
		}
		counts := x.Rain
		if counts < 0.2*eto {
			counts = 0 // it dries before it gets anywhere
		}
		if d.Water != nil && name <= today {
			x.Water = *d.Water
		}
		if d.Seen != nil && d.Seen.Soil != nil {
			x.Probe, x.Soil = true, w.shortOf(*d.Seen.Soil, full, root, x.Holds)
		}
		short, x.Ks, x.Used, x.Drained = step(short, counts, x.Water*w.Use/100, use, x.Limit, x.Holds)
		x.Short = short
		out = append(out, x)
	}
}

func (w Water) shortOf(percent, full, root, holds float64) float64 {
	return min(max(0, (full-percent)*10*root), holds)
}

// usualEvaporation stands in when nothing is known about the weather: a mild
// day at that time of the year.
func usualEvaporation(lat float64, day int) float64 {
	v, _ := Reference(Air{Low: new(8.0), High: new(20.0)}, lat, 0, day)
	return v
}

// How badly a field needs water.
const (
	Enough   = 0 // for as long as the forecast goes
	Soon     = 1 // on a day to come
	Tonight  = 2
	Overdue  = 3 // the crop suffers already
	NoSeason = -1
)

// NeedNames are for people and streams.
var NeedNames = map[int]string{NoSeason: "season over", Enough: "enough", Soon: "soon", Tonight: "tonight", Overdue: "overdue"}

// Advice says when to water and how much.
type Advice struct {
	Need    int     `json:"need"`
	On      string  `json:"on,omitempty"`      // the day in whose evening to water
	Net     float64 `json:"net,omitempty"`     // that has to get to the roots, mm
	Give    float64 `json:"give,omitempty"`    // and to be given for that, mm
	Minutes float64 `json:"minutes,omitempty"` // how long that takes
	Capped  bool    `json:"capped,omitempty"`  // it would take longer than a valve may be open
	Short   float64 `json:"short"`             // missing this evening, mm
	Limit   float64 `json:"limit"`             // that the crop stands
	Until   string  `json:"until,omitempty"`   // the last day of the forecast
	Next    float64 `json:"next,omitempty"`    // rain expected on the day after On, mm
	Rain    float64 `json:"rain,omitempty"`    // rain expected after today, mm
	Dry     string  `json:"dry,omitempty"`     // when water is needed if that does not come; empty if not until then
}

// due returns the first day in whose evening a field needs water, so that the
// crop has enough on the day after. It is -1 if there is none.
func due(list []WaterDay, today int) int {
	for i := today; i < len(list); i++ {
		if list[i].Over {
			return -1
		}
		if list[i].Short > list[i].Limit {
			return max(today, i-1)
		}
	}
	return -1
}

// Advise says when a field needs water, from its days, which end with those
// to come, and the same without the rain that is expected. It is nil without
// a day.
func (w Water) Advise(list, dry []WaterDay, today string) *Advice {
	now := slices.IndexFunc(list, func(d WaterDay) bool { return d.Day == today })
	if now < 0 {
		return nil
	}
	d := list[now]
	a := &Advice{Short: tenth(d.Short), Limit: tenth(d.Limit)}
	if d.Over {
		a.Need = NoSeason
		return a
	}
	for _, x := range list[now+1:] {
		a.Rain += x.Rain
		a.Until = x.Day
	}
	a.Rain = tenth(a.Rain)
	at := due(list, now)
	if i := due(dry, now); i >= 0 && i != at && a.Rain > 0 {
		a.Dry = dry[i].Day
	}
	if at < 0 {
		return a
	}
	x := list[at]
	a.On = x.Day
	switch {
	case at > now:
		a.Need = Soon
	case now > 0 && list[now-1].Short > list[now-1].Limit && d.Short > d.Limit:
		a.Need = Overdue
	default:
		a.Need = Tonight
	}
	net := x.Short
	if at+1 < len(list) {
		next := list[at+1]
		a.Next = tenth(next.Rain)
		net = max(x.Short-next.Rain, next.Short-next.Limit, 0) // leave room for the rain
	}
	a.Net = tenth(net)
	give := net / (w.Use / 100)
	if w.Rate > 0 {
		if longest := w.Rate * w.Most / 60; give > longest {
			give, a.Capped = longest, true
		}
		a.Minutes = math.Round(give / w.Rate * 60)
	}
	a.Give = tenth(give)
	return a
}

// AirOf adds up hours of a forecast to the weather of whole days in a time
// zone. Days that it does not cover from beginning to end are left out, but
// for the day of now: what is left of that is better than nothing.
func AirOf(hours []roadcast.Weather, zone *time.Location, lat float64, source string, now time.Time) (whole map[string]Air, rest *Air) {
	type sum struct {
		low, high, dew, wind, rain, sun, span, lit, cloud, day float64
	}
	by := map[string]*sum{}
	for i := 1; i < len(hours); i++ {
		a, b := hours[i-1], hours[i]
		// A step may go over midnight.
		for from := a.Time; from.Before(b.Time); {
			y, m, d := from.In(zone).Date()
			to := time.Date(y, m, d+1, 0, 0, 0, 0, zone)
			if to.After(b.Time) {
				to = b.Time
			}
			name := from.In(zone).Format(time.DateOnly)
			s := by[name]
			if s == nil {
				s = &sum{low: math.Inf(1), high: math.Inf(-1)}
				by[name] = s
			}
			whole := b.Time.Sub(a.Time).Hours()
			part := func(x, y float64, t time.Time) float64 { return x + (y-x)*t.Sub(a.Time).Hours()/whole }
			mean := func(x, y float64) float64 { return (part(x, y, from) + part(x, y, to)) / 2 }
			h := to.Sub(from).Hours()
			for _, v := range []float64{part(a.Air, b.Air, from), part(a.Air, b.Air, to)} {
				s.low, s.high = min(s.low, v), max(s.high, v)
			}
			s.dew += h * mean(a.Dew, b.Dew)
			s.wind += h * mean(a.Wind, b.Wind)
			s.rain += h * b.Precip
			s.span += h
			if a.Solar != nil && b.Solar != nil {
				s.sun += h * mean(*a.Solar, *b.Solar) * 0.0036
				s.lit += h
			}
			if mid := from.Add(to.Sub(from) / 2).In(zone).Hour(); mid >= 7 && mid < 19 {
				s.cloud += h * mean(a.Cloud, b.Cloud)
				s.day += h
			}
			from = to
		}
	}
	out := map[string]Air{}
	today := now.In(zone).Format(time.DateOnly)
	for name, s := range by {
		t, _ := time.ParseInLocation(time.DateOnly, name, zone)
		all := s.span >= t.AddDate(0, 0, 1).Sub(t).Hours()-0.01
		if !all && (name != today || s.span < t.AddDate(0, 0, 1).Sub(now).Hours()-1) {
			continue
		}
		dew, wind, rain := tenth(s.dew/s.span), AtTwo(s.wind/s.span, 10), tenth(s.rain)
		sun := s.sun
		if s.lit < s.span-0.01 {
			sun = (0.25 + 0.5*(1-s.cloud/max(s.day, 0.01))) * above(lat, t.YearDay()) // FAO-56, equation 35
		}
		low, high := tenth(s.low), tenth(s.high)
		wind, sun = tenth(wind), tenth(sun)
		a := Air{Low: &low, High: &high, Dew: &dew, Wind: &wind, Rain: &rain, Sun: &sun, Source: source}
		if all {
			out[name] = a
		} else {
			a.Sun = nil // most of it may have come already
			rest = &a
		}
	}
	return out, rest
}
