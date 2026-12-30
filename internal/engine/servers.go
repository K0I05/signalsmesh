package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

// Every server runs the same loops. Each loop takes work that is due and
// that no other server has (see store.Work), does it, and says when it is due
// again. So the work spreads by itself: a server that is busy takes less, one
// that joins takes its share from the next moment on, and what a server had
// when it stopped is taken by the others.

const (
	aliveEvery  = 2 * time.Second // how often a server says that it is there
	flowSlots   = 4               // flows at once per server
	ruleSlots   = 2               // groups of alarm rules at once per server
	ruleGroup   = 8               // rules in a group
	jobSlots    = 2
	noticeSlots = 8
	signalParts = 8 // the signals are divided into this many jobs
	reportParts = 4 // and the reports
	roadParts   = 4 // and the road forecasts
	fleetParts  = 4 // and the vehicles
	alertParts  = 4 // and the warnings of systems
	// clockTolerance is how far a server's clock may be off before it warns.
	// Windows close by the clock of the server that works them out.
	clockTolerance = 2 * time.Second
	// settleWait is how long a flow waits for flows whose results it reads.
	settleWait = time.Minute
	// listenWait is how long silence raises no alarm after this server
	// started or was away. Devices need that long to connect again and send
	// what they kept.
	listenWait = 2 * time.Minute
	// awayAfter is how long this server may not have been heard of before it
	// counts as away: the computer was in standby, or the database was gone.
	awayAfter = 30 * time.Second
)

// membership is what the loops need to know about the servers.
type membership struct {
	id      atomic.Int64 // of this server; 0 while it does not take part
	servers atomic.Int64 // how many take part
	// renew asks to join again under a new id. That frees what this server
	// may have by the database's word without doing it: work that could not be
	// given back, or whose taking was not confirmed.
	renew atomic.Bool
	// behind is set while many changes wait for calculations. The other work
	// then uses one slot of each kind, so that it does not hold them up.
	behind    atomic.Bool
	listening listening
}

// listening knows since when this server has been there without a break, so
// that time in which nobody listened is not taken for silence.
type listening struct {
	mu          sync.Mutex
	since, last time.Time
}

// beat says that the server is there. Times are compared by the wall clock:
// the monotonic one may stand still while the computer is in standby.
func (l *listening) beat(now time.Time) {
	now = now.Round(0)
	l.mu.Lock()
	defer l.mu.Unlock()
	// A clock that was set back starts over too, or the wait could be long.
	if gap := now.Sub(l.last); gap < 0 || gap > awayAfter {
		if !l.last.IsZero() && gap > 0 {
			slog.Info("this server was away; alarms for silence wait until devices had time to connect", "away", gap.Round(time.Second), "wait", listenWait)
		}
		l.since = now
	}
	l.last = now
}

// long reports whether the server has been there long enough for silence to
// mean something. It notices a break by itself, as an alarm rule may run
// before the first beat after it. Without beats, outside Run, there is
// nothing to wait for.
func (l *listening) long(now time.Time) bool {
	now = now.Round(0)
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.last.IsZero() || now.Sub(l.last) <= awayAfter && now.Sub(l.since) >= listenWait
}

// Working reports whether this server takes part in running flows, alarms
// and the rest, and how many servers do.
func (e *Engine) Working() (bool, int) { return e.member.id.Load() != 0, int(e.member.servers.Load()) }

// Run does the engine's work, together with the other servers on the
// database, until ctx ends. It returns when this server has left them, so
// that they need not wait to notice.
func (e *Engine) Run(ctx context.Context, every time.Duration) {
	poll := min(max(every/10, 100*time.Millisecond), time.Second)
	var wg sync.WaitGroup
	wg.Go(func() { e.sync(ctx, every) })
	wg.Go(func() { e.loop(ctx, poll, flowSlots, 1, e.flowWork(every)) })
	wg.Go(func() { e.loop(ctx, poll, ruleSlots, ruleGroup, e.ruleWork(every)) })
	wg.Go(func() { e.loop(ctx, poll, jobSlots, 1, e.jobWork(every)) })
	wg.Go(func() { e.processLoop(ctx) })
	wg.Go(func() { e.runLoop(ctx) })
	wg.Go(func() { e.noticeLoop(ctx) })
	wg.Go(func() { e.callLoop(ctx) })
	e.takePart(ctx)
	wg.Wait()
}

