package roadcast

import (
	"math"
	"slices"
	"time"
)

// track is one kind of reading over time.
type track struct {
	times  []time.Time
	values []float64
}

// at is the value at t, between the readings around it. It is NaN more than
// an hour away from any.
func (k track) at(t time.Time) float64 {
	i, exact := slices.BinarySearchFunc(k.times, t, time.Time.Compare)
	if exact {
		return k.values[i]
	}
	before, after := i-1, i
	hasB := before >= 0 && t.Sub(k.times[before]) <= time.Hour
	hasA := after < len(k.times) && k.times[after].Sub(t) <= time.Hour
	switch {
	case hasB && hasA:
		part := float64(t.Sub(k.times[before])) / float64(k.times[after].Sub(k.times[before]))
		return k.values[before]*(1-part) + k.values[after]*part
	case hasB:
		return k.values[before]
	case hasA:
		return k.values[after]
	}
	return math.NaN()
}

func (k track) mean(from, to time.Time) float64 {
	sum, n := 0.0, 0
	for i, t := range k.times {
		if !t.Before(from) && !t.After(to) {
			sum += k.values[i]
			n++
		}
	}
	if n == 0 {
		return math.NaN()
	}
	return sum / float64(n)
}

// seen is the past as the station measured it.
type seen struct {
	r                                             Road
	now                                           time.Time
	last                                          Reading
	air, dew, wind, cloud, solar, precip, snowing track
	road                                          track
}

func newSeen(r Road, past []Reading, now time.Time) *seen {
	s := &seen{r: r, now: now, last: latest(past, now)}
	add := func(k *track, t time.Time, v *float64) {
		if v != nil && !math.IsNaN(*v) {
			k.times, k.values = append(k.times, t), append(k.values, *v)
		}
	}
	for _, x := range past {
		add(&s.air, x.Time, x.Air)
		add(&s.dew, x.Time, x.Dew)
		add(&s.wind, x.Time, x.Wind)
		add(&s.solar, x.Time, x.Solar)
		add(&s.precip, x.Time, x.Precip)
		add(&s.road, x.Time, x.Road)
		if x.Cloud != nil {
			add(&s.cloud, x.Time, x.Cloud)
		} else if x.Solar != nil {
			if c, ok := CloudFrom(*x.Solar, r.Lat, r.Lon, x.Time); ok {
				add(&s.cloud, x.Time, &c)
			}
		}
		if x.Snowing != nil {
			v := 0.0
			if *x.Snowing {
				v = 1
			}
			add(&s.snowing, x.Time, &v)
		}
	}
	return s
}

func or(v, other float64) float64 {
	if math.IsNaN(v) {
		return other
	}
	return v
}

// clouds at t; at night those of the last daylight, and half when unknown.
func (s *seen) clouds(t time.Time) float64 {
	if v := s.cloud.at(t); !math.IsNaN(v) {
		return v
	}
	i, _ := slices.BinarySearchFunc(s.cloud.times, t, time.Time.Compare)
	if i > 0 && t.Sub(s.cloud.times[i-1]) < 18*time.Hour {
		return s.cloud.mean(s.cloud.times[i-1].Add(-2*time.Hour), s.cloud.times[i-1])
	}
	return 0.5
}

// weather is that of a moment in the past.
func (s *seen) weather(t time.Time) Weather {
	w := Weather{Time: t, Cloud: s.clouds(t)}
	w.Air = or(s.air.at(t), or(s.air.mean(s.now.Add(-Replay), s.now), 0))
	w.Dew = min(or(s.dew.at(t), w.Air-2), w.Air)
	w.Wind = or(s.wind.at(t), 2)
	w.Precip = or(s.precip.at(t), 0)
	if v := s.solar.at(t); !math.IsNaN(v) {
		w.Solar = &v
	}
	if v := s.snowing.at(t); !math.IsNaN(v) && w.Precip > 0 {
		w.Snow = &v
	}
	return w
}

// below sets the ground around a sensor below the road to what it measures.
func (s *seen) below(state *State, at time.Time) {
	if s.last.Below == nil || s.last.BelowDepth <= 0.05 || s.r.Bridge || at.Before(s.now.Add(-Coupling)) {
		return
	}
	off := *s.last.Below
	for i := range layers - 1 {
		a, b := depth(i), depth(i+1)
		if s.last.BelowDepth >= a && s.last.BelowDepth < b {
			part := (s.last.BelowDepth - a) / (b - a)
			off -= state.Ground[i]*(1-part) + state.Ground[i+1]*part
			break
		}
	}
	if math.Abs(off) > 15 {
		return // not a depth that this is about
	}
	for i := 1; i < layers; i++ {
		d := math.Log(depth(i) / s.last.BelowDepth)
		state.Ground[i] += off * math.Exp(-d*d)
	}
}

