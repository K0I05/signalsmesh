package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/expr"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	queueBatch   = 500
	queueWorkers = 8
	queueIdle    = 500 * time.Millisecond
	queueBehind  = 100 // live changes in one batch that make other work give way
	// automationMaxLag is how old data may be and still start automations:
	// a device catching up after an outage must not send last night's alerts.
	automationMaxLag = time.Hour
)

// rollupLease is how long a group result may take before another server
// works it out again.
const rollupLease = 30 * time.Second

// queueBuckets is how many buckets the queue has (see migration 19).
const queueBuckets = 64

// processLoop works through the queue. The changes of one device are always
// in the same bucket, and one server at a time has a bucket, so that they are
// handled in order.
func (e *Engine) processLoop(ctx context.Context) {
	for ctx.Err() == nil {
		n := 0
		if e.member.id.Load() != 0 {
			var err error
			if n, err = e.ProcessQueue(ctx); err != nil && ctx.Err() == nil {
				slog.Error("processing failed", "err", err)
				n = 0
			}
		}
		if n == 0 {
			pause(ctx, queueIdle)
		}
	}
}

// batch holds what one pass over the queue has looked up.
type batch struct {
	e       *Engine
	now     time.Time
	parents map[string]string
	calcs   []*calculation
	autos   []*automation

	mu       sync.Mutex
	res      map[string]*model.Resource // nil when deleted
	trees    map[string][]string
	labelled map[string][]model.Resource
	stats    map[string]*runStats
}

type runStats struct {
	kind store.ProcessorKind
	n    int
	err  string
}

func (e *Engine) newBatch(ctx context.Context) (*batch, error) {
	b := &batch{e: e, now: e.Now().UTC(), res: map[string]*model.Resource{}, trees: map[string][]string{},
		labelled: map[string][]model.Resource{}, stats: map[string]*runStats{}}
	var err error
	if b.parents, err = e.db.WorkspaceParents(ctx); err != nil {
		return nil, err
	}
	calcs, err := e.db.EnabledProcessors(ctx, store.Calculations)
	if err != nil {
		return nil, err
	}
	for _, p := range calcs {
		c, err := CompileCalc(p.Spec)
		if err != nil {
			b.count(store.Calculations, p.ID, 0, err)
			continue
		}
		c.Processor = p
		if c.spec.Kind == CalcQuality {
			continue // these ran before the values came here
		}
		b.calcs = append(b.calcs, c)
	}
	autos, err := e.db.EnabledProcessors(ctx, store.Automations)
	if err != nil {
		return nil, err
	}
	for _, p := range autos {
		a, err := CompileAutomation(p.Spec)
		if err != nil {
			b.count(store.Automations, p.ID, 0, err)
			continue
		}
		a.Processor = p
		b.autos = append(b.autos, a)
	}
	return b, nil
}

func (b *batch) count(kind store.ProcessorKind, id string, n int, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.stats[id]
	if s == nil {
		s = &runStats{kind: kind}
		b.stats[id] = s
	}
	s.n += n
	if err != nil {
		s.err = err.Error()
	}
}

func (b *batch) flushStats(ctx context.Context) error {
	for id, s := range b.stats {
		if err := b.e.db.CountRuns(ctx, s.kind, id, s.n, b.now, s.err); err != nil {
			return err
		}
	}
	return nil
}

func (b *batch) resource(ctx context.Context, id string) (*model.Resource, error) {
	b.mu.Lock()
	r, ok := b.res[id]
	b.mu.Unlock()
	if ok {
		return r, nil
	}
	got, err := b.e.db.GetResource(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		r = nil
	} else if err != nil {
		return nil, err
	} else {
		r = &got
	}
	b.mu.Lock()
	b.res[id] = r
	b.mu.Unlock()
	return r, nil
}

// inWorkspace reports whether owner is ws or one of its child workspaces.
func (b *batch) inWorkspace(owner, ws string) bool {
	return slices.Contains(access.Ancestors(owner, func(c string) (string, bool) { p, ok := b.parents[c]; return p, ok }), ws)
}

