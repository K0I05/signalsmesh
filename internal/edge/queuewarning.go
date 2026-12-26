package edge

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// QueueWarning warns of a queue that the detectors see on the signs
// upstream.
type QueueWarning struct {
	RuleBase
	// Detectors are the zones watched. A queue in any of them counts.
	Detectors []QueueDetector `json:"detectors"`
	Signs     []QueueSign     `json:"signs"`

	// Speeds in km/h. Traffic below SlowBelow (70) is slow, below
	// StoppedBelow (25) stopped, and it flows again from ClearAbove
	// (SlowBelow + 10).
	SlowBelow    float64 `json:"slowBelow"`
	StoppedBelow float64 `json:"stoppedBelow"`
	ClearAbove   float64 `json:"clearAbove"`
	// RaiseAfter (2) and ClearAfter (3) are how many sample periods in a row
	// must agree before the state goes up or down.
	RaiseAfter int `json:"raiseAfter"`
	ClearAfter int `json:"clearAfter"`
	// StaleAfter is how old a zone's last reading may be. Default 3m.
	StaleAfter Duration `json:"staleAfter"`
}

// QueueDetector names an ntcip detector and the zones of it to watch.
type QueueDetector struct {
	Name  string `json:"name"`
	Zones []int  `json:"zones"`
}

// QueueSign names an ntcip sign and what it says.
type QueueSign struct {
	Name    string `json:"name"`
	Slow    string `json:"slow"`
	Stopped string `json:"stopped"`
	Beacon  bool   `json:"beacon"`
}

const (
	defaultSlow    = "SLOW TRAFFIC\nAHEAD\nPREPARE TO STOP"
	defaultStopped = "STOPPED TRAFFIC\nAHEAD\nPREPARE TO STOP"

	// Occupancy, in percent. Below quietOccupancy a low speed is a lone slow
	// vehicle, not a queue. The other two stand in for a missing speed:
	// vehicles that do not move have none.
	quietOccupancy   = 10
	slowOccupancy    = 30
	stoppedOccupancy = 50
)

func (q *QueueWarning) check(k *ruleChecker) error {
	if err := k.base(&q.RuleBase); err != nil {
		return err
	}
	orDefault(&q.SlowBelow, 70)
	orDefault(&q.StoppedBelow, min(25, q.SlowBelow/2))
	orDefault(&q.ClearAbove, q.SlowBelow+10)
	if q.StoppedBelow < 0 || q.StoppedBelow >= q.SlowBelow || q.SlowBelow > q.ClearAbove {
		return errors.New("speeds must go up from stoppedBelow to slowBelow to clearAbove")
	}
	orDefault(&q.RaiseAfter, 2)
	orDefault(&q.ClearAfter, 3)
	if q.RaiseAfter < 1 || q.ClearAfter < 1 {
		return errors.New("raiseAfter and clearAfter must be at least 1")
	}
	q.StaleAfter = Duration(q.StaleAfter.or(3 * time.Minute))
	if len(q.Detectors) == 0 {
		return errors.New("needs detectors")
	}
	zones := map[string]bool{}
	for _, d := range q.Detectors {
		dev := k.devices[d.Name]
		if dev == nil || dev.Kind != "detector" {
			return fmt.Errorf("there is no ntcip detector %q", d.Name)
		}
		if every := dev.Every.or(30 * time.Second); time.Duration(q.StaleAfter) < 2*every {
			return fmt.Errorf("staleAfter must be at least twice the %s that %s is read every", every, d.Name)
		}
		if len(d.Zones) == 0 {
			return fmt.Errorf("say which zones of %s to watch", d.Name)
		}
		for _, z := range d.Zones {
			key := zoneKey(d.Name, z)
			if z < 1 || z > 255 || zones[key] || len(dev.Zones) > 0 && !slices.Contains(dev.Zones, z) {
				return fmt.Errorf("zone %d of %s is listed twice or not read", z, d.Name)
			}
			zones[key] = true
		}
	}
	return k.checkSigns("queue", &q.RuleBase, q.signTexts())
}

func (q *QueueWarning) signTexts() []signText {
	var out []signText
	for _, s := range q.Signs {
		if s.Slow == "" {
			s.Slow = defaultSlow
		}
		if s.Stopped == "" {
			s.Stopped = defaultStopped
		}
		out = append(out, signText{sign: s.Name, beacon: s.Beacon, texts: map[level]string{slow: s.Slow, stopped: s.Stopped}})
	}
	return out
}

func zoneKey(detector string, zone int) string { return fmt.Sprintf("%s/%d", detector, zone) }

// ---- what the detectors say ----

func (l level) String() string { return [...]string{"unknown", "clear", "slow", "stopped"}[l+1] }

