package edge

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Stopped vehicles and wrong-way drivers are found by the detector itself:
// it is set up to switch one of its outputs on. The rules here watch those
// outputs, decide when that is worth a warning, and for how long.

// StoppedVehicle warns while an output reports a vehicle standing where none
// should be.
type StoppedVehicle struct {
	RuleBase
	Detectors []EventDetector `json:"detectors"`
	Signs     []EventSign     `json:"signs"`
	// RaiseAfter (10s) is how long an output must have been on, at every
	// read, and ClearAfter (30s) how long off.
	RaiseAfter Duration `json:"raiseAfter"`
	ClearAfter Duration `json:"clearAfter"`
	// StaleAfter is how old the last reading may be. Default 1m.
	StaleAfter Duration `json:"staleAfter"`
}

// WrongWay warns once an output reports a vehicle against the traffic. The
// vehicle is out of sight a moment later, so the warning stays for HoldFor.
type WrongWay struct {
	RuleBase
	Detectors []EventDetector `json:"detectors"`
	Signs     []EventSign     `json:"signs"`
	// HoldFor is how long a warning stays after the last sighting. Default 10m.
	HoldFor    Duration `json:"holdFor"`
	StaleAfter Duration `json:"staleAfter"` // default 1m
}

// EventDetector names an ntcip detector and the outputs of it to watch.
type EventDetector struct {
	Name    string `json:"name"`
	Outputs []int  `json:"outputs"`
}

// EventSign names an ntcip sign and what it says.
type EventSign struct {
	Name   string `json:"name"`
	Text   string `json:"text"`
	Beacon bool   `json:"beacon"`
}

const (
	defaultStoppedVehicle = "STOPPED VEHICLE\nAHEAD\nUSE CAUTION"
	defaultWrongWay       = "WRONG WAY DRIVER\nAHEAD\nUSE CAUTION"

	// wrongWayPriority is above that of messages people send (128): seconds
	// count, and nobody may be watching.
	wrongWayPriority = 200

	// stuckAfter is when an output that stays on no longer means a passing
	// vehicle but a fault.
	stuckAfter = 2 * time.Minute
)

func (q *StoppedVehicle) check(k *ruleChecker) error {
	if err := k.base(&q.RuleBase); err != nil {
		return err
	}
	q.RaiseAfter = Duration(q.RaiseAfter.or(10 * time.Second))
	q.ClearAfter = Duration(q.ClearAfter.or(30 * time.Second))
	return k.events("stopped vehicle", &q.RuleBase, q.Detectors, &q.StaleAfter, eventTexts(q.Signs, defaultStoppedVehicle))
}

func (q *WrongWay) check(k *ruleChecker) error {
	orDefault(&q.Priority, wrongWayPriority)
	if err := k.base(&q.RuleBase); err != nil {
		return err
	}
	q.HoldFor = Duration(q.HoldFor.or(10 * time.Minute))
	if h := time.Duration(q.HoldFor); h < time.Minute || h > time.Hour {
		return fmt.Errorf("holdFor must be 1m to 1h")
	}
	return k.events("wrong way", &q.RuleBase, q.Detectors, &q.StaleAfter, eventTexts(q.Signs, defaultWrongWay))
}

func (k *ruleChecker) events(kind string, b *RuleBase, detectors []EventDetector, stale *Duration, signs []signText) error {
	*stale = Duration(stale.or(time.Minute))
	if len(detectors) == 0 {
		return fmt.Errorf("needs detectors")
	}
	seen := map[string]bool{}
	for _, d := range detectors {
		dev := k.devices[d.Name]
		if dev == nil || dev.Kind != "detector" {
			return fmt.Errorf("there is no ntcip detector %q", d.Name)
		}
		if every := dev.outputsEvery(); time.Duration(*stale) < 3*every {
			return fmt.Errorf("staleAfter must be at least three times the %s that the outputs of %s are read every", every, d.Name)
		}
		if len(d.Outputs) == 0 {
			return fmt.Errorf("say which outputs of %s to watch", d.Name)
		}
		for _, n := range d.Outputs {
			key := zoneKey(d.Name, n)
			if seen[key] || !slices.Contains(dev.Outputs, n) {
				return fmt.Errorf("output %d of %s is listed twice, or missing from the detector's outputs", n, d.Name)
			}
			seen[key] = true
		}
	}
	return k.checkSigns(kind, b, signs)
}

func eventTexts(signs []EventSign, text string) []signText {
	var out []signText
	for _, s := range signs {
		if s.Text == "" {
			s.Text = text
		}
		out = append(out, signText{sign: s.Name, beacon: s.Beacon, texts: map[level]string{active: s.Text}})
	}
	return out
}

// output follows one output of a detector.
type output struct {
	key     string
	seen    time.Time // last usable reading
	on, off time.Time // since when it is on, or off; one of them is zero
	level   level     // for stopped vehicles
}

func openOutputs(detectors []EventDetector) []*output {
	var out []*output
	for _, d := range detectors {
		for _, n := range d.Outputs {
			out = append(out, &output{key: zoneKey(d.Name, n), level: unknown})
		}
	}
	return out
}

func (o *output) fresh(now time.Time, stale Duration) bool {
	return !o.seen.IsZero() && now.Sub(o.seen) <= time.Duration(stale)
}

