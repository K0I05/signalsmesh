package engine

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/overview"
	"github.com/K0I05/signalsmesh/internal/radar"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/wxalert"
)

const (
	// radarDelay is how long after its time a picture usually is there.
	radarDelay = 5 * time.Minute
	// radarCheck is how often the service is asked for a new one.
	radarCheck = time.Minute
	radarRound = 30 * time.Second // like roadRound
	// radarStep is the time between the pictures ahead that are looked at.
	radarStep = 2 * geomet.RadarEvery
	// RadarLost is how old the last picture may be until what it said no
	// longer counts.
	RadarLost = 40 * time.Minute
	// radarPatience is how old the last picture may be until it counts as a
	// problem that the next one is not complete. Its parts are published up
	// to some minutes apart.
	radarPatience = 20 * time.Minute
	// radarShare is about how many requests a day all watches make at most.
	// Many areas are looked at less often.
	radarShare = 25000
	// radarGroup is the most requests for one area and picture: two for
	// what falls and where none sees, and rain and snow at seven times.
	radarGroup = 16
)

type radarSite struct {
	store.RadarWatch
	place radar.Place
}

// RunRadar looks at the weather radar for every place that is watched.
func (e *Engine) RunRadar(ctx context.Context) error {
	list, err := e.db.RadarWatches(ctx)
	if err != nil || len(list) == 0 {
		return err
	}
	now := e.Now().UTC()
	state, err := e.db.RadarState(ctx)
	if err != nil {
		return err
	}
	if since := now.Sub(state.CheckedAt); since >= 0 && since < radarCheck-5*time.Second {
		return nil
	}
	sites, err := e.radarSites(ctx, list)
	if err != nil {
		return err
	}
	due := now.Sub(state.Done) >= geomet.RadarEvery+radarDelay
	for _, x := range sites {
		due = due || x.At.Before(state.Done)
	}
	if e.Weather == nil || len(sites) == 0 || !due {
		return e.radarLapse(ctx, list, sites, now)
	}
	state.CheckedAt = now
	fail := func(err error) error {
		slog.Warn("no weather radar", "err", err)
		state.Problem = err.Error()
		if err := e.db.SetRadarState(ctx, state); err != nil {
			return err
		}
		return e.radarLapse(ctx, list, sites, now)
	}
	// later asks again in a minute, without a word if that is usual.
	later := func(err error) error {
		if now.Sub(state.Done) > radarPatience {
			return fail(err)
		}
		if err := e.db.SetRadarState(ctx, state); err != nil {
			return err
		}
		return e.radarLapse(ctx, list, sites, now)
	}
	if ok, err := e.db.TakeWeatherRequests(ctx, now, geomet.RadarRequests, radarRequests); err != nil {
		return err
	} else if !ok {
		return fail(errUsedUp)
	}
	pictures, err := e.Weather.Radar(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	} else if err != nil {
		return fail(err)
	}
	if pictures.Run.IsZero() || now.Sub(pictures.Run) > RadarLost {
		return fail(errors.New("the radar service has no new pictures"))
	}
	if pictures.Typed.Before(pictures.Run) {
		return later(errors.New("the newest radar pictures do not tell rain from snow yet"))
	}
	places := make([]radar.Place, len(sites))
	for i, x := range sites {
		places[i] = x.place
	}
	groups := radar.Groups(places)
	every := time.Duration(len(groups)*radarGroup) * 24 * time.Hour / radarShare
	began := time.Now()
	for _, g := range groups {
		var fresh []radarSite
		for _, i := range g.Places {
			if x := sites[i]; x.At.Before(pictures.Run) && (pictures.Run.Sub(x.At) >= every || x.At.Unix() <= 0) {
				fresh = append(fresh, x)
			}
		}
		if len(fresh) == 0 {
			continue
		}
		if time.Since(began) > radarRound {
			return e.db.SetRadarState(ctx, state) // the next round goes on
		}
		if ok, err := e.db.TakeWeatherRequests(ctx, now, radarGroup, radarRequests); err != nil {
			return err
		} else if !ok {
			return fail(errUsedUp)
		}
		if err := e.lookAt(ctx, g.Area, pictures, fresh); taken(err) || ctx.Err() != nil {
			return err
		} else if errors.Is(err, geomet.ErrNoFrame) {
			return later(err)
		} else if err != nil {
			return fail(err)
		}
	}
	state.Done, state.Problem = pictures.Run, ""
	if err := e.db.SetRadarState(ctx, state); err != nil {
		return err
	}
	return e.radarLapse(ctx, list, sites, now)
}