// zoneState follows one detection zone.
type zoneState struct {
	level  level // unknown until enough samples agree
	seen   time.Time
	up     int   // samples in a row that say worse than level
	upTo   level // the mildest of them
	down   int   // and better
	downTo level // the worst of them
}

// sample takes a finished sample period into account.
func (z *zoneState) sample(l level, q *QueueWarning) {
	if z.level == unknown {
		// A first state: settle on it like on any change.
		if l == clear {
			z.up, z.down = 0, z.down+1
			if z.down >= q.ClearAfter {
				*z = zoneState{level: clear, seen: z.seen}
			}
			return
		}
		z.down = 0
	}
	switch {
	case l > z.level:
		if z.down = 0; z.up == 0 || l < z.upTo {
			z.upTo = l
		}
		if z.up++; z.up >= q.RaiseAfter {
			z.level, z.up = z.upTo, 0
		}
	case l < z.level:
		if z.up = 0; z.down == 0 || l > z.downTo {
			z.downTo = l
		}
		if z.down++; z.down >= q.ClearAfter {
			z.level, z.down = z.downTo, 0
		}
	default:
		z.up, z.down = 0, 0
	}
}

// judge says what a reading of a zone means. ok is false when it holds no
// usable sample.
func (q *QueueWarning) judge(now level, zone int, values map[string]any) (l level, ok bool) {
	name := fmt.Sprintf("zone%d.", zone)
	switch status, _ := values[name+"status"].(string); status {
	case "", "ok", "other", "override":
	case "max_presence":
		// A vehicle has stood there for very long: a standstill, or a stuck
		// detector. Not a reason to warn, but no reason to stop either.
		return now, now > clear
	default:
		return now, false
	}
	speed, hasSpeed := values[name+"speed"].(float64)
	occupancy, hasOcc := values[name+"occupancy"].(float64)
	volume, hasVolume := values[name+"volume"].(float64)
	if hasSpeed && !(hasVolume && volume == 0) {
		switch {
		case speed >= q.ClearAbove:
			return clear, true
		case hasOcc && occupancy < quietOccupancy:
			return max(now, clear), true
		case speed < q.StoppedBelow:
			return stopped, true
		case speed < q.SlowBelow || now > clear:
			return slow, true
		}
		return clear, true
	}
	if !hasOcc {
		return now, false
	}
	switch {
	case occupancy >= stoppedOccupancy:
		return stopped, true
	case occupancy >= slowOccupancy || now > clear && occupancy >= quietOccupancy:
		return slow, true
	}
	return clear, true
}

// ---- the rule ----

type queueLogic struct {
	cfg   *QueueWarning
	zones map[string]*zoneState
}

func newQueueLogic(cfg *QueueWarning) *queueLogic {
	r := &queueLogic{cfg: cfg, zones: map[string]*zoneState{}}
	for _, d := range cfg.Detectors {
		for _, z := range d.Zones {
			r.zones[zoneKey(d.Name, z)] = &zoneState{level: unknown}
		}
	}
	return r
}

func (r *queueLogic) base() *RuleBase       { return &r.cfg.RuleBase }
func (r *queueLogic) signTexts() []signText { return r.cfg.signTexts() }
func (r *queueLogic) dismiss()              {}

func (r *queueLogic) observe(detector string, ts time.Time, values map[string]any) (used bool) {
	for _, d := range r.cfg.Detectors {
		if d.Name != detector {
			continue
		}
		for _, n := range d.Zones {
			z := r.zones[zoneKey(d.Name, n)]
			if !z.fresh(ts, r.cfg) {
				// What was seen before a gap says nothing about now.
				*z = zoneState{level: unknown}
			}
			if l, ok := r.cfg.judge(z.level, n, values); ok {
				z.seen, used = ts, true
				z.sample(l, r.cfg)
			}
		}
	}
	return used
}

func (z *zoneState) fresh(now time.Time, q *QueueWarning) bool {
	return !z.seen.IsZero() && now.Sub(z.seen) <= time.Duration(q.StaleAfter)
}

// state is how traffic moves in the worst zone. Without a queue it is clear
// only if every zone says so.
func (r *queueLogic) state(now time.Time) level {
	worst, missing := clear, false
	for _, z := range r.zones {
		if z.level == unknown || !z.fresh(now, r.cfg) {
			missing = true
			continue
		}
		worst = max(worst, z.level)
	}
	if worst == clear && missing {
		return unknown
	}
	return worst
}

func (r *queueLogic) report(state level, values map[string]any) {
	values["queue_state"] = state.String()
	if state != unknown {
		values["queue"] = state != clear
	}
}