// eachOutput calls fn for every watched output that a reading tells about,
// with the state of the zone behind it. Readings that arrive out of order
// are skipped.
func eachOutput(outputs []*output, detectors []EventDetector, detector string, ts time.Time, stale Duration,
	values map[string]any, fn func(o *output, on bool, status string)) {
	for _, d := range detectors {
		if d.Name != detector {
			continue
		}
		for _, n := range d.Outputs {
			name := fmt.Sprintf("output%d", n)
			on, ok := values[name].(bool)
			i := slices.IndexFunc(outputs, func(o *output) bool { return o.key == zoneKey(d.Name, n) })
			o := outputs[i]
			if !ok || ts.Before(o.seen) {
				continue
			}
			if !o.seen.IsZero() && !o.fresh(ts, stale) {
				*o = output{key: o.key, level: unknown} // what was before a gap says nothing about now
			}
			status, _ := values[name+".status"].(string)
			fn(o, on, status)
		}
	}
}

// trusted reports whether an output means something while the zone behind it
// is in this state: a faulty zone may switch it on or off, whichever it is
// set up to. Zones that rarely see a vehicle report no activity; that is
// normal here.
func trusted(status string) bool {
	switch status {
	case "", "ok", "other", "override", "no_activity":
		return true
	}
	return false
}

func (o *output) mark(on bool, ts time.Time) {
	o.seen = ts
	switch {
	case on && o.on.IsZero():
		o.on, o.off = ts, time.Time{}
	case !on && o.off.IsZero():
		o.on, o.off = time.Time{}, ts
	}
}

func reportEvent(stream string, state level, values map[string]any) {
	values["warning_state"] = "unknown"
	if state != unknown {
		values[stream] = state == active
		values["warning_state"] = map[level]string{clear: "clear", active: "active"}[state]
	}
}

// ---- stopped vehicles ----

type stoppedVehicle struct {
	cfg     *StoppedVehicle
	outputs []*output
}

func newStoppedVehicle(cfg *StoppedVehicle) *stoppedVehicle {
	return &stoppedVehicle{cfg: cfg, outputs: openOutputs(cfg.Detectors)}
}

func (v *stoppedVehicle) base() *RuleBase { return &v.cfg.RuleBase }
func (v *stoppedVehicle) signTexts() []signText {
	return eventTexts(v.cfg.Signs, defaultStoppedVehicle)
}
func (v *stoppedVehicle) dismiss() {}

func (v *stoppedVehicle) observe(detector string, ts time.Time, values map[string]any) (used bool) {
	eachOutput(v.outputs, v.cfg.Detectors, detector, ts, v.cfg.StaleAfter, values, func(o *output, on bool, status string) {
		if status == "max_presence" && o.level == active {
			on = true // it stood there for so long that the detector gave up on it
		} else if !trusted(status) {
			return
		}
		used = true
		o.mark(on, ts)
		switch {
		case on && ts.Sub(o.on) >= time.Duration(v.cfg.RaiseAfter):
			o.level = active
		case !on && ts.Sub(o.off) >= time.Duration(v.cfg.ClearAfter):
			o.level = clear
		}
	})
	return used
}

func (v *stoppedVehicle) state(now time.Time) level {
	out := clear
	for _, o := range v.outputs {
		if o.level == unknown || !o.fresh(now, v.cfg.StaleAfter) {
			out = unknown
		} else if o.level == active {
			return active
		}
	}
	return out
}

func (v *stoppedVehicle) report(state level, values map[string]any) {
	reportEvent("stopped_vehicle", state, values)
	var by []string
	for _, o := range v.outputs {
		if state == active && o.level == active {
			by = append(by, o.key)
		}
	}
	values["detected_by"] = strings.Join(by, ", ")
}

// ---- wrong-way drivers ----

type wrongWay struct {
	cfg     *WrongWay
	outputs []*output
	until   time.Time // end of the warning
	by      string
	path    string // where until is kept: a restart must not end the warning
}

func newWrongWay(cfg *WrongWay) *wrongWay {
	return &wrongWay{cfg: cfg, outputs: openOutputs(cfg.Detectors)}
}

func (w *wrongWay) base() *RuleBase       { return &w.cfg.RuleBase }
func (w *wrongWay) signTexts() []signText { return eventTexts(w.cfg.Signs, defaultWrongWay) }

func (w *wrongWay) hold(until time.Time, by string) {
	w.until, w.by = until, by
	// Without the file the warning still works; it only ends early if the
	// edge node restarts.
	_ = writeTime(w.path, until)
}

func (w *wrongWay) dismiss() { w.hold(time.Time{}, "") }

func (w *wrongWay) observe(detector string, ts time.Time, values map[string]any) (used bool) {
	eachOutput(w.outputs, w.cfg.Detectors, detector, ts, w.cfg.StaleAfter, values, func(o *output, on bool, status string) {
		if !trusted(status) {
			return
		}
		used = true
		sighted := on && o.on.IsZero()
		o.mark(on, ts)
		if sighted {
			w.hold(ts.Add(time.Duration(w.cfg.HoldFor)), o.key)
		}
	})
	return used
}

func (w *wrongWay) state(now time.Time) level {
	if now.Before(w.until) {
		return active
	}
	for _, o := range w.outputs {
		stuck := !o.on.IsZero() && now.Sub(o.on) > stuckAfter // it would not notice the next one
		if stuck || !o.fresh(now, w.cfg.StaleAfter) {
			return unknown
		}
	}
	return clear
}

func (w *wrongWay) report(state level, values map[string]any) {
	reportEvent("wrong_way", state, values)
	values["detected_by"] = ""
	if state == active {
		values["detected_by"] = w.by
	}
}
