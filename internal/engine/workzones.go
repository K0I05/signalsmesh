package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/wzdx"
)

const (
	// workFeedEvery is how often a feed of work zones is read.
	workFeedEvery = 5 * time.Minute
	// workFeedRound is how long one round of reading feeds starts new ones.
	workFeedRound   = 30 * time.Second
	workFeedTimeout = 30 * time.Second
	maxWorkFeed     = 40 << 20
	// MaxFeedZones is how many work zones of one feed are kept.
	MaxFeedZones = 5000
)

// RunWorkZones reads the feeds of others that are due.
func (e *Engine) RunWorkZones(ctx context.Context) error {
	now := e.Now().UTC()
	feeds, err := e.db.DueWorkZoneFeeds(ctx, now.Add(-workFeedEvery+5*time.Second))
	if err != nil {
		return err
	}
	began := time.Now()
	for _, f := range feeds {
		if time.Since(began) > workFeedRound {
			return nil // the next round goes on
		}
		if err := e.ReadWorkZoneFeed(ctx, f); err != nil {
			return err
		}
	}
	return nil
}

// ReadWorkZoneFeed reads one feed. What is wrong with the feed itself is
// noted with it, and is no error.
func (e *Engine) ReadWorkZoneFeed(ctx context.Context, f store.WorkZoneFeed) error {
	now := e.Now().UTC()
	got, err := e.fetchWorkZones(ctx, f, now)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		slog.Info("feed of work zones not read", "feed", f.ID, "err", err)
		return e.db.FailWorkZoneFeed(ctx, f, err.Error(), now)
	}
	return e.db.FillWorkZoneFeed(ctx, f, got, now)
}

func (e *Engine) fetchWorkZones(ctx context.Context, f store.WorkZoneFeed, now time.Time) (wzdx.Feed, error) {
	var none wzdx.Feed
	target, err := e.Secrets.Expand(ctx, f.WorkspaceID, f.URL)
	if err != nil {
		return none, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return none, errors.New("the address is not valid")
	}
	req.Header.Set("Accept", "application/geo+json, application/json")
	req.Header.Set("User-Agent", "SignalsMesh")
	c := *cmp.Or(e.HTTP, defaultHTTP)
	c.Timeout = workFeedTimeout
	res, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) { // without the address, which may hold a key
			err = ue.Err
		}
		return none, fmt.Errorf("the feed did not answer: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return none, fmt.Errorf("the feed answered %s", res.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxWorkFeed+1))
	if err != nil {
		return none, errors.New("the feed broke off")
	}
	if len(raw) > maxWorkFeed {
		return none, errors.New("the feed is larger than 40 MB")
	}
	got, err := wzdx.Decode(raw, now)
	if err != nil {
		return none, err
	}
	if len(got.Zones) == 0 && got.Skipped > 0 {
		return none, fmt.Errorf("none of its %d work zones could be read", got.Skipped)
	}
	if a := f.Area; len(a) == 4 {
		got.Zones = slices.DeleteFunc(got.Zones, func(z wzdx.Zone) bool {
			b := z.Spec.Bounds()
			return b[0] > a[2] || b[2] < a[0] || b[1] > a[3] || b[3] < a[1]
		})
	}
	if len(got.Zones) > MaxFeedZones {
		return none, fmt.Errorf("it has %d work zones, and at most %d are kept: say which area you need", len(got.Zones), MaxFeedZones)
	}
	return got, nil
}