func (b *batch) tree(ws string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t, ok := b.trees[ws]; ok {
		return t
	}
	t := []string{ws}
	for i := 0; i < len(t); i++ {
		for child, parent := range b.parents {
			if parent == t[i] && !slices.Contains(t, child) {
				t = append(t, child)
			}
		}
	}
	b.trees[ws] = t
	return t
}

// find lists resources of a kind with labels in ws and its children.
func (b *batch) find(ctx context.Context, ws, kind string, labels map[string]string) ([]model.Resource, error) {
	lj, _ := json.Marshal(labels)
	key := ws + "/" + kind + "/" + string(lj)
	b.mu.Lock()
	rs, ok := b.labelled[key]
	b.mu.Unlock()
	if ok {
		return rs, nil
	}
	rs, err := b.e.db.Labelled(ctx, b.tree(ws), model.Kind(kind), labels)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.labelled[key] = rs
	b.mu.Unlock()
	return rs, nil
}

// targets resolves t as seen from r. A nil target is r itself.
func (b *batch) targets(ctx context.Context, ws string, t *Target, r *model.Resource) ([]model.Resource, error) {
	if t == nil {
		return []model.Resource{*r}, nil
	}
	if t.ResourceID != "" {
		x, err := b.resource(ctx, t.ResourceID)
		if err != nil || x == nil || !b.inWorkspace(x.OwnerWorkspace, ws) {
			return nil, err
		}
		return []model.Resource{*x}, nil
	}
	if len(t.ResourceIDs) > 0 {
		var out []model.Resource
		for _, id := range t.ResourceIDs {
			x, err := b.resource(ctx, id)
			if err != nil {
				return nil, err
			}
			if x != nil && b.inWorkspace(x.OwnerWorkspace, ws) {
				out = append(out, *x)
			}
		}
		return out, nil
	}
	v, ok := r.Labels[t.Label]
	if !ok {
		return nil, nil
	}
	labels := map[string]string{}
	for k, x := range t.Labels {
		labels[k] = x
	}
	labels[t.Label] = v
	return b.find(ctx, ws, t.Kind, labels)
}

// ProcessQueue handles one batch of queued changes and due rollups, and
// returns how many there were. Changes of different devices are handled
// side by side, those of one device in order.
func (e *Engine) ProcessQueue(ctx context.Context) (int, error) {
	buckets, err := e.db.TakeBuckets(ctx, e.member.id.Load(), e.share(queueBuckets))
	if err != nil {
		e.member.renew.Store(true)
		return 0, err
	}
	var items []store.QueueItem
	if len(buckets) > 0 {
		defer func() { e.finish(ctx, e.Now().UTC(), buckets...) }()
		if items, err = e.db.QueuedIn(ctx, buckets, max(1, queueBatch/len(buckets))); err != nil {
			return 0, err
		}
	}
	live := 0
	for _, it := range items {
		if !it.Trail.Backfill {
			live++
		}
	}
	e.member.behind.Store(live >= queueBehind)
	work := map[int]store.Work{}
	for _, w := range buckets {
		n, _ := strconv.Atoi(w.ID)
		work[n] = w
	}
	rollups, err := e.db.TakeRollups(ctx, e.Now().UTC(), rollupLease, e.share(queueBatch))
	if err != nil || len(items)+len(rollups) == 0 {
		return 0, err
	}
	b, err := e.newBatch(ctx)
	if err != nil {
		return 0, err
	}
	groups := map[string][]store.QueueItem{}
	for _, it := range items {
		groups[it.ResourceID] = append(groups[it.ResourceID], it)
	}
	var mu sync.Mutex
	done, failed := map[int][]int64{}, map[int][]int64{} // by bucket
	finished := 0
	var wg sync.WaitGroup
	slots := make(chan struct{}, queueWorkers)
	for _, g := range groups {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			ctx := store.WithWork(ctx, work[g[0].Bucket])
			for _, it := range g {
				err := b.item(ctx, it)
				if taken(err) {
					return // the server that has them now goes on
				}
				mu.Lock()
				if err != nil {
					if !store.Unavailable(err) { // the change is not to blame for that
						failed[it.Bucket] = append(failed[it.Bucket], it.ID)
					}
				} else {
					done[it.Bucket] = append(done[it.Bucket], it.ID)
					finished++
				}
				mu.Unlock()
				if err != nil && ctx.Err() == nil {
					slog.Warn("change not processed", "resource", it.ResourceID, "attempt", it.Attempts+1, "err", err)
				}
				if err != nil {
					return // the device's later changes wait for this one
				}
			}
		}()
	}
	for _, r := range rollups {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			if err := b.rollup(ctx, r); err != nil && ctx.Err() == nil {
				slog.Warn("rollup failed", "calculation", r.CalculationID, "err", err)
				b.count(store.Calculations, r.CalculationID, 0, err)
				_ = e.db.MarkRollup(ctx, r.CalculationID, r.TargetID, 10*time.Second, b.now, r.Trail)
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return 0, err // nothing is marked done or failed; it runs again after a restart
	}
	// A bucket that was taken over meanwhile stays as it is.
	if err := e.db.FinishQueued(ctx, buckets, done, failed); err != nil {
		return 0, err
	}
	if err := e.db.FinishRollups(ctx, rollups); err != nil {
		return 0, err
	}
	// Failed changes alone do not count, so the loop pauses before a retry.
	return finished + len(rollups), b.flushStats(ctx)
}

