package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync/atomic"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/secrets"
	"github.com/K0I05/signalsmesh/internal/store"
)

// Engine runs flows and alarm rules on a schedule.
type Engine struct {
	db         *store.Store
	Now        func() time.Time
	MaxWindows int // windows computed per flow per run, bounds backfills
	Notify     Notifier
	Secrets    *secrets.Vault // expands ${secret:NAME} in notifications; nil leaves references as they are
	Mail       Mailer         // sends scheduled reports
	leading    atomic.Bool
}

// New returns an engine using the wall clock.
func New(db *store.Store) *Engine {
	return &Engine{db: db, Now: time.Now, MaxWindows: 2000, Notify: &DefaultNotifier{}, Mail: SMTPMailer{}}
}

// Run calls RunOnce every interval until ctx ends. With several servers on
// one database, only the one holding the engine lock runs flows and alarms;
// the others check every interval and take over if the leader goes away.
func (e *Engine) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	var lead *store.Leader
	defer func() {
		if lead != nil {
			lead.Release(context.Background())
		}
	}()
	for {
		if lead != nil && !lead.Alive(ctx) {
			slog.Warn("engine lock lost; another server may take over")
			lead.Release(ctx)
			lead = nil
			e.leading.Store(false)
		}
		if lead == nil {
			l, err := e.db.TryLeader(ctx)
			if err != nil && ctx.Err() == nil {
				slog.Error("engine lock check failed", "err", err)
			}
			if l != nil {
				slog.Info("this server now runs flows and alarms")
				lead = l
				e.leading.Store(true)
			}
		}
		if lead != nil {
			if err := e.RunOnce(ctx); err != nil && ctx.Err() == nil {
				slog.Error("engine run failed", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Leading reports whether this server currently runs flows and alarms.
func (e *Engine) Leading() bool { return e.leading.Load() }

// RunOnce runs every enabled flow, then every enabled alarm rule.
func (e *Engine) RunOnce(ctx context.Context) error {
	flows, err := e.db.EnabledFlows(ctx)
	if err != nil {
		return err
	}
	for _, f := range flows {
		if err := e.RunFlow(ctx, f); err != nil {
			slog.Warn("flow run failed", "flow", f.ID, "err", err)
		}
	}
	if err := e.RunAlarms(ctx); err != nil {
		return err
	}
	if err := e.RunRollouts(ctx); err != nil {
		return err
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

func toSamples(raw []store.RawPoint) []Sample {
	out := make([]Sample, len(raw))
	for i, p := range raw {
		out[i] = rawSample(p)
	}
	return out
}

func rawSample(p store.RawPoint) Sample {
	s := Sample{TS: p.TS}
	if p.Num != nil {
		s.Num, s.IsN = *p.Num, true
	} else if p.Txt != nil {
		s.Txt = *p.Txt
	}
	return s
}

// RunFlow computes every closed window since the flow's watermark, plus the
// windows still inside the grace period so late data is picked up.
func (e *Engine) RunFlow(ctx context.Context, f store.Flow) error {
	now := e.Now().UTC()
	spec, err := DecodeFlowSpec(f.Spec)
	if err != nil {
		_ = e.db.SetFlowProgress(ctx, f.ID, nil, now, err.Error())
		return err
	}
	w, grace := spec.Aggregate.Window.D(), spec.Aggregate.Grace.D()
	wm := f.CreatedAt.Truncate(w)
	if f.Watermark != nil {
		wm = *f.Watermark
	}
	start := wm.Add(-grace).Truncate(w)
	end := now.Add(-grace).Truncate(w)
	if limit := start.Add(time.Duration(e.MaxWindows) * w); end.After(limit) {
		end = limit
	}
	if !end.After(start) {
		return e.db.SetFlowProgress(ctx, f.ID, nil, now, "")
	}
	err = e.computeWindows(ctx, f, spec, start, end)
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	var newWM *time.Time
	if err == nil && end.After(wm) {
		newWM = &end
	}
	if perr := e.db.SetFlowProgress(ctx, f.ID, newWM, now, msg); perr != nil {
		return perr
	}
	return err
}

func (e *Engine) computeWindows(ctx context.Context, f store.Flow, spec FlowSpec, start, end time.Time) error {
	devs, err := e.sources(ctx, f.WorkspaceID, spec.Source.DeviceID, spec.Source.Labels)
	if err != nil {
		return err
	}
	agg, w := spec.Aggregate, spec.Aggregate.Window.D()
	type series struct {
		samples []Sample
		prev    *Sample
		i       int
	}
	all := map[string]*series{}
	for _, d := range devs {
		raw, prev, err := e.db.RawPoints(ctx, d.ID, spec.Source.Stream, start, end)
		if err != nil {
			return err
		}
		s := &series{samples: toSamples(raw)}
		if prev != nil {
			p := rawSample(*prev)
			s.prev = &p
		}
		all[d.ID] = s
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
			return err
		}
	}
	for t := start; t.Before(end); t = t.Add(w) {
		wend := t.Add(w)
		perDev := map[string][]Sample{}
		prevs := map[string]*Sample{}
		for id, s := range all {
			j := s.i
			for j < len(s.samples) && s.samples[j].TS.Before(wend) {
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
		if agg.Across == "group" {
			if v, ok := Group(agg.Fn, perDev, prevs, t, wend, agg.State); ok {
				if err := e.writeResult(ctx, spec, hist, spec.Output.ResourceID, t, v); err != nil {
					return err
				}
			}
			continue
		}
		for id := range all {
			if v, ok := Window(agg.Fn, perDev[id], prevs[id], t, wend, agg.State); ok {
				if err := e.writeResult(ctx, spec, hist, id, t, v); err != nil {
					return err
				}
			}
		}
	}
	return nil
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

// writeResult stores a window's value and, with detection on, its score.
func (e *Engine) writeResult(ctx context.Context, spec FlowSpec, hist map[string]history, id string, t time.Time, v float64) error {
	values := map[string]any{spec.Output.Stream: v}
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
	return e.db.WritePoints(ctx, id, t, values)
}

// Tree returns ws and all its child workspaces.
func (e *Engine) Tree(ctx context.Context, ws string) ([]string, error) {
	return e.workspaceTree(ctx, ws)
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
