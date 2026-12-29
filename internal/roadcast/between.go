package roadcast

import (
	"math"
	"slices"
	"time"
)

// A road between stations is forecast in two parts. How warm it is follows
// from the forecasts of the stations around, each with its own readings in
// it; that did better on Minnesota's roads than the model with the local
// weather alone. What is different about the place itself, a bridge, shade or
// another surface, is what the model says that it changes, in the weather
// there. The model also takes over where stations are far away.
const (
	// NearestFar is from how many km on a station says nothing about a road.
	NearestFar = 150.0
	// nearSoft keeps a station next to the road from counting alone.
	nearSoft = 10.0
	// aloneAt is the distance at which one station counts as much as the
	// model without any.
	aloneAt = 100.0
	// lapse is how much colder it is higher up, in °C for each metre.
	lapse = 0.006
	// spinUp is how long the ground runs in before the first forecast.
	spinUp = 48 * time.Hour
	// stretchKeeps is how old what is known of a stretch may be to go on
	// from it.
	stretchKeeps = 6 * time.Hour
	// stretchRuns is how many of members a stretch gets.
	stretchRuns = 12
)

// Around is a station near a stretch of road, with its forecast of the same
// hour.
type Around struct {
	Km    float64
	Below float64 // how much lower it stands than the stretch, m
	Hours []Hour
}

// Stretch is what the forecast of a piece of road is made from.
type Stretch struct {
	Road     Road
	Now      time.Time
	Weather  []Weather // there, as for a station
	Stations []Around
	Before   *StretchMemory
}

// StretchMemory is how the last forecast left a stretch.
type StretchMemory struct {
	At    time.Time `json:"at"`
	Plain State     `json:"plain"` // as an open asphalt road
	Local *State    `json:"local,omitempty"`
	On    Surface   `json:"on"`
}

// StretchForecast is a piece of road from Now on.
type StretchForecast struct {
	Hours  []Hour // the first is Now
	Memory StretchMemory
	// Trust is how much of it comes from stations, 0 to 1.
	Trust float64
	// Km is how far the nearest one is; negative if there is none.
	Km float64
}

// plain is the road that forecasts of stations stand for.
func (r Road) plain() Road {
	r.Concrete, r.Bridge, r.SkyView = false, false, 1
	return r
}

func (r Road) isPlain() bool { return !r.Concrete && !r.Bridge && r.sky() == 1 }