// item runs every calculation and automation that a change starts. Only
// database problems are returned; mistakes in expressions are noted on the
// calculation.
func (b *batch) item(ctx context.Context, it store.QueueItem) error {
	r, err := b.resource(ctx, it.ResourceID)
	if err != nil || r == nil {
		return err
	}
	for _, c := range b.calcs {
		if it.Kind == "alarm" || (it.OnlyID != "" && it.OnlyID != c.ID) || slices.Contains(it.Trail.IDs, c.ID) ||
			!c.spec.Source.matches(*r) || !overlaps(it.Values, c.triggers(it.Kind)) || !b.inWorkspace(r.OwnerWorkspace, c.WorkspaceID) {
			continue
		}
		if err := b.calculate(ctx, c, r, it); err != nil {
			return err
		}
	}
	if it.OnlyID != "" || it.Trail.Backfill || b.now.Sub(it.TS) > automationMaxLag {
		return nil
	}
	for _, a := range b.autos {
		starts, ends := a.startsOn(it), it.Kind != "alarm" && overlaps(it.Values, a.ends)
		if slices.Contains(it.Trail.IDs, a.ID) || !a.spec.Source.matches(*r) || !starts && !ends ||
			!b.inWorkspace(r.OwnerWorkspace, a.WorkspaceID) {
			continue
		}
		if ends {
			if err := b.endLive(ctx, a, r, it); err != nil {
				return err
			}
		}
		if !starts {
			continue
		}
		if err := b.consider(ctx, a, r, it); err != nil {
			return err
		}
	}
	return nil
}

func overlaps(vals map[string]any, names []string) bool {
	for _, n := range names {
		if _, ok := vals[n]; ok {
			return true
		}
	}
	return false
}

func (a *automation) startsOn(it store.QueueItem) bool {
	switch it.Kind {
	case "alarm":
		return a.spec.On == OnAlarm
	case "attributes":
		return a.spec.On == OnData && overlaps(it.Values, a.attrs)
	}
	return a.spec.On == OnData && overlaps(it.Values, a.streams)
}

// evalError is a mistake in an expression, as opposed to a failing database.
type evalError struct{ error }

func evalErr(where string, err error) error {
	return evalError{fmt.Errorf("%s: %w", where, err)}
}

// fresh is the values that just arrived, and which of them are suspect.
type fresh struct {
	values  map[string]any
	suspect []string
}

func freshOf(it store.QueueItem) fresh {
	if it.Kind != "data" {
		return fresh{}
	}
	return fresh{it.Values, it.Suspect}
}

// doubt is the name under which env tells that an input is suspect. It is
// not a name that expressions can use.
const doubt = "?suspect"

func doubtful(env map[string]any) bool { return env[doubt] == true }

