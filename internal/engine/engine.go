package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/feeds"
	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/nexrad"
	"github.com/K0I05/signalsmesh/internal/secrets"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/terrain"
	"github.com/K0I05/signalsmesh/internal/wxalert"
)

// Engine runs flows and alarm rules on a schedule.
type Engine struct {
	db          *store.Store
	Now         func() time.Time
	MaxWindows  int // windows computed per flow per run, bounds backfills
	Notify      Notifier
	Secrets     *secrets.Vault  // expands ${secret:NAME} in notifications; nil leaves references as they are
	Mail        Mailer          // sends scheduled reports
	AI          AI              // answers the AI step of automations; nil fails those steps
	Weather     *geomet.Client  // the public weather forecast and radar; nil for none
	Feeds       *feeds.Client   // public weather, road and tide stations; nil for none
	Alerts      *wxalert.Client // official weather alerts; nil for none
	Nexrad      *nexrad.Client  // radar pictures of the United States for maps; nil for none
	Terrain     *terrain.Client // how high places are, for road forecasts; nil for none
	PublicURL   string          // where the phone service reaches this server; empty if it cannot
	HTTP        *http.Client    // sends webhooks of automations and reads feeds of work zones; nil uses a client with a 15s timeout
	KeepImages  int             // days pictures of cameras without their own setting are kept; 0 is for good
	KeepSignals int             // days the logs of traffic signals are kept; 0 is for good
	Version     string          // shown to the other servers
	member      membership
	MailPerHour int // most emails of automations and reports a workspace sends in an hour; 0 is any number
	mailed      mailCount
	roads       roadNets
}

// DefaultKeepImages is how many days pictures are kept unless set otherwise.
const DefaultKeepImages = 30

// DefaultKeepSignals is how many days logs of traffic signals are kept unless set otherwise.
const DefaultKeepSignals = 90

// DefaultMailPerHour is how many emails a workspace may send unless set otherwise.
const DefaultMailPerHour = 1000

// New returns an engine using the wall clock.
func New(db *store.Store) *Engine {
	return &Engine{db: db, Now: time.Now, MaxWindows: 2000, KeepImages: DefaultKeepImages, KeepSignals: DefaultKeepSignals, MailPerHour: DefaultMailPerHour, Notify: &DefaultNotifier{}, Mail: SMTPMailer{}}
}

// RunOnce runs every enabled flow, one after another, then every enabled
// alarm rule, and then everything else that is due.
func (e *Engine) RunOnce(ctx context.Context) error {
	flows, err := e.db.EnabledFlows(ctx)
	if err != nil {
		return err
	}
	for _, f := range flows {
		w, err := e.takeFlow(ctx, f.ID)
		if err == nil {
			err = e.runFlow(store.WithWork(ctx, w), f, w, 0, false)
		}
		if err != nil {
			slog.Warn("flow run failed", "flow", f.ID, "err", err)
		}
	}
	// Before the alarms, so that those see the new values.
	if err := e.RunSignals(ctx); err != nil {
		return err
	}
	if err := e.RunRoads(ctx); err != nil {
		return err
	}
	if err := e.RunVehicles(ctx); err != nil {
		return err
	}
	if err := e.runWaterings(ctx); err != nil {
		return err
	}
	if err := e.RunRadar(ctx); err != nil {
		return err
	}
	if err := e.RunWeatherAlerts(ctx); err != nil {
		return err
	}
	if err := e.EndShelves(ctx); err != nil {
		return err
	}
	if err := e.RunAlarms(ctx); err != nil {
		return err
	}
	for _, name := range []string{"rollouts", "incidents", "workzones", "cleanup"} {
		if err := e.job(ctx, name); err != nil {
			return err
		}
	}
	return e.RunReports(ctx)
}

// DecodeFlowSpec parses and validates a stored spec, filling defaults.
func DecodeFlowSpec(raw json.RawMessage) (FlowSpec, error) {
	var s FlowSpec
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("invalid flow spec: %w", err)
	}
	return s, s.Validate()
}

