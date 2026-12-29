package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/convert"
	"github.com/K0I05/signalsmesh/internal/hooks"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	fetchMost   = 40      // integrations in one round; the next goes on
	fetchAtOnce = 4       // of them at the same time
	fetchBytes  = 8 << 20 // most of one answer
	fetchAhead  = 10 * time.Minute
)

// Fetch reads the address of an integration. Errors never hold the address,
// because it may contain a key.
func (e *Engine) Fetch(ctx context.Context, ws string, f *convert.Fetch) ([]byte, error) {
	address, err := e.Secrets.Expand(ctx, ws, f.URL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("the address is not valid")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "SignalsMesh")
	for k, v := range f.Headers {
		if v, err = e.Secrets.Expand(ctx, ws, v); err != nil {
			return nil, err
		}
		req.Header.Set(k, v)
	}
	c := defaultHTTP
	if e.HTTP != nil {
		c = e.HTTP
	}
	own := *c
	// A key in a header must not follow to another host.
	own.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) > 5 || next.URL.Host != via[0].URL.Host || (via[0].URL.Scheme == "https" && next.URL.Scheme != "https") {
			return errors.New("the address sends on to another one")
		}
		return nil
	}
	resp, err := own.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return nil, fmt.Errorf("cannot fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the other system answered %s", strings.TrimSpace(resp.Status))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, fetchBytes+1))
	if err != nil {
		return nil, errors.New("the other system broke off")
	}
	if len(body) > fetchBytes {
		return nil, fmt.Errorf("the answer is larger than %d MiB", fetchBytes>>20)
	}
	return body, nil
}

// RunFetches reads the integrations that fetch their data and are due.
func (e *Engine) RunFetches(ctx context.Context) error {
	now := e.Now().UTC()
	due, err := e.db.DueFetches(ctx, now, fetchMost)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failed error
	slots := make(chan struct{}, fetchAtOnce)
	for _, x := range due {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if err := e.fetchOne(ctx, x, now); err != nil {
				mu.Lock()
				failed = errors.Join(failed, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return failed
}

// fetchOne returns an error only for a fault of our own.
func (e *Engine) fetchOne(ctx context.Context, x store.Fetching, now time.Time) error {
	var sp convert.Spec
	err := json.Unmarshal(x.Spec, &sp)
	if err == nil {
		sp, err = sp.Resolved()
	}
	if err != nil || sp.Fetch == nil { // of a newer version
		x.Fails++
		_ = e.db.IntegrationSeen(ctx, x.ID, 0, fmt.Sprintf("converter: %v", err))
		return e.db.Fetched(ctx, x, now.Add(feedWait))
	}
	n, err := e.fetchInto(ctx, &x, sp, now)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	every, msg := time.Duration(sp.Fetch.Every)*time.Second, ""
	if err != nil {
		msg = err.Error()
		slog.Warn("integration cannot fetch", "integration", x.ID, "err", err)
		// Wait longer each time, but no longer than two hours, or as asked for.
		every = max(every, min(every<<min(x.Fails, 8), feedWait))
		x.Fails++
	} else {
		x.Fails = 0
	}
	if err := e.db.IntegrationSeen(ctx, x.ID, n, msg); err != nil {
		return err
	}
	return e.db.Fetched(ctx, x, now.Add(every))
}

func (e *Engine) fetchInto(ctx context.Context, x *store.Fetching, sp convert.Spec, now time.Time) (int, error) {
	body, err := e.Fetch(ctx, x.WorkspaceID, sp.Fetch)
	if err != nil {
		return 0, err
	}
	all, _, err := convert.Convert(sp, body, now)
	if err != nil {
		return 0, err
	}
	// The same reading comes again until there is a newer one.
	var msgs []convert.Message
	seen := map[string]time.Time{}
	maps.Copy(seen, x.Seen)
	for _, m := range all {
		if m.TS.After(now.Add(fetchAhead)) || !m.TS.After(x.Seen[m.Device]) {
			continue
		}
		msgs = append(msgs, m)
		if m.TS.After(seen[m.Device]) {
			seen[m.Device] = m.TS.UTC()
		}
	}
	if len(msgs) > ingest.MaxBatchSamples {
		return 0, fmt.Errorf("more than %d messages in one answer", ingest.MaxBatchSamples)
	}
	done, err := hooks.Deliver(ctx, e.db, x.Integration, sp, msgs, true)
	if err != nil {
		return 0, err
	}
	if len(all) > 0 && done.Messages == 0 && done.Unknown == len(msgs) && len(msgs) > 0 {
		return 0, fmt.Errorf("none of the %d devices in the answer is in this workspace", done.Unknown)
	}
	x.Seen = seen
	return done.Messages, nil
}
