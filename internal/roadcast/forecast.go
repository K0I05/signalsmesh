package roadcast

import (
	"errors"
	"math"
	"slices"
	"time"
)

const (
	// Replay is how much of the past the road's temperatures are built up
	// from when nothing is known about them.
	Replay = 48 * time.Hour
	// Ahead is how far a forecast goes.
	Ahead = 24 * time.Hour
	// Coupling is the last part of the past, in which the model runs on its
	// own to see how much heat it misses.
	Coupling = 3 * time.Hour
	// fade is how quickly what was seen gives way to what is forecast.
	fade = 4 * time.Hour
	// stays is how much of the heat that the model missed lately it goes on
	// missing. Tuned, like the constants of the ground and of overcast skies,
	// with half a winter of readings of five stations in Iowa; see real_test.go.
	stays = 0.25
	// crewSpread is how much crews differ, as the spread of a logarithm.
	crewSpread = 1.2
	// Oldest is how old the last road temperature may be.
	Oldest = 90 * time.Minute
)

// Reading is what a station measured around one moment; nil is unknown.
type Reading struct {
	Time                                 time.Time
	Air, Dew, Wind, Cloud, Solar, Precip *float64
	Snowing                              *bool // what falls is snow
	Road                                 *float64
	Condition                            string // one of Conditions, or empty
	Depth                                *float64
	FreezesAt                            *float64
	Grip                                 *float64
	Below                                *float64 // temperature below the road
	BelowDepth                           float64  // m
}

// Input is what a forecast is made from.
type Input struct {
	Road     Road
	Now      time.Time
	Readings []Reading // oldest first
	Weather  []Weather // from Now on or before; nil works it out from the readings
	Before   *Memory   // of an earlier forecast
}

// Memory is the road as an earlier forecast left it, so that the next one
// need not read two days again.
type Memory struct {
	At    time.Time `json:"at"`
	State State     `json:"state"`
	Care  Care      `json:"care"`
}

// Hour is the road at one hour of a forecast.
type Hour struct {
	Time      time.Time  `json:"time"`
	Road      float64    `json:"road"`      // °C
	RoadRange [2]float64 `json:"roadRange"` // likely in here; for real roads it was 6 to 8 of 10 times
	Condition string     `json:"condition"`
	Grip      float64    `json:"grip"`
	GripRange [2]float64 `json:"gripRange"`
	Ice       float64    `json:"ice"` // how likely something frozen is on it, 0 to 1
	Water     float64    `json:"water"`
	Frozen    float64    `json:"frozen"` // mm of ice, snow and frost, as water
	Air       float64    `json:"air"`
	Dew       float64    `json:"dew"`
	Wind      float64    `json:"wind"`
	Cloud     float64    `json:"cloud"`
	Precip    float64    `json:"precip"`
	Snow      float64    `json:"snow"` // share of the precipitation
	Reason    string     `json:"reason,omitempty"`
	// Unsalted is what would lie on the road if nobody salted or ploughed it
	// from now on, where that is frozen and the forecast is not.
	Unsalted string `json:"unsalted,omitempty"`
}

// Forecast is the road from Now on.
type Forecast struct {
	Hours  []Hour // the first is Now
	Memory Memory
	Extra  float64 // W/m2 the model missed lately; large means that something is off
	// Measured says that the grip starts from a sensor's.
	Measured bool
}

// Reasons that no forecast can be made.
var (
	ErrNoRoad    = errors.New("the station has sent no road surface temperature lately")
	ErrNoAir     = errors.New("the station has sent no air temperature or humidity lately")
	ErrNoWeather = errors.New("the weather forecast does not reach far enough")
)