// takePart keeps this server among those that take part.
func (e *Engine) takePart(ctx context.Context) {
	var m *store.Member
	waiting, warned := false, false
	name, _ := os.Hostname()
	name = fmt.Sprintf("%s:%d", name, os.Getpid())
	lose := func() {
		e.member.id.Store(0)
		// Not ctx, which may be over.
		bye, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		m.Leave(bye)
		m = nil
	}
	step := func() error {
		tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if m == nil {
			var err error
			if m, err = e.db.Join(tctx, name, e.Version); err != nil {
				return err
			}
			if m == nil {
				if !waiting {
					slog.Info("a server with an older version runs flows and alarms; this one takes part when that has stopped")
				}
				waiting = true
				return nil
			}
			waiting = false
			slog.Info("this server takes part in running flows and alarms", "server", m.ID)
		}
		ahead, err := m.Alive(tctx, time.Now)
		if err != nil {
			return err
		}
		if off := ahead.Abs() > clockTolerance; off != warned {
			if warned = off; off {
				slog.Warn("this server's clock differs from the database's; windows of flows close by this clock", "ahead", ahead.Round(time.Millisecond))
			}
		}
		left, gone, err := e.db.DropGoneServers(tctx, e.Now().UTC())
		if err != nil {
			return err
		}
		for _, g := range gone {
			slog.Warn("a server is gone; the others go on with its work", "server", g)
		}
		e.member.servers.Store(int64(left))
		e.member.listening.beat(e.Now())
		e.member.id.Store(m.ID)
		return nil
	}
	for ctx.Err() == nil {
		if e.member.renew.Swap(false) && m != nil {
			lose()
		}
		if err := step(); err != nil && ctx.Err() == nil {
			slog.Error("this server does not take part for now", "err", err)
			if m != nil {
				lose()
			}
		}
		pause(ctx, aliveEvery)
	}
	if m != nil {
		lose()
	}
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// jobs are what the install needs done besides flows, rules and the queue.
func jobs() []string {
	out := []string{"rollouts", "incidents", "shelves", "cleanup", "roadweather", "radar", "weatheralerts", "feeds", "fetches", "roadservice", "workzones", "waterings"}
	for i := range signalParts {
		out = append(out, "signals/"+strconv.Itoa(i))
	}
	for i := range roadParts {
		out = append(out, "roads/"+strconv.Itoa(i))
	}
	for i := range roadParts {
		out = append(out, "stretches/"+strconv.Itoa(i), "winter/"+strconv.Itoa(i), "fields/"+strconv.Itoa(i), "buildings/"+strconv.Itoa(i), "floods/"+strconv.Itoa(i), "parkings/"+strconv.Itoa(i), "waste/"+strconv.Itoa(i))
	}
	for i := range fleetParts {
		out = append(out, "vehicles/"+strconv.Itoa(i))
	}
	for i := range alertParts {
		out = append(out, "warnings/"+strconv.Itoa(i))
	}
	for i := range reportParts {
		out = append(out, "reports/"+strconv.Itoa(i))
	}
	return out
}

// sync keeps the list of work up to date with what people set up.
func (e *Engine) sync(ctx context.Context, every time.Duration) {
	for ctx.Err() == nil {
		if e.member.id.Load() != 0 {
			if err := e.db.SyncWork(ctx, e.Now().UTC(), jobs()); err != nil && ctx.Err() == nil {
				slog.Error("work not listed", "err", err)
			}
		} else {
			pause(ctx, 100*time.Millisecond)
			continue
		}
		pause(ctx, every)
	}
}

// worker takes up to limit pieces of work and returns them with what does
// them.
type worker struct {
	kind string
	do   func(ctx context.Context, ws []store.Work)
}

// loop has work done in some slots at once, each with up to group pieces.
func (e *Engine) loop(ctx context.Context, poll time.Duration, slots, group int, w worker) {
	free := make(chan struct{}, slots)
	var wg sync.WaitGroup
	defer wg.Wait()
	for ctx.Err() == nil {
		n := 0
		// Wait for a free slot before taking work, so that nothing waits here
		// that another server could do.
		select {
		case free <- struct{}{}:
		case <-ctx.Done():
			return
		}
		giveWay := e.member.behind.Load() && len(free) > 1
		if me := e.member.id.Load(); me != 0 && !giveWay {
			ws, err := e.db.TakeWork(ctx, me, w.kind, e.Now().UTC(), group)
			if err != nil && ctx.Err() == nil {
				slog.Error("work not taken", "kind", w.kind, "err", err)
				e.member.renew.Store(true) // it may be ours without us knowing
			}
			if n = len(ws); n > 0 {
				wg.Go(func() {
					defer func() { <-free }()
					w.do(ctx, ws)
				})
				continue
			}
		}
		<-free
		pause(ctx, poll)
	}
}

// finish gives work back.
func (e *Engine) finish(ctx context.Context, due time.Time, ws ...store.Work) {
	if err := e.db.FinishWork(ctx, due, ws...); err != nil && ctx.Err() == nil {
		slog.Error("work not given back", "kind", ws[0].Kind, "err", err)
		e.member.renew.Store(true)
	}
}

// taken reports whether err only means that another server does this now.
func taken(err error) bool { return errors.Is(err, store.ErrTaken) }

func (e *Engine) flowWork(every time.Duration) worker {
	return worker{store.WorkFlow, func(ctx context.Context, ws []store.Work) {
		w := ws[0]
		flows, err := e.db.FlowsByID(ctx, []string{w.ID})
		if err == nil && len(flows) == 1 {
			err = e.runFlow(store.WithWork(ctx, w), flows[0], w, every, false)
		} else {
			e.finish(ctx, e.Now().UTC().Add(every), w) // switched off, or not read
		}
		if err != nil && !taken(err) && ctx.Err() == nil {
			slog.Warn("flow run failed", "flow", w.ID, "err", err)
		}
	}}
}

func (e *Engine) ruleWork(every time.Duration) worker {
	return worker{store.WorkRule, func(ctx context.Context, ws []store.Work) {
		due := e.Now().UTC().Add(every)
		ids := make([]string, len(ws))
		for i, w := range ws {
			ids[i] = w.ID
		}
		rules, err := e.db.AlarmRulesByID(ctx, ids)
		if err != nil && ctx.Err() == nil {
			slog.Error("alarm rules not loaded", "err", err)
		}
		for _, r := range rules {
			w := ws[slices.Index(ids, r.ID)]
			if err := e.RunAlarmRule(store.WithWork(ctx, w), r); err != nil && !taken(err) && ctx.Err() == nil {
				slog.Warn("alarm rule failed", "rule", r.ID, "err", err)
			}
		}
		e.finish(ctx, due, ws...)
	}}
}

func (e *Engine) jobWork(every time.Duration) worker {
	return worker{store.WorkJob, func(ctx context.Context, ws []store.Work) {
		w := ws[0]
		began := e.Now().UTC()
		if err := e.job(store.WithWork(ctx, w), w.ID); err != nil && !taken(err) && ctx.Err() == nil {
			slog.Error("engine job failed", "job", w.ID, "err", err)
		} else if err == nil && w.ID == "cleanup" {
			began = began.Add(time.Hour - every)
		} else if w.ID == "roadweather" {
			began = began.Add(max(weatherEvery-every, 0))
		} else if w.ID == "roadservice" {
			began = began.Add(max(serviceEvery-every, 0))
		}
		e.finish(ctx, began.Add(every), w)
	}}
}

func (e *Engine) job(ctx context.Context, name string) error {
	switch name {
	case "rollouts":
		return e.RunRollouts(ctx)
	case "incidents":
		return e.db.KeepUp(ctx, e.Now().UTC(), Unattended)
	case "shelves":
		return e.EndShelves(ctx)
	case "cleanup":
		return e.cleanUp(ctx)
	case "roadweather":
		return e.runWeather(ctx)
	case "waterings":
		return e.runWaterings(ctx)
	case "roadservice":
		return e.runRoadService(ctx)
	case "feeds":
		return e.RunFeeds(ctx)
	case "fetches":
		return e.RunFetches(ctx)
	case "radar":
		return e.RunRadar(ctx)
	case "weatheralerts":
		return e.RunWeatherAlerts(ctx)
	case "workzones":
		return e.RunWorkZones(ctx)
	}
	var part int
	if _, err := fmt.Sscanf(name, "signals/%d", &part); err == nil {
		return e.runSignals(ctx, part, signalParts)
	}
	if _, err := fmt.Sscanf(name, "roads/%d", &part); err == nil {
		return e.runRoads(ctx, part, roadParts)
	}
	if _, err := fmt.Sscanf(name, "stretches/%d", &part); err == nil {
		return e.runLines(ctx, part, roadParts)
	}
	if _, err := fmt.Sscanf(name, "winter/%d", &part); err == nil {
		return e.runWinter(ctx, part, roadParts)
	}
	if _, err := fmt.Sscanf(name, "fields/%d", &part); err == nil {
		return e.runFields(ctx, part, roadParts)
	}
	if _, err := fmt.Sscanf(name, "buildings/%d", &part); err == nil {
		return e.runBuildings(ctx, part, roadParts)
	}
	if _, err := fmt.Sscanf(name, "waste/%d", &part); err == nil {
		return e.runWaste(ctx, part, roadParts)
	}
	if _, err := fmt.Sscanf(name, "parkings/%d", &part); err == nil {
		return e.runParkings(ctx, part, roadParts)
	}
	if _, err := fmt.Sscanf(name, "floods/%d", &part); err == nil {
		return e.runFloods(ctx, part, roadParts)
	}
	if _, err := fmt.Sscanf(name, "vehicles/%d", &part); err == nil {
		return e.runVehicles(ctx, part, fleetParts)
	}
	if _, err := fmt.Sscanf(name, "warnings/%d", &part); err == nil {
		return e.runWarnings(ctx, part, alertParts)
	}
	if _, err := fmt.Sscanf(name, "reports/%d", &part); err == nil {
		return e.runReports(ctx, part, reportParts)
	}
	return nil // of a newer version, which does it
}

func (e *Engine) cleanUp(ctx context.Context) error {
	now := e.Now()
	if err := e.db.PruneRuns(ctx, now.Add(-runRetention)); err != nil {
		return err
	}
	if n, err := e.db.PruneImages(ctx, now, e.KeepImages); err != nil {
		return err
	} else if n > 0 {
		slog.Info("old pictures deleted", "count", n)
	}
	if err := e.db.PruneAlerts(ctx, now.Add(-alertKeep)); err != nil {
		return err
	}
	if err := e.db.DropOldZones(ctx, now.Add(-zoneAge), now.Add(-24*time.Hour)); err != nil {
		return err
	}
	if err := e.db.PruneRoadForecasts(ctx, now); err != nil {
		return err
	}
	if err := e.db.PruneCallRuns(ctx, now.Add(-callsKept)); err != nil {
		return err
	}
	if err := e.db.PruneBuildings(ctx, now); err != nil {
		return err
	}
	if err := e.db.PruneParkings(ctx, now); err != nil {
		return err
	}
	if err := e.db.PruneWaste(ctx, now); err != nil {
		return err
	}
	if err := e.db.PruneFloods(ctx, now); err != nil {
		return err
	}
	if err := e.db.PruneFields(ctx, now); err != nil {
		return err
	}
	return e.db.PruneSignalEvents(ctx, now, e.KeepSignals)
}

// takeFlow takes a flow that a person wants to run now, waiting for a run
// that is going on.
func (e *Engine) takeFlow(ctx context.Context, id string) (store.Work, error) {
	for began := time.Now(); ; {
		w, err := e.db.TakeOne(ctx, e.member.id.Load(), store.WorkFlow, id, e.Now().UTC())
		if !taken(err) {
			return w, err
		}
		if time.Since(began) > 10*time.Second {
			return w, errors.New("this flow is running already")
		}
		pause(ctx, 100*time.Millisecond)
		if ctx.Err() != nil {
			return w, ctx.Err()
		}
	}
}

// share is how many of n parts this server should take so that every server
// gets some.
func (e *Engine) share(n int) int {
	return int(math.Ceil(float64(n) / float64(max(1, e.member.servers.Load()))))
}