// workspaceTree returns ws and all its descendants.
func (e *Engine) workspaceTree(ctx context.Context, ws string) ([]string, error) {
	parents, err := e.db.WorkspaceParents(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{ws}
	for i := 0; i < len(out); i++ {
		for child, parent := range parents {
			if parent == out[i] && !slices.Contains(out, child) {
				out = append(out, child)
			}
		}
	}
	return out, nil
}

// sources resolves the devices a flow or rule reads.
func (e *Engine) sources(ctx context.Context, ws, deviceID string, labels map[string]string) ([]model.Resource, error) {
	tree, err := e.workspaceTree(ctx, ws)
	if err != nil {
		return nil, err
	}
	if deviceID != "" {
		d, err := e.db.GetResource(ctx, deviceID)
		if err != nil || !slices.Contains(tree, d.OwnerWorkspace) {
			return nil, errors.New("source device not found in this workspace")
		}
		return []model.Resource{d}, nil
	}
	return e.db.ListDevices(ctx, store.DeviceFilter{Workspaces: tree, Labels: labels})
}

// source is a device a flow reads, with the earliest data it may see.
type source struct {
	model.Resource
	dataFrom time.Time
}

// flowSources resolves a flow's devices: its own (workspace tree) and,
// when the source asks for them, devices shared with the workspace.
func (e *Engine) flowSources(ctx context.Context, ws string, src FlowSource) ([]source, error) {
	var out []source
	own, err := e.sources(ctx, ws, src.DeviceID, src.Labels)
	if err != nil && !(src.Shared && src.DeviceID != "") {
		return nil, err
	}
	for _, d := range own {
		out = append(out, source{Resource: d})
	}
	if !src.Shared || (src.DeviceID != "" && len(out) > 0) {
		return out, nil
	}
	shared, err := e.SharedSources(ctx, ws, src.streams()...)
	if err != nil {
		return nil, err
	}
	for _, d := range shared {
		if src.DeviceID != "" && d.ID != src.DeviceID {
			continue
		}
		if src.DeviceID == "" && !labelsMatch(d.Labels, src.Labels) {
			continue
		}
		out = append(out, d)
	}
	if src.DeviceID != "" && len(out) == 0 {
		return nil, errors.New("source device is not in this workspace or shared with it")
	}
	return out, nil
}

func labelsMatch(have, want map[string]string) bool {
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

// SharedSources lists devices that other workspaces share with ws (or an
// ancestor of ws) with read_data on every one of streams, each with the
// earliest data the shares allow for all of them.
func (e *Engine) SharedSources(ctx context.Context, ws string, streams ...string) ([]source, error) {
	parents, err := e.db.WorkspaceParents(ctx)
	if err != nil {
		return nil, err
	}
	chain := access.Ancestors(ws, func(c string) (string, bool) { p, ok := parents[c]; return p, ok })
	p := access.Principal{Workspaces: chain}
	now := e.Now()
	grants, err := e.db.GrantsFor(ctx, p, "", now)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []source
	consider := func(d model.Resource) {
		if seen[d.ID] || d.Kind != model.KindDevice || slices.Contains(chain, d.OwnerWorkspace) {
			return
		}
		seen[d.ID] = true
		src := source{Resource: d}
		for _, stream := range streams {
			dec := access.Decide(p, access.Request{Resource: d, Permission: access.PermReadData, Stream: stream, Now: now}, nil, grants)
			if !dec.Allowed {
				return
			}
			if dec.DataFrom.After(src.dataFrom) {
				src.dataFrom = dec.DataFrom
			}
		}
		out = append(out, src)
	}
	for _, g := range grants {
		if g.ResourceID != "" {
			d, err := e.db.GetResource(ctx, g.ResourceID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			} else if err != nil {
				return nil, err
			}
			consider(d)
			continue
		}
		if g.Selector == nil || (g.Selector.Kind != "" && g.Selector.Kind != model.KindDevice) {
			continue
		}
		devs, err := e.db.ListDevices(ctx, store.DeviceFilter{Workspaces: []string{g.OwnerWorkspace}, Labels: g.Selector.Labels})
		if err != nil {
			return nil, err
		}
		for _, d := range devs {
			consider(d)
		}
	}
	return out, nil
}

func toSamples(raw []store.RawPoint) []Sample {
	out := make([]Sample, len(raw))
	for i, p := range raw {
		out[i] = rawSample(p)
	}
	return out
}

func rawSample(p store.RawPoint) Sample {
	s := Sample{TS: p.TS, Suspect: p.Suspect()}
	if p.Num != nil {
		s.Num, s.IsN = *p.Num, true
	} else if p.Txt != nil {
		s.Txt = *p.Txt
	}
	return s
}

// RunFlow computes every closed window since the flow's watermark, plus the
// windows still inside the grace period so late data is picked up. For flows
// with partial results it refreshes the window in progress too.
func (e *Engine) RunFlow(ctx context.Context, f store.Flow) error {
	w, err := e.takeFlow(ctx, f.ID)
	if err != nil {
		return err
	}
	// It may have run while this waited.
	if f, err = e.db.GetFlow(ctx, f.ID); err != nil {
		return err
	}
	return e.runFlow(store.WithWork(ctx, w), f, w, 0, true)
}

// runFlow runs a flow as work w, which ctx carries, and gives w back: due
// again after every, or sooner if there is more to do. With an interval, it
// lets flows whose results it reads finish first.
func (e *Engine) runFlow(ctx context.Context, f store.Flow, w store.Work, every time.Duration, force bool) error {
	now := e.Now().UTC()
	run := store.FlowRun{From: f.Watermark, At: now, Due: now.Add(every)}
	err := e.computeFlow(ctx, f, w, &run, every > 0, force)
	if taken(err) || ctx.Err() != nil {
		return err // another server goes on with it
	}
	if err != nil {
		run.Error, run.Watermark, run.Settled, run.Partial = err.Error(), nil, nil, nil
	}
	if ferr := e.db.FinishFlow(ctx, f.ID, run); ferr != nil {
		if !taken(ferr) {
			e.finish(ctx, run.Due, w)
		}
		return ferr
	}
	return err
}

func (e *Engine) computeFlow(ctx context.Context, f store.Flow, w store.Work, run *store.FlowRun, wait, force bool) error {
	now := run.At
	spec, err := DecodeFlowSpec(f.Spec)
	if err != nil {
		return err
	}
	win, err := newWindows(spec.Aggregate)
	if err != nil {
		return err // checked by DecodeFlowSpec
	}
	grace := spec.Aggregate.Grace.D()
	wm := win.start(f.CreatedAt)
	if f.Watermark != nil {
		wm = *f.Watermark
	}
	start := win.start(wm.Add(-grace))
	if win.calendar != "" && now.Sub(wm) > 2*grace+time.Minute {
		start = win.start(wm) // too long to read again on every run
	}
	due := win.start(now.Add(-grace))
	settled := now
	if wait && due.After(wm) {
		// There are new windows. If they read what another flow writes, they
		// may only go as far as that one has come.
		until, err := e.settledUntil(ctx, f, spec, now)
		if err != nil {
			return err
		}
		if !until.IsZero() && win.start(until.Add(-grace)).Before(due) {
			due, settled = win.start(until.Add(-grace)), until
			run.Due = now.Add(min(run.Due.Sub(now), time.Second))
		}
	}
	end := win.limit(start, due, e.MaxWindows)
	partial := settled.Equal(now) && spec.Aggregate.Partial && !end.Before(due) &&
		(force || w.PartialAt == nil || now.Sub(*w.PartialAt) >= win.partialEvery())
	if end.After(start) {
		if err := e.computeWindows(ctx, f, spec, win, start, end); err != nil {
			return err
		}
	}
	if partial {
		if err := e.computeWindows(ctx, f, spec, win, due, now); err != nil {
			return err
		}
		if !force {
			run.Partial = &now
		}
	}
	if end.After(wm) {
		run.Watermark = &end
	}
	if end.After(wm) || partial {
		run.Wrote = spec.Output.Stream
	}
	if end.Before(due) {
		run.Due = now // more windows than one run may do
	} else {
		run.Settled = &settled
	}
	return nil
}

// settledUntil returns until when what a flow reads is complete, if other
// flows write it; the zero time when there is nothing to wait for. A flow
// that is more than settleWait behind, because it fails or catches up, is not
// waited for.
func (e *Engine) settledUntil(ctx context.Context, f store.Flow, spec FlowSpec, now time.Time) (time.Time, error) {
	var related []string
	if !spec.Source.Shared {
		// Flows of a workspace write to devices and assets in it and below.
		parents, err := e.db.WorkspaceParents(ctx)
		if err != nil {
			return time.Time{}, err
		}
		if related, err = e.workspaceTree(ctx, f.WorkspaceID); err != nil {
			return time.Time{}, err
		}
		related = append(related, access.Ancestors(f.WorkspaceID, func(c string) (string, bool) { p, ok := parents[c]; return p, ok })...)
	}
	return e.db.SettledSince(ctx, f.ID, related, spec.Source.streams(), now.Add(-settleWait))
}

// series is one device's samples of a stream, read window by window.
type series struct {
	samples []Sample
	prev    *Sample // last sample before the next window
	i       int     // first sample of the next window
}

// seriesBatch is how many devices one query reads samples of.
const seriesBatch = 500

// loadSeries reads a stream of every device from start, or from where its
// share begins, to end.
func (e *Engine) loadSeries(ctx context.Context, devs []source, stream string, start, end time.Time) (map[string]*series, error) {
	out := map[string]*series{}
	groups := map[time.Time][]source{} // by where the samples start
	for _, d := range devs {
		from := start
		if d.dataFrom.After(from) {
			from = d.dataFrom
		}
		if from.Before(end) {
			groups[from] = append(groups[from], d)
		}
	}
	for from, group := range groups {
		for part := range slices.Chunk(group, seriesBatch) {
			ids := make([]string, len(part))
			for i, d := range part {
				ids[i] = d.ID
			}
			raw, prevs, err := e.db.RawSeries(ctx, ids, stream, from, end)
			if err != nil {
				return nil, err
			}
			for _, d := range part {
				s := &series{samples: toSamples(raw[d.ID])}
				// A share may not reach back to the sample before.
				if prev := prevs[d.ID]; prev != nil && !prev.TS.Before(d.dataFrom) {
					p := rawSample(*prev)
					s.prev = &p
				}
				out[d.ID] = s
			}
		}
	}
	return out, nil
}

// nextWindow advances every series to end and returns the samples passed,
// for devices that have any, and the last sample before them.
func nextWindow(all map[string]*series, end time.Time) (map[string][]Sample, map[string]*Sample) {
	perDev, prevs := map[string][]Sample{}, map[string]*Sample{}
	for id, s := range all {
		j := s.i
		for j < len(s.samples) && s.samples[j].TS.Before(end) {
			j++
		}
		if j > s.i {
			perDev[id] = s.samples[s.i:j]
		}
		prevs[id] = s.prev
		if j > 0 {
			last := s.samples[j-1]
			s.prev = &last
		}
		s.i = j
	}
	return perDev, prevs
}

// writeFunc takes the results of one window: values by stream for a
// device or asset, at the start of the window. suspect: some of the samples
// they come from are.
type writeFunc func(id string, t time.Time, values map[string]any, suspect bool) error

// resultBatch is how many results are kept before they are written.
const resultBatch = 5000

// computeWindows writes the results of the windows from start to end.
func (e *Engine) computeWindows(ctx context.Context, f store.Flow, spec FlowSpec, win windows, start, end time.Time) error {
	devs, err := e.flowSources(ctx, f.WorkspaceID, spec.Source)
	if err != nil {
		return err
	}
	var results []store.ResourceValues
	_, err = e.windowResults(ctx, spec, win, devs, start, end, func(id string, t time.Time, values map[string]any, suspect bool) error {
		results = append(results, store.ResourceValues{ResourceID: id, TS: t, Values: values, Suspect: suspect})
		if len(results) < resultBatch {
			return nil
		}
		err := e.db.WriteMany(ctx, results)
		results = results[:0]
		return err
	})
	if err != nil {
		return err
	}
	return e.db.WriteMany(ctx, results)
}

// windowResults works out the windows from start to end over devs and hands
// each result to write. A last window that is still open at end counts up
// to end. It returns the samples read from the source stream, by device.
func (e *Engine) windowResults(ctx context.Context, spec FlowSpec, win windows, devs []source, start, end time.Time, write writeFunc) (map[string]*series, error) {
	agg := spec.Aggregate
	var dirs map[string]*series
	all, err := e.loadSeries(ctx, devs, spec.Source.Stream, start, end)
	if err != nil {
		return nil, err
	}
	if agg.Fn == FnWind {
		if dirs, err = e.loadSeries(ctx, devs, spec.Source.DirectionStream, start, end); err != nil {
			return nil, err
		}
	}
	if win.calendar != "" {
		for _, s := range all {
			if len(s.samples) >= store.MaxRawPoints {
				return nil, fmt.Errorf("a device has more than %d samples in one %s; aggregate them hourly in another flow and read its output here", store.MaxRawPoints, win.calendar)
			}
		}
	}
	var hist map[string]history
	if spec.Detect != nil {
		targets := []string{spec.Output.ResourceID}
		if agg.Across != "group" {
			targets = targets[:0]
			for id := range all {
				targets = append(targets, id)
			}
		}
		if hist, err = e.loadHistory(ctx, spec, targets, start, end); err != nil {
			return nil, err
		}
	}
	for t := start; t.Before(end); t = win.next(t) {
		wend := win.next(t)
		if wend.After(end) {
			wend = end
		}
		perDev, prevs := nextWindow(all, wend)
		if agg.Fn == FnWind {
			perDir, prevDirs := nextWindow(dirs, wend)
			if agg.Across == "group" {
				if v, extra, ok := groupWind(perDev, perDir, prevDirs); ok {
					if err := writeResult(write, spec, hist, spec.Output.ResourceID, t, v, extra, anySuspect(perDev, perDir)); err != nil {
						return nil, err
					}
				}
				continue
			}
			for id := range all {
				if v, extra, ok := windStats(pairWind(perDev[id], perDir[id], prevDirs[id])); ok {
					if err := writeResult(write, spec, hist, id, t, v, extra, suspects(perDev[id]) || suspects(perDir[id])); err != nil {
						return nil, err
					}
				}
			}
			continue
		}
		if agg.Across == "group" {
			if v, ok := Group(agg.Fn, perDev, prevs, t, wend, agg.State); ok {
				if err := writeResult(write, spec, hist, spec.Output.ResourceID, t, v, nil, anySuspect(perDev)); err != nil {
					return nil, err
				}
			}
			continue
		}
		for id := range all {
			if v, ok := Window(agg.Fn, perDev[id], prevs[id], t, wend, agg.State); ok {
				if err := writeResult(write, spec, hist, id, t, v, nil, suspects(perDev[id])); err != nil {
					return nil, err
				}
			}
		}
	}
	return all, nil
}

func suspects(samples []Sample) bool {
	return slices.ContainsFunc(samples, func(s Sample) bool { return s.Suspect })
}

func anySuspect(all ...map[string][]Sample) bool {
	for _, perDev := range all {
		for _, samples := range perDev {
			if suspects(samples) {
				return true
			}
		}
	}
	return false
}

// loadHistory fetches, for anomaly detection, the earlier results each
// window in [start, end) will be compared with. Results inside the range
// are added as they are computed.
func (e *Engine) loadHistory(ctx context.Context, spec FlowSpec, targets []string, start, end time.Time) (map[string]history, error) {
	d, w := spec.Detect, spec.Aggregate.Window.D()
	seen := map[int64]bool{}
	var times []time.Time
	for t := start; t.Before(end); t = t.Add(w) {
		for k := 1; k <= d.Baseline; k++ {
			bt := t.Add(-time.Duration(k) * d.period(w))
			if bt.Before(start) && !seen[bt.UnixNano()] {
				seen[bt.UnixNano()] = true
				times = append(times, bt)
			}
		}
	}
	out := map[string]history{}
	for _, id := range targets {
		vals, err := e.db.NumbersAt(ctx, id, spec.Output.Stream, times)
		if err != nil {
			return nil, err
		}
		out[id] = history(vals)
	}
	return out, nil
}

// writeResult hands on a window's value, any extra results keyed by stream
// suffix and, with detection on, the value's score.
func writeResult(write writeFunc, spec FlowSpec, hist map[string]history, id string, t time.Time, v float64, extra map[string]float64, suspect bool) error {
	values := map[string]any{spec.Output.Stream: v}
	for suffix, x := range extra {
		values[spec.Output.Stream+suffix] = x
	}
	if d := spec.Detect; d != nil {
		h := hist[id]
		if score, ok := d.Score(v, h.baseline(d, spec.Aggregate.Window.D(), t)); ok {
			values[spec.Output.Stream+".score"] = math.Round(score*1000) / 1000
			anomaly := 0.0
			if d.IsAnomaly(score) {
				anomaly = 1
			}
			values[spec.Output.Stream+".anomaly"] = anomaly
		}
		h[t.UnixNano()] = v
	}
	return write(id, t, values, suspect)
}

// Tree returns ws and all its child workspaces.
func (e *Engine) Tree(ctx context.Context, ws string) ([]string, error) {
	return e.workspaceTree(ctx, ws)
}

// CheckFlowScope checks the resources a flow spec refers to: the output
// must be the workspace's own, and a source device its own or, for a
// shared source, shared with it.
func (e *Engine) CheckFlowScope(ctx context.Context, ws string, spec FlowSpec) error {
	if err := e.CheckScope(ctx, ws, spec.Output.ResourceID); err != nil {
		return err
	}
	if spec.Source.DeviceID == "" {
		return nil
	}
	own := e.CheckScope(ctx, ws, spec.Source.DeviceID)
	var inv *store.InvalidError
	if !spec.Source.Shared || !errors.As(own, &inv) {
		return own
	}
	shared, err := e.SharedSources(ctx, ws, spec.Source.streams()...)
	if err != nil {
		return err
	}
	for _, d := range shared {
		if d.ID == spec.Source.DeviceID {
			return nil
		}
	}
	return &store.InvalidError{Msg: "source device is not in this workspace or shared with it (read_data on " + strings.Join(spec.Source.streams(), " and ") + ")"}
}

// CheckScope checks that a source device and an output resource belong to
// workspace ws or one of its children. Empty IDs are skipped.
func (e *Engine) CheckScope(ctx context.Context, ws string, ids ...string) error {
	tree, err := e.workspaceTree(ctx, ws)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		r, err := e.db.GetResource(ctx, id)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !slices.Contains(tree, r.OwnerWorkspace)) {
			return &store.InvalidError{Msg: "resource " + id + " is not in this workspace or its children"}
		} else if err != nil {
			return err
		}
	}
	return nil
}