// env builds the variables for r at time ts. fresh holds the values that
// just arrived. only limits which inputs are read; nil reads all.
func (b *batch) env(ctx context.Context, ws string, r *model.Resource, ts time.Time, fresh fresh, inputs map[string]Input, only []string) (map[string]any, error) {
	env := map[string]any{"ts": float64(ts.UnixMilli()), "device": deviceVar(r), doubt: false}
	for name, in := range inputs {
		if only != nil && !slices.Contains(only, name) {
			continue
		}
		v, suspect, err := b.input(ctx, ws, r, ts, fresh, in)
		if err != nil {
			return nil, err
		}
		if suspect {
			env[doubt] = true
		}
		if v == nil {
			v = in.Default
		}
		env[name] = v
	}
	return env, nil
}

func deviceVar(r *model.Resource) map[string]any {
	labels := map[string]any{}
	for k, v := range r.Labels {
		labels[k] = v
	}
	return map[string]any{"id": r.ID, "name": r.Name, "labels": labels}
}

// input reads one input, and tells whether it is suspect. One that is bad
// counts as missing.
func (b *batch) input(ctx context.Context, ws string, r *model.Resource, ts time.Time, fresh fresh, in Input) (any, bool, error) {
	id := r.ID
	if in.From != nil {
		rs, err := b.targets(ctx, ws, in.From, r)
		if err != nil || len(rs) == 0 {
			return nil, false, err
		}
		id = rs[0].ID
	}
	if in.Attribute != "" {
		attrs, err := b.e.db.AttributesOf(ctx, []string{id}, []string{in.Attribute})
		if err != nil {
			return nil, false, err
		}
		return attrValue(attrs[id][in.Scope+"/"+in.Attribute].Value), false, nil
	}
	if in.Window != 0 {
		limit := in.Max
		if limit == 0 {
			limit = maxWindowPoints
		}
		pts, err := b.e.db.RecentPoints(ctx, id, in.Stream, ts.Add(-in.Window.D()), ts, limit)
		if err != nil || len(pts) == 0 {
			return nil, false, err
		}
		out := make(expr.Series, len(pts))
		for i, p := range pts {
			out[i] = expr.Point{TS: p.TS, Value: p.Value()}
		}
		return out, slices.ContainsFunc(pts, store.RawPoint.Suspect), nil
	}
	if id == r.ID {
		if v, ok := fresh.values[in.Stream]; ok {
			return v, slices.Contains(fresh.suspect, in.Stream), nil
		}
	}
	p, err := b.e.db.ValueAt(ctx, id, in.Stream, ts)
	if err != nil || p == nil || (in.MaxAge != 0 && ts.Sub(p.TS) > in.MaxAge.D()) {
		return nil, false, err
	}
	return p.Value(), p.Suspect(), nil
}

func attrValue(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	_ = json.Unmarshal(raw, &v)
	return v
}

// results are values to write: streams, and attributes by scope.
type results struct {
	streams map[string]any
	attrs   map[string]map[string]any
	suspect bool // worked out from suspect readings
}

func (o *results) add(out Output, v any) error {
	switch x := v.(type) {
	case nil:
		return nil // nothing to report
	case expr.Series:
		return errors.New("the result is a list; use a function such as avg() or last()")
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
	}
	if out.Stream != "" {
		if o.streams == nil {
			o.streams = map[string]any{}
		}
		o.streams[out.Stream] = v
		return nil
	}
	if o.attrs == nil {
		o.attrs = map[string]map[string]any{}
	}
	if o.attrs[out.Scope] == nil {
		o.attrs[out.Scope] = map[string]any{}
	}
	o.attrs[out.Scope][out.Attribute] = v
	return nil
}

