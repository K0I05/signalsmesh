package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	previewWindows = 48      // windows shown, fewer when they hold many samples
	previewDevices = 5       // devices shown one by one
	previewGroup   = 200     // devices read for one group result
	previewSamples = 200_000 // samples read for one preview
	previewPoints  = 400     // points per line sent to the browser
)

// PreviewPoint is one point of a line.
type PreviewPoint struct {
	TS    time.Time `json:"ts"`
	Value float64   `json:"value"`
}

// PreviewSeries is one device's samples or results.
type PreviewSeries struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Points []PreviewPoint `json:"points"`
	// Texts lists text values seen, for streams that hold states.
	Texts []string `json:"texts,omitempty"`
	// Streams holds results by stream name.
	Streams map[string][]PreviewPoint `json:"streams,omitempty"`
}

// FlowPreview is what a flow would write for recent samples.
type FlowPreview struct {
	From    time.Time       `json:"from"`
	To      time.Time       `json:"to"`
	Matched int             `json:"matched"` // devices the source picks
	Sending int             `json:"sending"` // of those, devices that have the stream
	Used    int             `json:"used"`    // devices read for this preview
	Windows []time.Time     `json:"windows"` // where windows start, and where the last one ends
	Inputs  []PreviewSeries `json:"inputs"`
	Results []PreviewSeries `json:"results"`
}

// PreviewFlow works out an unsaved flow over its most recent samples and
// writes nothing. When devices went quiet, it shows the time up to their
// last sample. A group flow does not need an output resource yet.
func (e *Engine) PreviewFlow(ctx context.Context, ws string, raw json.RawMessage) (FlowPreview, error) {
	out := FlowPreview{Windows: []time.Time{}, Inputs: []PreviewSeries{}, Results: []PreviewSeries{}}
	invalid := func(err error) error { return &store.InvalidError{Msg: err.Error()} }
	var spec FlowSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return out, invalid(fmt.Errorf("invalid flow spec: %w", err))
	}
	unplaced := spec.Aggregate.Across == "group" && spec.Output.ResourceID == ""
	if unplaced {
		spec.Output.ResourceID = "unplaced"
	}
	if err := spec.Validate(); err != nil {
		return out, invalid(err)
	}
	if unplaced {
		spec.Output.ResourceID = ""
	}
	if err := e.CheckFlowScope(ctx, ws, spec); err != nil {
		return out, err
	}
	win, err := newWindows(spec.Aggregate)
	if err != nil {
		return out, invalid(err)
	}
	devs, err := e.flowSources(ctx, ws, spec.Source)
	if err != nil {
		return out, err
	}
	now := e.Now().UTC()
	out.Matched = len(devs)
	out.From, out.To = win.step(now, -previewWindows), now
	ids := make([]string, len(devs))
	for i, d := range devs {
		ids[i] = d.ID
	}
	last, sending, err := e.db.LastSample(ctx, ids, spec.Source.Stream, now)
	if err != nil {
		return out, err
	}
	devs = slices.DeleteFunc(devs, func(d source) bool {
		return !slices.Contains(sending, d.ID) || last.Before(d.dataFrom)
	})
	out.Sending = len(devs)
	if len(devs) == 0 {
		return out, nil
	}
	most := previewDevices
	if spec.Aggregate.Across == "group" {
		most = previewGroup
	}
	devs = devs[:min(len(devs), most)]
	out.Used = len(devs)
	ids = ids[:0]
	names := map[string]string{spec.Output.ResourceID: "Group"}
	for _, d := range devs {
		ids = append(ids, d.ID)
		names[d.ID] = d.Name
	}

	// Show up to the last closed window, or the open one if the flow writes it.
	end := win.start(now.Add(-spec.Aggregate.Grace.D()))
	if n := win.next(last); n.Before(end) {
		end = n
	} else if spec.Aggregate.Partial {
		end = now
	}
	lastStart := win.start(end.Add(-time.Nanosecond))
	var start time.Time
	fits := false
	for _, n := range []int{previewWindows, 12, 3, 1} {
		start = win.step(lastStart, 1-n)
		count, err := e.db.CountSamples(ctx, ids, spec.Source.streams(), start, end, previewSamples+1)
		if err != nil {
			return out, err
		}
		if fits = count <= previewSamples; fits {
			break
		}
	}
	if !fits {
		return out, invalid(fmt.Errorf("one window holds more than %d samples, too many for a preview; the flow itself can still run", previewSamples))
	}

	first := end // the first sample or result; nothing before it is worth showing
	results := map[string]map[string][]PreviewPoint{}
	read, err := e.windowResults(ctx, spec, win, devs, start, end, func(id string, t time.Time, values map[string]any, _ bool) error {
		if t.Before(first) {
			first = t
		}
		if results[id] == nil {
			results[id] = map[string][]PreviewPoint{}
		}
		for stream, v := range values {
			if x, ok := v.(float64); ok {
				results[id][stream] = append(results[id][stream], PreviewPoint{t, x})
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	for _, s := range read {
		if len(s.samples) > 0 && s.samples[0].TS.Before(first) {
			first = s.samples[0].TS
		}
	}
	if first.Before(end) {
		start = win.start(first)
	}
	out.From, out.To = start, end
	for t := start; t.Before(end); t = win.next(t) {
		out.Windows = append(out.Windows, t)
	}
	out.Windows = append(out.Windows, end)
	for _, d := range devs[:min(len(devs), previewDevices)] {
		if s := read[d.ID]; s != nil {
			in := PreviewSeries{ID: d.ID, Name: d.Name}
			in.Points, in.Texts = thin(s.samples, previewPoints)
			out.Inputs = append(out.Inputs, in)
		}
	}
	for id, streams := range results {
		out.Results = append(out.Results, PreviewSeries{ID: id, Name: names[id], Points: []PreviewPoint{}, Streams: streams})
	}
	slices.SortFunc(out.Results, func(a, b PreviewSeries) int { return strings.Compare(a.Name+a.ID, b.Name+b.ID) })
	return out, nil
}

// thin keeps at most n points, taking the lowest and highest of each stretch
// so that spikes stay visible, and lists up to ten text values.
func thin(samples []Sample, n int) ([]PreviewPoint, []string) {
	pts := []PreviewPoint{}
	var texts []string
	for _, s := range samples {
		if s.IsN {
			pts = append(pts, PreviewPoint{s.TS, s.Num})
		} else if len(texts) < 10 && !slices.Contains(texts, s.Txt) {
			texts = append(texts, s.Txt)
		}
	}
	if len(pts) <= n {
		return pts, texts
	}
	out := make([]PreviewPoint, 0, n)
	half := n / 2
	for k := range half {
		part := pts[k*len(pts)/half : (k+1)*len(pts)/half]
		lo, hi := 0, 0
		for i, p := range part {
			if p.Value < part[lo].Value {
				lo = i
			}
			if p.Value > part[hi].Value {
				hi = i
			}
		}
		out = append(out, part[min(lo, hi)])
		if lo != hi {
			out = append(out, part[max(lo, hi)])
		}
	}
	return out, texts
}
