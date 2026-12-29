package edge

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Each device of an agent has a lane: everything that goes on for it alone.
// That of a device that was taken over in the app stops, while the rest of
// the file goes on. What it still has in its buffer is sent all the same.
type lanes struct {
	mu     sync.Mutex // held while lanes start and stop
	ctx    context.Context
	stops  map[string]func()
	leftMu sync.Mutex
	left   map[string]string // to the app: the name here, and the one there
}

// repeat runs fn now and then every d, until ctx ends.
func repeat(ctx context.Context, wg *sync.WaitGroup, d time.Duration, fn func(context.Context)) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(d)
		defer t.Stop()
		for {
			fn(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (a *Agent) leaves(name string) bool {
	a.lanes.leftMu.Lock()
	defer a.lanes.leftMu.Unlock()
	_, left := a.lanes.left[name]
	return left
}

func (a *Agent) names() []string {
	var out []string
	for name := range a.polls {
		out = append(out, name)
	}
	for _, c := range a.cameras {
		out = append(out, c.dev.Name)
	}
	return out
}

func (a *Agent) openLanes(ctx context.Context) {
	a.lanes.mu.Lock()
	defer a.lanes.mu.Unlock()
	a.lanes.ctx, a.lanes.stops = ctx, map[string]func(){}
	for _, name := range a.names() {
		if !a.leaves(name) {
			a.startLane(name)
		}
	}
}

// closeLanes waits for all of them, after their context ended.
func (a *Agent) closeLanes() {
	a.lanes.mu.Lock()
	defer a.lanes.mu.Unlock()
	for _, stop := range a.lanes.stops {
		stop()
	}
	a.lanes.ctx, a.lanes.stops = nil, nil
}

func (a *Agent) startLane(name string) {
	ctx, cancel := context.WithCancel(a.lanes.ctx)
	var wg sync.WaitGroup
	a.lanes.stops[name] = func() { cancel(); wg.Wait() }
	if ps := a.polls[name]; ps != nil {
		a.pollLane(ctx, &wg, ps)
	}
	for _, r := range a.recorders {
		if r.dev.Name == name {
			wg.Add(1)
			go func() { defer wg.Done(); r.record(ctx, a) }()
		}
	}
	for _, c := range a.cameras {
		if c.dev.Name == name {
			wg.Add(3)
			go func() { defer wg.Done(); a.captureEvery(ctx, c) }()
			go func() { defer wg.Done(); a.tendCamera(ctx, c) }()
			go func() { defer wg.Done(); a.follow(ctx, c) }()
		}
	}
}

func (a *Agent) pollLane(ctx context.Context, wg *sync.WaitGroup, ps *pollState) {
	if w, ok := ps.src.(Watcher); ok && w.Watching() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.Watch(ctx, func(values map[string]any, errs []error) { a.record(ps, a.now(), values, errs) })
		}()
		return
	}
	repeat(ctx, wg, ps.src.Every(), func(context.Context) { a.Poll(ps) })
	if o, ok := ps.src.(outputReader); ok && o.OutputsEvery() > 0 {
		repeat(ctx, wg, o.OutputsEvery(), func(context.Context) { a.PollOutputs(ps) })
	}
	if _, ok := ps.src.(Tender); ok {
		repeat(ctx, wg, time.Second, func(context.Context) { a.Tend(ps) })
		repeat(ctx, wg, a.cfg.CommandsEvery.or(5*time.Second), func(ctx context.Context) { a.commandsFor(ctx, a.target(ps)) })
	}
}

// leave has the agent leave these devices to the app, by the names they have
// there, and none but these. The agent of the app must not run meanwhile. It
// names the beacons that may still flash.
func (a *Agent) leave(taken map[string]string) (flashing []string) {
	a.lanes.mu.Lock()
	defer a.lanes.mu.Unlock()
	a.lanes.leftMu.Lock()
	before := a.lanes.left
	a.lanes.left = taken
	a.lanes.leftMu.Unlock()
	appDir := filepath.Join(a.cfg.DataDir, "app")
	for _, name := range a.names() {
		was, gone := before[name]
		now, goes := taken[name]
		switch {
		case goes && !gone:
			if stop := a.lanes.stops[name]; stop != nil {
				stop()
				delete(a.lanes.stops, name)
			}
			ps := a.polls[name]
			if ps == nil {
				break
			}
			if b, ok := ps.src.(*beaconSource); ok {
				if err := b.retire(); err != nil {
					a.log.Error("a beacon may still flash: it did not go off when the app took it over", "device", name, "err", err)
					flashing = append(flashing, name)
				}
			}
			ps.src.Close()
			// Totals go on from where they were. After a restart the app has them.
			if to := totalsPath(appDir, now); ps.counters != nil && !exists(to) {
				a.copyTotals(ps.counters.path, to)
			}
		case gone && !goes:
			a.log.Info("reading a device as the configuration file says again", "device", name)
			a.back(name, totalsPath(appDir, was))
			if a.lanes.ctx != nil {
				a.startLane(name)
			}
		}
	}
	return flashing
}

// back prepares a device that the app had: what the server knows of it is
// from there.
func (a *Agent) back(name, totals string) {
	for _, c := range a.cameras {
		if c.dev.Name == name {
			c.mu.Lock()
			c.told = nil
			c.mu.Unlock()
		}
	}
	ps := a.polls[name]
	if ps == nil {
		return
	}
	a.mu.Lock()
	for k, v := range ps.told {
		if _, newer := ps.attrs[k]; !newer {
			ps.attrs[k] = v
		}
	}
	if ps.told != nil {
		ps.told = map[string][]byte{}
	}
	a.mu.Unlock()
	if ps.counters != nil && exists(totals) {
		a.copyTotals(totals, ps.counters.path)
		if c, err := openCounters(a.cfg.DataDir, name); err != nil {
			a.log.Error("could not read the totals", "device", name, "err", err)
		} else {
			ps.counters = c
			os.Remove(totals)
		}
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func (a *Agent) copyTotals(from, to string) {
	b, err := os.ReadFile(from)
	if err == nil {
		err = saveFile(to, b)
	}
	if err != nil && !os.IsNotExist(err) {
		a.log.Warn("could not take over the totals", "from", from, "err", err)
	}
}