// write stores results on each target. Attributes that already have the
// value are left alone, so shared ones are not sent to devices again.
func (e *Engine) write(ctx context.Context, targets []model.Resource, ts time.Time, o results) error {
	if o.suspect {
		ctx = store.WithSuspect(ctx)
	}
	for _, t := range targets {
		if len(o.streams) > 0 {
			if err := e.db.WritePoints(ctx, t.ID, ts, o.streams); err != nil {
				return err
			}
		}
		for scope, vals := range o.attrs {
			have, err := e.db.AttributeMap(ctx, t.ID, scope)
			if err != nil {
				return err
			}
			set := map[string]json.RawMessage{}
			for k, v := range vals {
				raw, _ := json.Marshal(v)
				if old, ok := have[k]; ok && jsonEqual(old, raw) {
					continue
				}
				set[k] = raw
			}
			err = e.db.SetAttributes(ctx, t.ID, scope, set)
			var inv *store.InvalidError
			if errors.As(err, &inv) {
				return evalError{fmt.Errorf("%s: %s", t.Name, inv.Msg)}
			} else if store.IsBlocked(err) {
				return evalError{err}
			} else if err != nil {
				return err
			}
		}
	}
	return nil
}

func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return string(ja) == string(jb)
}

// calculate runs one calculation for one change.
func (b *batch) calculate(ctx context.Context, c *calculation, r *model.Resource, it store.QueueItem) error {
	trail := store.Trail{IDs: append(slices.Clone(it.Trail.IDs), c.ID), Backfill: it.Trail.Backfill}
	if c.spec.Kind == CalcRollup {
		if it.Trail.Backfill {
			return nil // rollups are about now
		}
		targets, err := b.targets(ctx, c.WorkspaceID, c.spec.To, r)
		if err != nil {
			return err
		}
		for _, t := range targets {
			err := b.e.db.MarkRollup(ctx, c.ID, t.ID, c.spec.Every.D(), b.now, trail.IDs)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		return nil
	}
	fresh := freshOf(it)
	var o results
	var err error
	switch c.spec.Kind {
	case CalcGeofence:
		o, _, err = b.geofence(ctx, c, r, it.TS, fresh)
	case CalcLevels:
		if it.Kind != "data" || it.Trail.Backfill {
			return nil // levels are about now, and follow what is measured
		}
		err = b.levels(ctx, c, r, it, fresh, trail)
	default:
		o, _, err = b.expressions(ctx, c, r, it.TS, fresh)
	}
	if err == nil && c.spec.Kind != CalcLevels {
		if it.Trail.Backfill {
			o.attrs = nil // attributes describe the present
		}
		var targets []model.Resource
		if targets, err = b.targets(ctx, c.WorkspaceID, c.spec.To, r); err == nil {
			err = b.e.write(store.WithTrail(ctx, trail), targets, it.TS, o)
		}
	}
	var bad evalError
	if err != nil && !errors.As(err, &bad) {
		return err
	}
	if err != nil {
		err = fmt.Errorf("%s: %w", r.Name, err)
	}
	b.count(store.Calculations, c.ID, 1, err)
	return nil
}

func (b *batch) expressions(ctx context.Context, c *calculation, r *model.Resource, ts time.Time, fresh fresh) (results, map[string]any, error) {
	var o results
	env, err := b.env(ctx, c.WorkspaceID, r, ts, fresh, c.inputs, nil)
	if err != nil {
		return o, nil, err
	}
	o.suspect = doubtful(env)
	if c.when != nil {
		v, err := c.when.Eval(env)
		if err != nil {
			return o, env, evalErr("when", err)
		}
		if !expr.Truthy(v) {
			return o, env, nil
		}
	}
	for i, out := range c.spec.Outputs {
		v, err := c.outputs[i].Eval(env)
		if err == nil {
			err = o.add(out, v)
		}
		if err != nil {
			return results{}, env, evalErr(out.name(), err)
		}
		if _, taken := c.inputs[out.name()]; !taken && !slices.Contains(reserved, out.name()) {
			env[out.name()] = v
		}
	}
	return o, env, nil
}

func (b *batch) geofence(ctx context.Context, c *calculation, r *model.Resource, ts time.Time, fresh fresh) (results, map[string]any, error) {
	var o results
	pos := c.spec.Position
	env, err := b.env(ctx, c.WorkspaceID, r, ts, fresh, map[string]Input{pos.Lat: {Stream: pos.Lat}, pos.Lon: {Stream: pos.Lon}}, nil)
	if err != nil {
		return o, nil, err
	}
	o.suspect = doubtful(env)
	lat, ok1 := env[pos.Lat].(float64)
	lon, ok2 := env[pos.Lon].(float64)
	if !ok1 || !ok2 || !goodPoint(lat, lon) {
		return o, env, nil
	}
	for _, z := range c.spec.Zones {
		shapes := z.Shapes
		if z.Attribute != "" {
			holders, err := b.targets(ctx, c.WorkspaceID, z.From, r)
			if err != nil {
				return o, env, err
			}
			ids := make([]string, len(holders))
			for i, h := range holders {
				ids[i] = h.ID
			}
			attrs, err := b.e.db.AttributesOf(ctx, ids, []string{z.Attribute})
			if err != nil {
				return o, env, err
			}
			for _, h := range holders {
				a, ok := attrs[h.ID][store.ScopeServer+"/"+z.Attribute]
				if !ok {
					continue
				}
				more, err := ParseShapes(a.Value)
				if err != nil {
					return o, env, evalErr(fmt.Sprintf("zone %s: attribute %s of %s", z.Name, z.Attribute, h.Name), err)
				}
				shapes = append(shapes, more...)
			}
			if len(shapes) == 0 {
				continue // no zone here for this device
			}
		}
		inside := 0.0
		if slices.ContainsFunc(shapes, func(s Shape) bool { return s.Contains(lat, lon) }) {
			inside = 1
		}
		prev, err := b.e.db.ValueBefore(ctx, r.ID, z.Name+zoneInside, ts)
		if err != nil {
			return o, env, err
		}
		_ = o.add(Output{Stream: z.Name + zoneInside}, inside)
		if prev != nil && prev.Num != nil && *prev.Num != inside {
			event := "left"
			if inside == 1 {
				event = "entered"
			}
			_ = o.add(Output{Stream: z.Name + zoneEvent}, event)
		}
	}
	return o, env, nil
}

// rollup works out one group result from its members' latest values.
func (b *batch) rollup(ctx context.Context, due store.Rollup) error {
	i := slices.IndexFunc(b.calcs, func(c *calculation) bool { return c.ID == due.CalculationID })
	if i < 0 {
		return nil // switched off meanwhile
	}
	c := b.calcs[i]
	target, err := b.resource(ctx, due.TargetID)
	if err != nil || target == nil {
		return err
	}
	o, ts, _, err := b.combineMembers(ctx, c, target)
	if err == nil {
		err = b.e.write(store.WithTrail(ctx, store.Trail{IDs: due.Trail}), []model.Resource{*target}, ts, o)
	}
	var bad evalError
	if err != nil && !errors.As(err, &bad) {
		return err
	}
	if err != nil {
		err = fmt.Errorf("%s: %w", target.Name, err)
	}
	b.count(store.Calculations, c.ID, 1, err)
	return nil
}

func (b *batch) combineMembers(ctx context.Context, c *calculation, target *model.Resource) (results, time.Time, int, error) {
	var o results
	var members []model.Resource
	var err error
	if id := c.spec.Source.ResourceID; id != "" {
		var r *model.Resource
		if r, err = b.resource(ctx, id); r != nil {
			members = []model.Resource{*r}
		}
	} else {
		labels := map[string]string{}
		for k, v := range c.spec.Source.Labels {
			labels[k] = v
		}
		if l := c.spec.To.Label; l != "" {
			if want, ok := labels[l]; ok && want != target.Labels[l] {
				return o, b.now, 0, nil
			}
			labels[l] = target.Labels[l]
		}
		members, err = b.find(ctx, c.WorkspaceID, c.spec.Source.Kind, labels)
	}
	if err != nil {
		return o, b.now, 0, err
	}
	var streams, keys []string
	for _, in := range c.inputs {
		if in.Stream != "" {
			streams = append(streams, in.Stream)
		} else {
			keys = append(keys, in.Attribute)
		}
	}
	ids := make([]string, len(members))
	for i, m := range members {
		ids[i] = m.ID
	}
	latest, err := b.e.db.LatestOf(ctx, ids, streams)
	if err != nil {
		return o, b.now, 0, err
	}
	attrs := map[string]map[string]store.Attribute{}
	if len(keys) > 0 {
		if attrs, err = b.e.db.AttributesOf(ctx, ids, keys); err != nil {
			return o, b.now, 0, err
		}
	}
	vals := make([][]any, len(c.outputs))
	var newest time.Time
	used := 0
	for i := range members {
		m := &members[i]
		env := map[string]any{"ts": float64(b.now.UnixMilli()), "device": deviceVar(m)}
		doubts := false
		for name, in := range c.inputs {
			v := in.Default
			if in.Attribute != "" {
				if x := attrValue(attrs[m.ID][in.Scope+"/"+in.Attribute].Value); x != nil {
					v = x
				}
			} else if p, ok := latest[m.ID][in.Stream]; ok {
				if p.TS.After(newest) {
					newest = p.TS
				}
				if !p.Bad() && (in.MaxAge == 0 || b.now.Sub(p.TS) <= in.MaxAge.D()) {
					v = p.Value()
					doubts = doubts || p.Suspect()
				}
			}
			env[name] = v
		}
		if c.when != nil {
			v, err := c.when.Eval(env)
			if err != nil {
				return o, b.now, 0, evalErr("when: "+m.Name, err)
			}
			if !expr.Truthy(v) {
				continue
			}
		}
		used++
		o.suspect = o.suspect || doubts
		for j, p := range c.outputs {
			v, err := p.Eval(env)
			if err != nil {
				return o, b.now, 0, evalErr(c.spec.Outputs[j].name()+": "+m.Name, err)
			}
			if v != nil {
				vals[j] = append(vals[j], v)
			}
		}
	}
	// The result carries the time of the members' newest value. That counts
	// members the condition leaves out: when one of them stops counting,
	// the new result must not look older than the last one.
	if newest.IsZero() {
		newest = b.now
	}
	for j, out := range c.spec.Outputs {
		if err := o.add(out, combineValues(out.Fn, vals[j])); err != nil {
			return o, newest, used, evalErr(out.name(), err)
		}
	}
	return o, newest, used, nil
}

func combineValues(fn string, vals []any) any {
	switch fn {
	case "count":
		return float64(len(vals))
	case "distinct":
		seen := map[string]bool{}
		for _, v := range vals {
			seen[expr.Text(v)] = true
		}
		return float64(len(seen))
	}
	return expr.Call(fn, vals)
}

// maxBackfill is the most samples one backfill queues.
const maxBackfill = 1_000_000

// BackfillCalc queues the stored history of a calculation's sources since
// from, so its results are worked out for the past too.
func (e *Engine) BackfillCalc(ctx context.Context, ws, id string, from time.Time) (int64, error) {
	p, err := e.db.GetProcessor(ctx, store.Calculations, id)
	if err != nil {
		return 0, err
	}
	c, err := CompileCalc(p.Spec)
	if err != nil {
		return 0, &store.InvalidError{Msg: err.Error()}
	}
	streams := c.triggers("data")
	if c.spec.Kind == CalcRollup {
		return 0, &store.InvalidError{Msg: "a rollup uses latest values and has no history to work out; use a flow for past windows"}
	}
	if c.spec.Kind == CalcQuality {
		return 0, &store.InvalidError{Msg: "readings are checked as they arrive; try the checks to see what they make of past ones"}
	}
	if c.spec.Kind == CalcLevels {
		return 0, &store.InvalidError{Msg: "levels follow new readings and have no history to work out"}
	}
	if len(streams) == 0 {
		return 0, &store.InvalidError{Msg: "this calculation uses attributes only, which have no history"}
	}
	b, err := e.newLookup(ctx)
	if err != nil {
		return 0, err
	}
	var rs []model.Resource
	if rid := c.spec.Source.ResourceID; rid != "" {
		r, err := b.resource(ctx, rid)
		if err != nil {
			return 0, err
		}
		if r != nil && b.inWorkspace(r.OwnerWorkspace, ws) {
			rs = append(rs, *r)
		}
	} else if rs, err = b.find(ctx, ws, c.spec.Source.Kind, c.spec.Source.Labels); err != nil {
		return 0, err
	}
	ids := make([]string, len(rs))
	for i, r := range rs {
		ids[i] = r.ID
	}
	return e.db.QueueBackfill(ctx, id, ids, streams, from, maxBackfill)
}