// MakeStretch forecasts a stretch for the next 24 hours.
func MakeStretch(in Stretch) (*StretchForecast, error) {
	hours := int(Ahead / time.Hour)
	if n := len(in.Weather); n == 0 || in.Weather[0].Time.After(in.Now.Add(time.Hour)) || in.Weather[n-1].Time.Before(in.Now.Add(Ahead)) {
		return nil, ErrNoWeather
	}
	mix := &mixer{now: in.Now, list: in.Weather}
	out := &StretchForecast{Km: -1}

	// The model, from where it was an hour ago.
	plain := in.Road.plain()
	m := StretchMemory{}
	if b := in.Before; b != nil && !b.At.After(in.Now) && in.Now.Sub(b.At) <= stretchKeeps && (b.Local != nil) == !in.Road.isPlain() {
		m = *b
		if b.Local != nil {
			x := *b.Local
			m.Local = &x
		}
	} else {
		begin := in.Now.Add(-spinUp)
		w := mix.at(in.Now)
		m = StretchMemory{At: begin, Plain: *plain.Start(w.Air, begin)}
		if !in.Road.isPlain() {
			m.Local = in.Road.Start(w.Air, begin)
		}
	}
	past := func(t time.Time) Weather { // the same hour of the day, as it is to come
		w := mix.at(t.Add(max(0, in.Now.Sub(t).Truncate(24*time.Hour)+24*time.Hour) % (48 * time.Hour)))
		if in.Now.Sub(t) <= stretchKeeps {
			w = mix.at(in.Now)
		} else {
			w.Precip = 0
		}
		w.Time = t
		return w
	}
	fresh := m.At.Equal(in.Now.Add(-spinUp))
	for t := m.At; t.Before(in.Now); t = t.Add(stepTime) {
		w := past(t)
		plain.step(&m.Plain, w, 0, nil)
		if m.Local != nil {
			in.Road.step(m.Local, w, 0, nil)
		}
	}
	began := m.At
	m.At = in.Now
	alone := plain.ahead(m.Plain, mix, 0, member{})
	local := alone
	if m.Local != nil {
		local = in.Road.ahead(*m.Local, mix, 0, member{})
	}

	// The stations around.
	road := make([]float64, hours+1)
	wide := make([]float64, hours+1)
	sum := 0.0
	for _, s := range in.Stations {
		if s.Km > NearestFar || len(s.Hours) <= hours {
			continue
		}
		if out.Km < 0 || s.Km < out.Km {
			out.Km = s.Km
		}
		w := 1 / (s.Km*s.Km + nearSoft*nearSoft)
		sum += w
		for h := range road {
			x := s.Hours[h]
			road[h] += w * (x.Road - min(max(lapse*s.Below, -4), 4))
			wide[h] += w * (x.RoadRange[1] - x.RoadRange[0]) / 2
		}
	}
	out.Trust = sum / (sum + 1/(aloneAt*aloneAt))
	for h := range road {
		if sum > 0 {
			road[h], wide[h] = road[h]/sum, wide[h]/sum
		} else {
			wide[h] = 3
		}
		road[h] = out.Trust*road[h] + (1-out.Trust)*alone[h].road + local[h].road - alone[h].road
		wide[h] = stretchWide(wide[h], out.Km, h)
	}

	// What lies on it, with its surface held at that.
	run := func(on Surface, r Road, w member) []moment {
		s := m.Plain
		if m.Local != nil {
			s = *m.Local
		}
		s.On = on
		s.Ground[0] = road[0]
		list := []moment{{road: s.Ground[0], on: s.On, w: w.change(mix.at(in.Now), 0, false)}}
		perHour := int(time.Hour / stepTime)
		for h := range hours {
			fell := 0.0
			var x Weather
			for i := range perHour {
				part := float64(i+1) / float64(perHour)
				hold := road[h]*(1-part) + road[h+1]*part
				hold += w.heat * (wide[h]*(1-part) + wide[h+1]*part) / 1.28 // eight of ten lie within
				after := time.Duration(h)*time.Hour + time.Duration(i)*stepTime
				x = w.change(mix.at(in.Now.Add(after)), after, false)
				fell += x.Precip / float64(perHour)
				r.step(&s, x, 0, &hold)
			}
			x.Precip = fell
			list = append(list, moment{road: s.Ground[0], on: s.On, w: x})
		}
		return list
	}
	on := m.On
	if !fresh { // what came down since the last forecast
		s := m.Plain
		s.On = on
		for t := began; t.Before(in.Now); t = t.Add(stepTime) {
			in.Road.step(&s, past(t), 0, &road[0])
		}
		on = s.On
	}
	m.On = on
	main := run(on, in.Road, member{})
	bare := main
	if in.Road.Crew > 0 {
		r := in.Road
		r.Crew = 0
		bare = run(on, r, member{})
	}
	icy := make([]int, hours+1)
	grips := make([][]float64, hours+1)
	for _, w := range members[:stretchRuns] {
		r := in.Road
		r.Crew *= w.crew()
		for h, x := range run(on, r, w) {
			if Slippery(x.on.Condition()) {
				icy[h]++
			}
			grips[h] = append(grips[h], x.on.Grip(x.road))
		}
	}
	for h, x := range main {
		o := Hour{Time: in.Now.Add(time.Duration(h) * time.Hour), Road: round(road[h], 10), RoadRange: [2]float64{round(road[h]-wide[h], 10), round(road[h]+wide[h], 10)},
			Condition: x.on.Condition(), Grip: round(x.on.Grip(x.road), 100), Ice: round(float64(icy[h])/stretchRuns, 100),
			Water: round(x.on.Water, 100), Frozen: round(x.on.Ice+x.on.Snow+x.on.Frost, 100),
			Air: round(x.w.Air, 10), Dew: round(x.w.Dew, 10), Wind: round(x.w.Wind, 10), Cloud: round(x.w.Cloud, 100), Precip: round(x.w.Precip, 100), Snow: round(x.w.snowShare(), 100),
			Reason: reason(main, h)}
		slices.Sort(grips[h])
		o.GripRange = [2]float64{round(max(min(grips[h][1], o.Grip)-0.1, worstGrip), 100), round(min(max(grips[h][stretchRuns-2], o.Grip)+0.1, bestGrip), 100)}
		if c := bare[h].on.Condition(); Slippery(c) && !Slippery(o.Condition) {
			o.Unsalted = c
		}
		out.Hours = append(out.Hours, o)
	}
	out.Memory = m
	return out, nil
}

// stretchWide widens the likely range of the stations for a road away from
// them. It is wider the farther away the nearest one is.
func stretchWide(station, km float64, hour int) float64 {
	if km < 0 {
		km = NearestFar
	}
	away := 1.5 + 0.015*km
	return math.Hypot(station, away)
}