// Make forecasts the road for the next 24 hours.
func Make(in Input) (*Forecast, error) {
	now := in.Now
	past := slices.DeleteFunc(slices.Clone(in.Readings), func(r Reading) bool { return r.Time.After(now) })
	last := latest(past, now)
	if last.Road == nil {
		return nil, ErrNoRoad
	}
	if last.Air == nil || last.Dew == nil {
		return nil, ErrNoAir
	}
	care := Care{}
	if in.Before != nil {
		care = in.Before.Care
	}
	care = care.Learn(past)
	if in.Road.Crew == Learned {
		in.Road.Crew = care.Crew()
	}
	seen := newSeen(in.Road, past, now)
	ahead := in.Weather
	if ahead == nil {
		ahead = seen.guess()
	}
	if len(ahead) == 0 || ahead[0].Time.After(now.Add(time.Hour)) || ahead[len(ahead)-1].Time.Before(now.Add(Ahead)) {
		return nil, ErrNoWeather
	}

	// Build up the ground with the surface held at what was measured.
	begin := now.Add(-Replay)
	if len(past) > 0 && past[0].Time.After(begin) {
		begin = past[0].Time
	}
	couple := now.Add(-Coupling)
	var s *State
	if m := in.Before; m != nil && m.At.After(now.Add(-12*time.Hour)) && !m.At.After(couple) {
		x := m.State
		s, begin = &x, m.At
	} else {
		first := *last.Road
		if v := seen.road.at(begin); !math.IsNaN(v) {
			first = v
		}
		s = in.Road.Start(first, begin)
	}
	if begin.After(couple) {
		couple = begin
	}
	run := func(s *State, from, to time.Time, held bool, extra float64) {
		for t := from; t.Before(to); t = t.Add(stepTime) {
			var hold *float64
			if v := seen.road.at(t); held && !math.IsNaN(v) {
				hold = &v
			}
			in.Road.step(s, seen.weather(t), extra, hold)
		}
	}
	run(s, begin, couple, true, 0)
	seen.below(s, couple)
	memory := Memory{At: couple, State: *s, Care: care}

	// Then let it run freely, and find the heat that brings it to the
	// temperature that the road has now.
	extra, state := 0.0, *s
	if now.Sub(couple) >= time.Hour {
		end := func(q float64) (State, float64) {
			x := *s
			x.On = Surface{} // melting would hide what is missing
			run(&x, couple, now, false, q)
			return x, x.Temperature() - *last.Road
		}
		lo, hi := -200.0, 200.0
		for range 14 {
			extra = (lo + hi) / 2
			if _, off := end(extra); off > 0 {
				hi = extra
			} else {
				lo = extra
			}
		}
		state, _ = end(extra)
	}
	// What lies on the road comes from the run with the measured surface.
	run(s, couple, now, true, 0)
	state.On = s.On
	in.Road.correct(&state, last)
	seen.below(&state, now)
	state.Ground[0] = *last.Road

	f := &Forecast{Memory: memory, Extra: extra}
	mix := newMix(seen, ahead, now)
	mix.own = in.Weather == nil
	main := in.Road.ahead(state, mix, extra, member{})
	bare := main
	if in.Road.Crew > 0 {
		r := in.Road
		r.Crew = 0
		bare = r.ahead(state, mix, extra, member{})
	}
	var many [][]moment
	for _, m := range members {
		r := in.Road
		r.Crew *= m.crew()
		many = append(many, r.ahead(state, mix, extra, m))
	}
	bias := 1.0
	if last.Grip != nil {
		f.Measured = true
		bias = min(max(*last.Grip/main[0].on.Grip(main[0].road), 0.3), 3)
	}
	for i, m := range main {
		h := Hour{Time: now.Add(time.Duration(i) * time.Hour), Road: round(m.road, 10), Condition: m.on.Condition(),
			Water: round(m.on.Water, 100), Frozen: round(m.on.Ice+m.on.Snow+m.on.Frost, 100),
			Air: round(m.w.Air, 10), Dew: round(m.w.Dew, 10), Wind: round(m.w.Wind, 10), Cloud: round(m.w.Cloud, 100),
			Precip: round(m.w.Precip, 100), Snow: round(m.w.snowShare(), 100)}
		// A measured grip counts for less as time goes by, and for nothing
		// once the road is in another condition.
		if h.Condition != main[0].on.Condition() {
			bias = 1
		}
		tune := func(g float64) float64 {
			return min(max(g*math.Pow(bias, math.Exp(-float64(i)/3)), worstGrip), bestGrip)
		}
		h.Grip = round(tune(m.on.Grip(m.road)), 100)
		var roads, grips []float64
		icy := 0
		for _, run := range many {
			x := run[i]
			roads = append(roads, x.road)
			grips = append(grips, tune(x.on.Grip(x.road)))
			if Slippery(x.on.Condition()) {
				icy++
			}
		}
		h.Ice = round(float64(icy)/float64(len(many)), 100)
		low, high := within(roads)
		h.RoadRange = [2]float64{round(min(low, m.road), 10), round(max(high, m.road), 10)}
		low, high = within(grips)
		// The estimate itself is off by about 0.1 even when the road is known.
		off := 0.1
		if f.Measured {
			off = 0.1 * (1 - math.Exp(-float64(i)/3))
		}
		h.GripRange = [2]float64{round(max(min(low, h.Grip)-off, worstGrip), 100), round(min(max(high, h.Grip)+off, bestGrip), 100)}
		h.Reason = reason(main, i)
		if c := bare[i].on.Condition(); Slippery(c) && !Slippery(h.Condition) {
			h.Unsalted = c
		}
		f.Hours = append(f.Hours, h)
	}
	return f, nil
}

