package engine

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/feeds"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	feedRound = 30 * time.Second // most time for one round; the next goes on
	// feedRequests is the most requests a day to the Canadian weather
	// service, forecasts and radar included.
	feedRequests = 60000
	// feedWait is the longest time between two looks at a station that has
	// nothing, or a source that is down.
	feedWait = 2 * time.Hour
)

// RunFeeds reads the public stations that are due.
func (e *Engine) RunFeeds(ctx context.Context) error {
	if e.Feeds == nil {
		return nil
	}
	now := e.Now().UTC()
	names, err := e.db.FeedSources(ctx, now)
	if err != nil {
		return err
	}
	began := time.Now()
	for more := true; more; {
		more = false
		// The sources take turns, so that a long list does not hold up others.
		for _, name := range names {
			source := feeds.Get(name)
			if source == nil {
				continue // of a newer version
			}
			if time.Since(began) > feedRound {
				return nil
			}
			due, err := e.db.DueFeeds(ctx, name, now, source.Batch)
			if err != nil {
				return err
			}
			if len(due) == 0 {
				continue
			}
			if err := e.readFeeds(ctx, source, due, now); err != nil {
				return err
			}
			more = true
		}
	}
	return nil
}

// readFeeds reads some stations and saves what is new for their devices.
func (e *Engine) readFeeds(ctx context.Context, source *feeds.Source, due []store.FeedStation, now time.Time) error {
	var ids []string
	for _, x := range due {
		if !slices.Contains(ids, x.Station) {
			ids = append(ids, x.Station)
		}
	}
	var got map[string]feeds.Reading
	fail := error(nil)
	if source.Canada {
		if ok, err := e.db.TakeWeatherRequests(ctx, now, source.Requests(len(ids)), feedRequests); err != nil {
			return err
		} else if !ok {
			fail = errUsedUp
		}
	}
	if fail == nil {
		got, fail = e.Feeds.Read(ctx, source, ids)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if fail != nil {
		slog.Warn("public stations cannot be read", "source", source.ID, "err", fail)
	}
	for _, x := range due {
		x.CheckedAt = &now
		err := fail
		if err == nil {
			err = got[x.Station].Err
		}
		if len(got[x.Station].Samples) > 0 { // also when only some parts failed
			if saveErr := e.saveFeed(ctx, &x, got[x.Station].Samples); saveErr != nil {
				var invalid *store.InvalidError
				var quota *store.QuotaError
				if !errors.As(saveErr, &invalid) && !errors.As(saveErr, &quota) {
					return saveErr
				}
				err = saveErr
			}
		}
		every := time.Duration(source.Every) * time.Second
		if err == nil {
			x.Problem, x.Fails = "", 0
		} else {
			x.Problem = err.Error()
			every = min(every<<min(x.Fails, 8), feedWait)
			x.Fails++
		}
		if err := e.db.SetFeed(ctx, x, now.Add(every)); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) saveFeed(ctx context.Context, x *store.FeedStation, samples []feeds.Sample) error {
	// Values of one time belong together, whichever part sent them.
	byTime := map[time.Time]map[string]any{}
	seen := maps.Clone(x.Seen)
	if seen == nil {
		seen = map[string]time.Time{}
	}
	for _, s := range samples {
		if !s.At.After(seen[s.Part]) {
			continue
		}
		seen[s.Part] = s.At
		at := s.At.UTC()
		if byTime[at] == nil {
			byTime[at] = map[string]any{}
		}
		maps.Copy(byTime[at], s.Values)
	}
	var list []ingest.Sample
	for _, at := range slices.SortedFunc(maps.Keys(byTime), time.Time.Compare) {
		list = append(list, ingest.Sample{TS: at, Values: byTime[at]})
	}
	if len(list) == 0 {
		return nil
	}
	if err := e.db.IngestMany(ctx, x.Device, list); err != nil {
		return err
	}
	x.Seen = seen
	return nil
}
