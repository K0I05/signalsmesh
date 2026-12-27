package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

// previewAlarmDevices is how many devices one alarm preview reads.
const previewAlarmDevices = 50

// AlarmSpan is a stretch of time in which a rule's condition held.
type AlarmSpan struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	// RaisedAt is when the alarm would have been raised; nil when the
	// condition did not hold long enough.
	RaisedAt *time.Time `json:"raisedAt,omitempty"`
}

// AlarmPreviewSeries is one device's samples and what the rule makes of them.
type AlarmPreviewSeries struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Points []PreviewPoint `json:"points"`
	Texts  []string       `json:"texts,omitempty"`
	Spans  []AlarmSpan    `json:"spans"`
	Raised int            `json:"raised"`
}

// AlarmPreview is what an alarm rule would have done over recent samples.
type AlarmPreview struct {
	From    time.Time            `json:"from"`
	To      time.Time            `json:"to"`
	Matched int                  `json:"matched"`
	Sending int                  `json:"sending"`
	Used    int                  `json:"used"`
	Raised  int                  `json:"raised"`  // alarms over all devices read
	Alarmed int                  `json:"alarmed"` // devices with at least one
	Devices []AlarmPreviewSeries `json:"devices"` // a few to draw, most alarms first
}

// PreviewAlarm works out when an unsaved rule would have raised alarms over
// the last span of time. Nothing is saved or sent, and the notification
// settings are not looked at.
func (e *Engine) PreviewAlarm(ctx context.Context, ws string, raw json.RawMessage, span time.Duration) (AlarmPreview, error) {
	out := AlarmPreview{Devices: []AlarmPreviewSeries{}}
	invalid := func(err error) error { return &store.InvalidError{Msg: err.Error()} }
	if span < time.Hour || span > 30*24*time.Hour {
		return out, invalid(errors.New("hours must be between 1 and 720"))
	}
	var spec AlarmSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return out, invalid(fmt.Errorf("invalid alarm spec: %w", err))
	}
	spec.Notify = AlarmNotify{}
	if err := spec.Validate(); err != nil {
		return out, invalid(err)
	}
	if err := e.CheckScope(ctx, ws, spec.Source.DeviceID); err != nil {
		return out, err
	}
	devs, err := e.alarmSources(ctx, ws, spec)
	if err != nil {
		return out, err
	}
	now := e.Now().UTC()
	out.Matched, out.From, out.To = len(devs), now.Add(-span), now
	ids := make([]string, len(devs))
	for i, d := range devs {
		ids[i] = d.ID
	}
	last, sending, err := e.db.LastSample(ctx, ids, spec.Source.Stream, now)
	if err != nil || len(sending) == 0 {
		return out, err
	}
	out.Sending = len(sending)
	ids = ids[:0]
	names := map[string]string{}
	for _, d := range devs {
		if slices.Contains(sending, d.ID) && len(ids) < previewAlarmDevices {
			ids = append(ids, d.ID)
			names[d.ID] = d.Name
		}
	}
	out.Used = len(ids)
	// A last value counts until a newer one arrives. When the devices went
	// quiet long ago, show the time around their last sample.
	if last.Before(out.From) {
		if end := last.Add(max(spec.For.D()+time.Second, span/20)); end.Before(now) {
			out.To = end
		}
	}
	fits := false
	for _, part := range []time.Duration{1, 4, 16, 64} {
		out.From = out.To.Add(-span / part)
		n, err := e.db.CountSamples(ctx, ids, []string{spec.Source.Stream}, out.From, out.To, previewSamples+1)
		if err != nil {
			return out, err
		}
		if fits = n <= previewSamples; fits {
			break
		}
	}
	if !fits {
		return out, invalid(errors.New("too many samples for a preview; the rule itself can still run"))
	}
	for _, id := range ids {
		pts, prev, err := e.db.RawPoints(ctx, id, spec.Source.Stream, out.From, out.To)
		if err != nil {
			return out, err
		}
		samples := toSamples(pts)
		s := AlarmPreviewSeries{ID: id, Name: names[id]}
		s.Points, s.Texts = thin(samples, previewPoints)
		if prev != nil {
			samples = append([]Sample{rawSample(*prev)}, samples...)
		}
		s.Spans = alarmSpans(samples, spec.Condition, spec.For.D(), out.From, out.To)
		for _, x := range s.Spans {
			if x.RaisedAt != nil {
				s.Raised++
			}
		}
		out.Raised += s.Raised
		if s.Raised > 0 {
			out.Alarmed++
		}
		out.Devices = append(out.Devices, s)
	}
	slices.SortStableFunc(out.Devices, func(a, b AlarmPreviewSeries) int {
		if a.Raised != b.Raised {
			return b.Raised - a.Raised
		}
		return strings.Compare(a.Name, b.Name)
	})
	out.Devices = out.Devices[:min(len(out.Devices), previewDevices)]
	return out, nil
}

// alarmSpans finds the stretches of [from, to) in which the condition held,
// and when each would have raised an alarm. The engine looks at the latest
// value every few seconds, so it can miss a stretch shorter than that when
// the rule has no "for".
func alarmSpans(samples []Sample, c Condition, hold time.Duration, from, to time.Time) []AlarmSpan {
	if c.Op == opSilent {
		return silentSpans(samples, hold, from, to)
	}
	out := []AlarmSpan{}
	var since time.Time
	open := false
	end := func(at time.Time) {
		if !open {
			return
		}
		open = false
		s := AlarmSpan{From: since, To: at}
		if at.Sub(since) >= hold {
			raised := since.Add(hold)
			if raised.Before(from) {
				raised = from
			}
			s.RaisedAt = &raised
		}
		if s.From.Before(from) {
			s.From = from
		}
		if s.To.After(s.From) {
			out = append(out, s)
		}
	}
	for _, s := range samples {
		if s.IsN && c.Holds(s.Num) {
			if !open {
				open, since = true, s.TS
			}
		} else {
			end(s.TS)
		}
	}
	end(to)
	return out
}

// silentSpans finds the gaps between samples that last for hold or longer.
func silentSpans(samples []Sample, hold time.Duration, from, to time.Time) []AlarmSpan {
	out := []AlarmSpan{}
	for i, s := range samples {
		end := to
		if i+1 < len(samples) {
			end = samples[i+1].TS
		}
		if end.Sub(s.TS) < hold || !end.After(from) {
			continue
		}
		start, raised := s.TS, s.TS.Add(hold)
		if start.Before(from) {
			start = from
		}
		if raised.Before(from) {
			raised = from
		}
		out = append(out, AlarmSpan{From: start, To: end, RaisedAt: &raised})
	}
	return out
}