func round(v, by float64) float64 { return math.Round(v*by) / by }

// within leaves out the lowest and highest tenth.
func within(v []float64) (float64, float64) {
	slices.Sort(v)
	k := len(v) / 10
	return v[k], v[len(v)-1-k]
}

// moment is one hour of a run.
type moment struct {
	road float64
	on   Surface
	w    Weather // at its end, with what fell in the hour before
}

// member is a run with weather that is a bit different, for how sure the
// forecast is. The numbers are in standard deviations.
type member struct{ air, dew, cloud, wind, precip, heat, salt float64 }

// members are spread evenly over what may happen (a Halton sequence), so the
// same input always gives the same forecast.
var members = func() (out []member) {
	radical := func(i, base int) float64 {
		f, r := 1.0, 0.0
		for ; i > 0; i /= base {
			f /= float64(base)
			r += f * float64(i%base)
		}
		return r
	}
	normal := func(p float64) float64 { return math.Sqrt2 * math.Erfinv(2*p-1) }
	for i := 1; i <= 30; i++ {
		out = append(out, member{normal(radical(i, 2)), normal(radical(i, 3)), normal(radical(i, 5)), normal(radical(i, 7)), normal(radical(i, 11)), normal(radical(i, 13)), normal(radical(i, 17))})
	}
	return out
}()

// crew is how much of the usual the crew does in this run.
func (m member) crew() float64 { return math.Exp(crewSpread * m.salt) }

// change makes the weather of a member, which strays more as time goes by.
func (m member) change(w Weather, after time.Duration, own bool) Weather {
	if m == (member{}) {
		return w
	}
	h := after.Hours()
	grow := 1.0 + 0.08*h // °C
	cloud := min(0.25+0.01*h, 0.35)
	if own { // nobody told what comes
		grow, cloud = min(0.6+0.4*h, 4.5), min(0.15+0.03*h, 0.5)
	}
	w.Air += m.air * grow
	w.Dew = min(w.Dew+(0.6*m.air+0.8*m.dew)*grow, w.Air)
	before := w.Cloud
	w.Cloud = min(max(w.Cloud+m.cloud*cloud, 0), 1)
	if w.Solar != nil {
		v := *w.Solar * cloudCut(w.Cloud) / cloudCut(before)
		w.Solar = &v
	}
	if w.Longwave != nil {
		v := *w.Longwave + 60*(w.Cloud-before)
		w.Longwave = &v
	}
	w.Wind = max(w.Wind*math.Exp(0.25*m.wind), 0)
	w.Precip *= math.Exp(0.5 * m.precip)
	return w
}