// radarSites finds out where the places are. It leaves out those that cannot
// be watched, and notes why.
func (e *Engine) radarSites(ctx context.Context, list []store.RadarWatch) ([]radarSite, error) {
	ids := make([]string, len(list))
	for i, x := range list {
		ids[i] = x.ID
	}
	latest, err := e.db.LatestOf(ctx, ids, overview.PositionStreams)
	if err != nil {
		return nil, err
	}
	notes, err := e.db.AttributesOf(ctx, ids, overview.PositionNotes)
	if err != nil {
		return nil, err
	}
	choices, err := e.db.WeatherChoices(ctx)
	if err != nil {
		return nil, err
	}
	var out []radarSite
	for _, x := range list {
		setup, err := radar.ParseSetup(x.Setup)
		usual := choices.Of(x.Owner).Settings.Radar
		if err == nil && !setup.Enabled || usual.Source == wxalert.RadarOff {
			continue
		}
		setup = setup.Or(usual.Within, usual.From)
		p := radar.Place{Setup: setup}
		if err == nil {
			for _, q := range overview.LineOf(notes[x.ID]) {
				p.Line = append(p.Line, geomet.Point(q))
			}
			if len(p.Line) == 0 {
				streams := map[string]store.Point{}
				for k, v := range latest[x.ID] {
					streams[k] = store.Point{TS: v.TS, Value: v.Value()}
				}
				if q := overview.PlaceOf(streams, notes[x.ID]); q != nil {
					p.Line = append(p.Line, geomet.Point(*q))
				}
			}
			err = p.Check()
		}
		if err != nil {
			if x.Problem != err.Error() {
				x.Problem, x.Outlook = err.Error(), nil
				if err := e.db.SetRadarWatch(ctx, x); err != nil && !errors.Is(err, store.ErrNotFound) {
					return nil, err
				}
			}
			continue
		}
		out = append(out, radarSite{x, p})
	}
	return out, nil
}

// radarLapse ends what was said about places of which nothing new is known:
// an old picture says nothing about the next hour.
func (e *Engine) radarLapse(ctx context.Context, list []store.RadarWatch, sites []radarSite, now time.Time) error {
	watched := map[string]bool{}
	for _, x := range sites {
		watched[x.ID] = true
	}
	for _, x := range list {
		if !x.Soon && !x.Freezing || watched[x.ID] && now.Sub(x.At) <= RadarLost {
			continue
		}
		cur, err := e.db.RadarWatches(ctx) // it may just have been looked at
		if err != nil {
			return err
		}
		for _, y := range cur {
			if y.ID != x.ID || !y.At.Equal(x.At) {
				continue
			}
			at := y.At
			if at.Unix() <= 0 {
				// Its setup changed, which forgets the picture. What was said
				// has to end no earlier than it was said.
				said, err := e.db.Latest(ctx, y.ID)
				if err != nil {
					return err
				}
				at = said["radar.soon"].TS
			}
			y.Soon, y.Freezing, y.Misses, y.Outlook = false, false, 0, nil
			if err := e.saveRadar(ctx, []store.RadarWatch{y}, at, map[string]map[string]any{y.ID: {"radar.soon": 0.0, "radar.freezing_rain": 0.0}}); err != nil {
				return err
			}
		}
	}
	return nil
}