// latest gathers the newest value of each kind that is recent enough.
func latest(past []Reading, now time.Time) Reading {
	out := Reading{Time: now}
	for _, x := range slices.Backward(past) {
		if now.Sub(x.Time) > Oldest {
			break
		}
		for _, f := range []struct{ to, from **float64 }{
			{&out.Air, &x.Air}, {&out.Dew, &x.Dew}, {&out.Wind, &x.Wind}, {&out.Cloud, &x.Cloud}, {&out.Solar, &x.Solar},
			{&out.Precip, &x.Precip}, {&out.Road, &x.Road}, {&out.Depth, &x.Depth}, {&out.FreezesAt, &x.FreezesAt}, {&out.Grip, &x.Grip},
		} {
			if *f.to == nil {
				*f.to = *f.from
			}
		}
		if out.Below == nil && x.Below != nil {
			out.Below, out.BelowDepth = x.Below, x.BelowDepth
		}
		if out.Condition == "" {
			out.Condition = x.Condition
		}
	}
	return out
}

// guess is the weather that the station alone can expect: the last days again
// from where it is now, the same clouds and wind for a while, and rain or
// snow that dies down.
func (s *seen) guess() []Weather {
	now := s.now
	base := s.weather(now)
	daily := func(k track, t time.Time) (float64, bool) {
		sum, n := 0.0, 0
		for d := 24 * time.Hour; d <= 72*time.Hour; d += 24 * time.Hour {
			then, ref := k.at(t.Add(-d)), k.at(now.Add(-d))
			if !math.IsNaN(then) && !math.IsNaN(ref) {
				sum += then - ref
				n++
			}
		}
		if n == 0 {
			return 0, false
		}
		return sum / float64(n), true
	}
	usualCloud := or(s.cloud.mean(now.Add(-Replay), now), 0.5)
	usualWind := or(s.wind.mean(now.Add(-Replay), now), base.Wind)
	recentWind := or(s.wind.mean(now.Add(-2*time.Hour), now), base.Wind)
	rate := or(s.precip.mean(now.Add(-time.Hour), now), 0)
	var out []Weather
	for h := range int(Ahead/time.Hour) + 2 {
		t := now.Add(time.Duration(h) * time.Hour)
		w := Weather{Time: t}
		if d, ok := daily(s.air, t); ok {
			w.Air = base.Air + d
		} else {
			// Half of a usual day's swing, by the sun.
			w.Air = base.Air + 5*(warmth(s.r, t)-warmth(s.r, now))
		}
		w.Dew = min(base.Dew+0.3*(w.Air-base.Air), w.Air)
		keep := math.Exp(-float64(h) / 12)
		w.Cloud = base.Cloud*keep + usualCloud*(1-keep)
		w.Wind = recentWind*keep + usualWind*(1-keep)
		w.Precip = rate * math.Exp(-float64(h)/3)
		if w.Precip < 0.03 {
			w.Precip = 0
		}
		out = append(out, w)
	}
	return out
}

// warmth follows the sun three hours late.
func warmth(r Road, t time.Time) float64 { return Elevation(r.Lat, r.Lon, t.Add(-3*time.Hour)) }

// mixer goes from what was seen to what is forecast.
type mixer struct {
	now            time.Time
	list           []Weather
	air, dew, wind float64 // what the forecast is off by now
	own            bool
}

func newMix(s *seen, list []Weather, now time.Time) *mixer {
	m := &mixer{now: now, list: list}
	w := m.at(now)
	m.air = min(max(*s.last.Air-w.Air, -10), 10)
	m.dew = min(max(*s.last.Dew-w.Dew, -10), 10)
	if s.last.Wind != nil {
		m.wind = *s.last.Wind - w.Wind
	}
	return m
}

// at is the weather at t, between the hours around it.
func (m *mixer) at(t time.Time) Weather {
	i, _ := slices.BinarySearchFunc(m.list, t, func(w Weather, t time.Time) int { return w.Time.Compare(t) })
	i = min(i, len(m.list)-1)
	b := m.list[i]
	a := b
	part := 0.0
	if i > 0 && t.Before(b.Time) {
		a = m.list[i-1]
		part = float64(t.Sub(a.Time)) / float64(b.Time.Sub(a.Time))
	}
	between := func(x, y float64) float64 { return x*(1-part) + y*part }
	maybe := func(x, y *float64) *float64 {
		if x == nil || y == nil {
			return nil
		}
		v := between(*x, *y)
		return &v
	}
	keep := math.Exp(-t.Sub(m.now).Hours() / fade.Hours())
	w := Weather{Time: t, Air: between(a.Air, b.Air) + m.air*keep, Cloud: between(a.Cloud, b.Cloud),
		Wind: max(between(a.Wind, b.Wind)+m.wind*keep, 0), Solar: maybe(a.Solar, b.Solar), Longwave: maybe(a.Longwave, b.Longwave)}
	w.Dew = min(between(a.Dew, b.Dew)+m.dew*keep, w.Air)
	// What falls is given for the hour that ends then.
	if t.Equal(b.Time) && i+1 < len(m.list) {
		b = m.list[i+1]
	}
	w.Precip, w.Snow = b.Precip, b.Snow
	return w
}