// ahead runs the road forward and returns it at every hour.
func (r Road) ahead(s State, mix *mixer, extra float64, m member) []moment {
	out := []moment{{road: s.Temperature(), on: s.On, w: m.change(mix.at(mix.now), 0, mix.own)}}
	perHour := int(time.Hour / stepTime)
	for h := range int(Ahead / time.Hour) {
		fell := 0.0
		var w Weather
		for i := range perHour {
			after := time.Duration(h)*time.Hour + time.Duration(i)*stepTime
			w = m.change(mix.at(mix.now.Add(after)), after, mix.own)
			fell += w.Precip / float64(perHour)
			r.step(&s, w, extra*(stays+(1-stays)*math.Exp(-after.Hours()/fade.Hours()))+m.heat*50*(1-math.Exp(-after.Hours())), nil)
		}
		w.Precip = fell
		out = append(out, moment{road: s.Temperature(), on: s.On, w: w})
	}
	return out
}

// correct puts on the road what the sensor sees there now.
func (r Road) correct(s *State, last Reading) {
	o := &s.On
	frozen := func() float64 { return o.Ice + o.Snow + o.Frost }
	depth := -1.0
	if last.Depth != nil {
		depth = max(*last.Depth, 0)
	}
	switch last.Condition {
	case "":
		return
	case Dry:
		*o = Surface{}
		return
	case Moist, Wet:
		least := 0.1
		if last.Condition == Wet {
			least = 0.4
		}
		if depth >= 0 {
			least = max(depth, 0.03)
		}
		// It is wet, not frozen, whatever the model thought.
		*o = Surface{Water: min(max(least, 0.03), maxWater)}
	case Frost:
		o.Water, o.Ice, o.Snow = 0, 0, 0
		o.Frost = max(o.Frost, 0.05)
	case Ice:
		if depth > 0 {
			o.Snow, o.Frost, o.Water, o.Ice = 0, 0, 0, min(depth, maxIce)
		} else if o.Ice < 0.05 {
			o.Ice = max(0.5, frozen()+o.Water) // how thick is not known
			o.Snow, o.Frost, o.Water = 0, 0, 0
		}
	case Snow, Slush:
		if o.Snow < 0.2 {
			o.Snow = 1
		}
		o.Water = 0
		if last.Condition == Slush {
			o.Water = 0.5 * o.Snow
		}
	}
	if o.Water <= 0.02 {
		return
	}
	if last.FreezesAt != nil && *last.FreezesAt < -0.1 {
		o.Salt = -*last.FreezesAt * o.Water
	}
	if last.Condition != Slush && *last.Road < 0 {
		// Water on a road below 0 °C has salt in it, enough for a bit more,
		// even where the sensor says that it freezes at 0 °C.
		o.Salt = max(o.Salt, (1-*last.Road)*o.Water)
	}
}

// reason says in a word why the road is or becomes slippery, or dries.
// The app puts it in a sentence.
func reason(run []moment, i int) string {
	c := run[i].on.Condition()
	if !Slippery(c) {
		return ""
	}
	if i == 0 {
		return "now"
	}
	since := i
	for since > 0 && Slippery(run[since-1].on.Condition()) {
		since--
	}
	if since == 0 {
		return "stays"
	}
	m := run[since]
	switch {
	case m.w.Precip >= 0.05 && m.w.snowShare() >= 0.5:
		return "snow"
	case m.w.Precip >= 0.05:
		return "freezing_rain"
	case m.on.Condition() == Frost || run[since-1].on.Condition() == Dry:
		return "frost"
	}
	return "freezes"
}