// lookAt reads the radar around some places and keeps what it means for
// each.
func (e *Engine) lookAt(ctx context.Context, area geomet.Area, pictures geomet.Radar, sites []radarSite) error {
	seen := geomet.Frame{Time: pictures.Run}
	var kinds, blind *geomet.Field
	err := together(ctx, func(ctx context.Context) (err error) {
		kinds, err = e.Weather.RadarField(ctx, geomet.Kind, seen, area)
		return err
	}, func(ctx context.Context) (err error) {
		blind, err = e.Weather.RadarBlind(ctx, seen.Time, area)
		return err
	})
	if err != nil {
		return err
	}
	times := []time.Time{pictures.Run}
	for at := pictures.Run.Add(radarStep); !at.After(pictures.Until); at = at.Add(radarStep) {
		times = append(times, at)
	}
	falls := make([]geomet.Fall, len(sites))
	fields := map[geomet.Picture][]*geomet.Field{}
	for i, x := range sites {
		if falls[i] = radar.KindAt(kinds, x.place); falls[i] != geomet.NoFall {
			fields[radar.PictureFor(falls[i])] = make([]*geomet.Field, len(times))
		}
	}
	var asks []func(context.Context) error
	for p, list := range fields {
		for i, at := range times {
			asks = append(asks, func(ctx context.Context) (err error) {
				f := geomet.Frame{Time: at}
				if i > 0 {
					f.Run = pictures.Run
				}
				list[i], err = e.Weather.RadarField(ctx, p, f, area)
				return err
			})
		}
	}
	if err := together(ctx, asks...); err != nil {
		return err
	}
	out := make([]store.RadarWatch, len(sites))
	values := map[string]map[string]any{}
	for i, x := range sites {
		w := x.RadarWatch
		w.At, w.Problem = pictures.Run, ""
		cells := x.place.Cells(area)
		if !radar.Seen(blind, cells) {
			w.Problem = "no radar sees this place now"
			w.Soon, w.Freezing, w.Misses, w.Outlook = false, false, 0, nil
			out[i], values[w.ID] = w, map[string]any{"radar.soon": 0.0, "radar.freezing_rain": 0.0}
			continue
		}
		rates := make([]float64, len(times))
		if falls[i] != geomet.NoFall {
			p := radar.PictureFor(falls[i])
			for k, f := range fields[p] {
				rates[k] = radar.Rate(f, geomet.Scales[p], cells)
			}
		}
		o := radar.Look(x.place.Setup, falls[i], times, rates)
		soon := o.Since != nil && !o.Now
		// One picture that no longer says so may be wrong.
		if w.Misses == 0 && !o.Now && (w.Soon && !soon || w.Freezing && !o.Freezing) {
			w.Misses++
		} else {
			w.Soon, w.Freezing, w.Misses = soon, o.Freezing, 0
		}
		w.Outlook = &o
		out[i] = w
		what := o.Kind
		if o.Moments[0].Strength == 0 {
			what = radar.Kinds[geomet.NoFall]
		}
		values[w.ID] = map[string]any{"radar.soon": number(w.Soon), "radar.freezing_rain": number(w.Freezing), "radar.precipitation": what,
			"radar.strength_now": float64(o.Moments[0].Strength), "radar.strength_1h": float64(o.Top())}
	}
	return e.saveRadar(ctx, out, pictures.Run, values)
}

func number(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// saveRadar keeps what was found. A device gets the values at the time of its
// last reading at the latest, so that one that went quiet does not seem to go
// on, and none if it never sent anything.
func (e *Engine) saveRadar(ctx context.Context, list []store.RadarWatch, at time.Time, values map[string]map[string]any) error {
	var devices []string
	for _, x := range list {
		if !x.Asset {
			devices = append(devices, x.ID)
		}
	}
	last, err := e.db.LastSent(ctx, devices)
	if err != nil {
		return err
	}
	var all []store.ResourceValues
	for _, x := range list {
		ts := at
		if !x.Asset {
			sent, ok := last[x.ID]
			if !ok {
				x.Problem = "the device has not sent anything yet, so it gets no warnings"
			} else if sent.Before(ts) {
				ts = sent
			}
			if !ok {
				ts = time.Time{}
			}
		}
		if err := e.db.SetRadarWatch(ctx, x); errors.Is(err, store.ErrNotFound) {
			continue // deleted meanwhile
		} else if err != nil {
			return err
		}
		if !ts.IsZero() {
			all = append(all, store.ResourceValues{ResourceID: x.ID, TS: ts, Values: values[x.ID]})
		}
	}
	return e.db.WriteMany(ctx, all)
}

// together does some things at once, a few at a time, and stops at the first
// error.
func together(ctx context.Context, all ...func(context.Context) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	free := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, do := range all {
		free <- struct{}{}
		wg.Go(func() {
			defer func() { <-free }()
			if ctx.Err() == nil {
				if err := do(ctx); err != nil {
					cancel(err)
				}
			}
		})
	}
	wg.Wait()
	return context.Cause(ctx)
}
