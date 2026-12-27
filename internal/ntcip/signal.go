package ntcip

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// NTCIP 1202 objects, all of them in versions 1, 2 and 3 but for
// ringStatus, which came with version 2.
const (
	maxPhases      = asc + ".1.1.0"
	phaseEntry     = asc + ".1.2.1" // walk .2, pedestrian clear .3, minimum green .4, maximum .6, yellow .8, red .9, options .21, ring .22
	phaseStatus    = asc + ".1.4.1" // by groups of eight phases
	statusYellows  = phaseStatus + ".3"
	statusGreens   = phaseStatus + ".4"
	statusPedClear = phaseStatus + ".6"
	statusWalks    = phaseStatus + ".7"
	statusVehCalls = phaseStatus + ".8"
	statusPedCalls = phaseStatus + ".9"

	maxDetectors    = asc + ".2.1.0"
	detectorEntry   = asc + ".2.2.1" // options .2, phase .4
	detectorGroups  = asc + ".2.4.1" // active .2, alarms .3
	volumeSequence  = asc + ".2.5.1.0"
	volumePeriod    = asc + ".2.5.2.0"
	volumeDetectors = asc + ".2.5.3.0"
	volumeEntry     = asc + ".2.5.4.1" // volume .1, occupancy .2

	unitBackupTime    = asc + ".3.3.0"
	unitControlStatus = asc + ".3.5.0"
	unitFlashStatus   = asc + ".3.6.0"
	unitAlarmStatus2  = asc + ".3.7.0"
	unitAlarmStatus1  = asc + ".3.8.0"
	shortAlarmStatus  = asc + ".3.9.0"

	operationalMode      = asc + ".4.1.0"
	maxPatterns          = asc + ".4.5.0"
	patternEntry         = asc + ".4.7.1" // cycle .2, offset .3, split .4, sequence .5
	maxSplits            = asc + ".4.8.0"
	splitEntry           = asc + ".4.9.1" // time .3, coordinated .5
	coordPatternStatus   = asc + ".4.10.0"
	localFreeStatus      = asc + ".4.11.0"
	systemPatternControl = asc + ".4.14.0"

	maxPreempts  = asc + ".6.1.0"
	preemptState = asc + ".6.2.1.16"

	sequenceData      = asc + ".7.3.1.3"
	ringStatus        = asc + ".7.6.1.1"
	maxOverlapGroups  = asc + ".9.3.0"
	overlapGroupGreen = asc + ".9.4.1.4"

	globalSetID = global + ".1.1.0"

	// NTCIP 1211.
	requestID          = scp + ".1.1.1.2"
	requestVehicle     = scp + ".1.1.1.3"
	requestStatus      = scp + ".1.1.1.9"
	prgPriorityRequest = scp + ".2.1.0"
	maxStrategies      = scp + ".3.4.0"
	strategyEntry      = scp + ".3.5.1" // phases .2, description .5
)

const (
	patternFree = 254
	// PatternFlash is the pattern number for flashing.
	PatternFlash = 255
)

var (
	controlSources = names("other", "system", "standby", "backup", "manual", "timebase", "interconnect", "interconnect_backup")
	flashStates    = names("other", "none", "automatic", "cabinet", "fault_monitor", "mmu", "startup", "preempt")
	freeReasons    = names("other", "", "commanded", "transition", "input", "by_plan", "bad_plan", "bad_cycle_time", "split_overrun", "invalid_offset", "failed")
	preemptStates  = names("other", "inactive", "waiting", "entry", "track", "dwell", "linked", "exit", "too_long")
	requestStates  = names("idle", "queued", "overridden", "active", "canceling", "overriding", "not_overridden", "canceled", "too_soon",
		"expired", "too_late", "no_such_strategy", "completed", "no_change_needed", "in_flash")
)

// SignalInfo describes an intersection, for people who watch it.
type SignalInfo struct {
	Phases   []SignalPhase   `json:"phases"`
	Rings    [][]int         `json:"rings"` // phases in their usual order
	Patterns []SignalPattern `json:"patterns"`
	Preempts int             `json:"preempts,omitempty"`
	// BackupTime is after how many seconds without word from a system the
	// controller goes back to its own schedule; 0 for never.
	BackupTime int              `json:"backupTime"`
	Strategies []SignalStrategy `json:"strategies,omitempty"` // of signal priority
	Detectors  []SignalDetector `json:"detectors,omitempty"`
}

// SignalDetector is a vehicle detector that serves a phase.
type SignalDetector struct {
	Detector int `json:"detector"`
	Phase    int `json:"phase"`
	// Calls says that a vehicle on it asks for a green. One that only
	// extends the green is mostly well before the stop line.
	Calls bool `json:"calls"`
}

// SignalPhase is a movement; times are in seconds.
type SignalPhase struct {
	Phase    int     `json:"phase"`
	Ring     int     `json:"ring"`
	MinGreen int     `json:"minGreen"`
	MaxGreen int     `json:"maxGreen"`
	Walk     int     `json:"walk,omitempty"`
	PedClear int     `json:"pedClear,omitempty"`
	Yellow   float64 `json:"yellow"`
	Red      float64 `json:"red"`
}

// SignalPattern is a timing plan that is programmed.
type SignalPattern struct {
	Pattern     int   `json:"pattern"`
	Cycle       int   `json:"cycle"`
	Offset      int   `json:"offset"`
	Splits      []int `json:"splits,omitempty"`      // seconds, in the order of Phases
	Coordinated []int `json:"coordinated,omitempty"` // phases
}

// SignalStrategy is a movement that vehicles can ask priority for.
type SignalStrategy struct {
	Strategy int    `json:"strategy"`
	Text     string `json:"text"`
	Phases   []int  `json:"phases"`
}

// signalMemory is what a client remembers of a controller between reads.
type signalMemory struct {
	info    *SignalInfo
	infoAt  time.Time
	setID   int64
	given   bool  // SignalAttributes gave the info
	phases  int64 // that the controller has room for
	groups  int
	extra   int // groups of overlaps
	report  reporter
	readAt  time.Time
	greens  map[int]time.Time // since when; zero if it was on when first seen
	counted int64             // volumeOccupancySequence reported last, plus one
	hold    *patternHold
	request byte
	events  eventMemory
}

// patternHold is a pattern that a person asked for. It is commanded again
// and again, so that the controller goes back to its own schedule when this
// program stops.
type patternHold struct {
	pattern int
	until   time.Time
	renew   time.Time
}

// reporter leaves out values that are as they were, except once in a while.
type reporter struct {
	last   map[string]any
	fullAt time.Time
}

func (r *reporter) due(now time.Time) bool { return now.Sub(r.fullAt) >= fullReport }

func (r *reporter) changed(all map[string]any, now time.Time) map[string]any {
	out, full := map[string]any{}, r.due(now)
	for k, x := range all {
		if old, ok := r.last[k]; full || !ok || old != x {
			out[k] = x
		}
	}
	if r.last = all; full {
		r.fullAt = now
	}
	return out
}

const (
	fullReport  = time.Minute // every value is reported at least so often
	maxSplitRow = 40          // patterns whose splits are described
)

func at(oid string, index ...int) string {
	for _, n := range index {
		oid += "." + strconv.Itoa(n)
	}
	return oid
}

// bits lists what is on in groups of eight, from 1.
func bits(v values, column string, groups int) []int {
	out := []int{}
	for g := 1; g <= groups; g++ {
		n, _ := v.num(at(column, g))
		for i := range 8 {
			if n>>i&1 == 1 {
				out = append(out, (g-1)*8+i+1)
			}
		}
	}
	return out
}

func list(numbers []int) string {
	s := make([]string, len(numbers))
	for i, n := range numbers {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ", ")
}

// ReadSignal reads a traffic signal controller (NTCIP 1202). Most values
// change seldom, so it reports those that did, and all of them once a
// minute:
//
//	phases_green, phases_yellow, phases_walk, phases_ped_clear, vehicle_calls, ped_calls, overlaps_green  numbers, like "2, 6"
//	phase2.green         seconds that its last green took, as precise as the reads are frequent
//	phase2.ended_by      gap_out, max_out or force_off (version 2 on)
//	pattern, plan        254 is free and 255 flash; plan says it in words
//	control, free_reason, flash, alarms, failed_detectors
//	preempt, preempt_state
//	detector1.volume, detector1.flow, detector1.occupancy   once per period of the controller
//	command, command_minutes_left   the pattern held for ShowPattern
//	priority_requests    open requests (NTCIP 1211)
//	clock_error          seconds that its clock is ahead
//
// Reading the alarms clears "power restart" and "local cycle zero", as the
// standard has it, so a second system would not see those two.
func (c *Client) ReadSignal() (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := &c.signal
	now := c.now()
	if m.info == nil || now.Sub(m.infoAt) > fullReport {
		if err := c.signalInfo(now); err != nil {
			return nil, []error{err}
		}
	}
	oids := []string{unitControlStatus, unitFlashStatus, unitAlarmStatus1, unitAlarmStatus2, shortAlarmStatus, coordPatternStatus,
		localFreeStatus, systemPatternControl, volumeSequence}
	for g := 1; g <= m.groups; g++ {
		for _, column := range []string{statusYellows, statusGreens, statusPedClear, statusWalks, statusVehCalls, statusPedCalls} {
			oids = append(oids, at(column, g))
		}
	}
	for g := 1; g <= m.extra; g++ {
		oids = append(oids, at(overlapGroupGreen, g))
	}
	for n := 1; n <= m.info.Preempts; n++ {
		oids = append(oids, at(preemptState, n))
	}
	for r := range m.info.Rings {
		oids = append(oids, at(ringStatus, r+1))
	}
	if len(m.info.Strategies) > 0 {
		for n := 1; n <= 10; n++ {
			oids = append(oids, at(requestStatus, n))
		}
	}
	v, err := c.get(oids...)
	if err != nil {
		m.greens, m.readAt = nil, time.Time{} // what went on meanwhile isn't known
		return nil, []error{err}
	}
	if _, ok := v.num(at(statusGreens, 1)); !ok {
		return nil, []error{errors.New("the device answers but does not say which phases are green (NTCIP 1202)")}
	}
	out := map[string]any{}
	green := bits(v, statusGreens, m.groups)
	out["phases_green"] = list(green)
	out["phases_yellow"] = list(bits(v, statusYellows, m.groups))
	out["phases_walk"] = list(bits(v, statusWalks, m.groups))
	out["phases_ped_clear"] = list(bits(v, statusPedClear, m.groups))
	out["vehicle_calls"] = list(bits(v, statusVehCalls, m.groups))
	out["ped_calls"] = list(bits(v, statusPedCalls, m.groups))
	if m.extra > 0 {
		out["overlaps_green"] = list(bits(v, overlapGroupGreen, m.extra))
	}
	signalState(v, m.info.Preempts, out)
	if n, ok := v.num(at(requestStatus, 1)); ok {
		open := 0
		for i := 1; i <= 10; i++ {
			if n, _ = v.num(at(requestStatus, i)); n >= 2 && n <= 7 || n == 14 {
				open++
			}
		}
		out["priority_requests"] = float64(open)
	}
	var errs []error
	if err := c.keepHold(v, now, out); err != nil {
		errs = append(errs, err)
	}
	if m.report.due(now) {
		extra, err := c.signalDetail(now)
		if err != nil {
			errs = append(errs, err)
		}
		for k, x := range extra {
			out[k] = x
		}
	}

	report := m.report.changed(out, now)
	m.endedGreens(v, green, now, report)
	if err := c.signalVolumes(v, report); err != nil {
		errs = append(errs, err)
	}
	return report, errs
}

// signalState puts what the controller is doing into words.
func signalState(v values, preempts int, out map[string]any) {
	if n, ok := v.num(unitControlStatus); ok {
		out["control"] = controlSources(n)
	}
	if n, ok := v.num(unitFlashStatus); ok {
		out["flash"] = flashStates(n)
	}
	if n, ok := v.num(coordPatternStatus); ok && n > 0 {
		out["pattern"], out["plan"] = float64(n), planName(int(n))
	}
	if n, ok := v.num(localFreeStatus); ok {
		out["free_reason"] = freeReasons(n)
	}
	active, state := []int{}, "inactive"
	for n := 1; n <= preempts; n++ {
		if s, ok := v.num(at(preemptState, n)); ok && s != 2 {
			if active = append(active, n); s > 3 && s < 9 || state == "inactive" {
				state = preemptStates(s)
			}
		}
	}
	if preempts > 0 {
		out["preempt"], out["preempt_state"] = list(active), state
	}
	one, _ := v.num(unitAlarmStatus1)
	two, _ := v.num(unitAlarmStatus2)
	short, _ := v.num(shortAlarmStatus)
	out["alarms"] = signalAlarms(one, two, short)
}

// signalAlarms puts unitAlarmStatus1, unitAlarmStatus2 and shortAlarmStatus
// into words.
func signalAlarms(one, two, short int64) string {
	alarms := []string{}
	for _, a := range []struct {
		value int64
		bit   int
		text  string
	}{{one, 0, "cycle fault"}, {one, 1, "coordination fault"}, {one, 2, "coordination failed"},
		{one, 3, "a call is not served"}, {one, 4, "MMU flash"}, {one, 5, "cabinet flash"},
		{one, 6, "running free against the plan"},
		{two, 0, "power restart"}, {two, 1, "low battery"}, {two, 2, "cabinet bus fault"},
		{two, 3, "external start"}, {two, 4, "timing stopped"},
		{short, 4, "not in step"}, {short, 5, "detector fault"}, {short, 6, "alarm input"}} {
		if a.value>>a.bit&1 == 1 {
			alarms = append(alarms, a.text)
		}
	}
	return strings.Join(alarms, ", ")
}

func planName(n int) string {
	switch n {
	case 0:
		return ""
	case patternFree:
		return "free"
	case PatternFlash:
		return "flash"
	}
	return fmt.Sprintf("pattern %d", n)
}

// endedGreens reports the greens that ended since the last read.
func (m *signalMemory) endedGreens(v values, green []int, now time.Time, out map[string]any) {
	first := m.readAt.IsZero()
	if m.greens == nil {
		m.greens = map[int]time.Time{}
	}
	for _, p := range green {
		if _, ok := m.greens[p]; !ok {
			if m.greens[p] = now; first {
				m.greens[p] = time.Time{}
			}
		}
	}
	for p, since := range m.greens {
		if slices.Contains(green, p) {
			continue
		}
		delete(m.greens, p)
		if since.IsZero() {
			continue
		}
		name := fmt.Sprintf("phase%d", p)
		out[name+".green"] = math.Round(now.Sub(since).Seconds()*10) / 10
		for _, x := range m.info.Phases {
			if s, ok := v.num(at(ringStatus, x.Ring)); ok && x.Phase == p && x.Ring > 0 {
				for bit, why := range map[int]string{3: "gap_out", 4: "max_out", 5: "force_off"} {
					if s>>bit&1 == 1 {
						out[name+".ended_by"] = why
					}
				}
			}
		}
	}
	m.readAt = now
}

// signalVolumes reports the counts of the detectors when a period is over.
func (c *Client) signalVolumes(v values, out map[string]any) error {
	m := &c.signal
	seq, ok := v.num(volumeSequence)
	if !ok || m.counted == seq+1 {
		return nil
	}
	first := m.counted == 0
	if m.counted = seq + 1; first {
		return nil // the period may be long over
	}
	head, err := c.get(volumeDetectors, volumePeriod)
	if err != nil {
		return err
	}
	count, _ := head.num(volumeDetectors)
	period, _ := head.num(volumePeriod)
	var oids []string
	for d := 1; d <= int(count); d++ {
		oids = append(oids, at(detectorEntry+".2", d), at(volumeEntry+".1", d), at(volumeEntry+".2", d))
	}
	if v, err = c.get(oids...); err != nil {
		return err
	}
	for d := 1; d <= int(count); d++ {
		options, _ := v.num(at(detectorEntry+".2", d))
		occ, has := v.num(at(volumeEntry+".2", d))
		if has && occ > 200 {
			continue // a fault code; failed_detectors tells
		}
		name := fmt.Sprintf("detector%d", d)
		if n, ok := v.num(at(volumeEntry+".1", d)); ok && options&1 != 0 && n < 255 {
			out[name+".volume"] = float64(n)
			if period > 0 {
				out[name+".flow"] = float64(n * 3600 / period)
			}
		}
		if has && options&2 != 0 {
			out[name+".occupancy"] = float64(occ) / 2
		}
	}
	return nil
}

// signalDetail reads what need not be read every time.
func (c *Client) signalDetail(now time.Time) (map[string]any, error) {
	v, err := c.get(maxDetectors, globalTime)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if n, ok := v.num(globalTime); ok && n > 0 {
		out["clock_error"] = float64(n - now.Unix())
	}
	n, _ := v.num(maxDetectors)
	var oids []string
	for g := 1; g <= int(n+7)/8; g++ {
		oids = append(oids, at(detectorGroups+".3", g))
	}
	if v, err = c.get(oids...); err != nil {
		return out, err
	}
	out["failed_detectors"] = list(bits(v, detectorGroups+".3", len(oids)))
	return out, nil
}

// signalInfo learns how the intersection is programmed, unless that is
// known and the controller says it is the same.
func (c *Client) signalInfo(now time.Time) error {
	m := &c.signal
	v, err := c.get(globalSetID, maxPhases, maxDetectors, maxPatterns, maxSplits, maxPreempts, maxOverlapGroups, unitBackupTime, maxStrategies)
	if err != nil {
		return err
	}
	num := func(oid string) int { n, _ := v.num(oid); return int(n) }
	detectors := num(maxDetectors)
	id, _ := v.num(globalSetID)
	if m.info != nil && id != 0 && id == m.setID {
		if m.infoAt = now; m.info.BackupTime != num(unitBackupTime) {
			m.info.BackupTime, m.given = num(unitBackupTime), false
		}
		return nil
	}
	info := &SignalInfo{Preempts: num(maxPreempts), BackupTime: num(unitBackupTime), Patterns: []SignalPattern{}}
	phases := num(maxPhases)
	if phases == 0 {
		return errors.New("the device answers but has no phases (NTCIP 1202)")
	}
	patterns, splits, strategies := num(maxPatterns), num(maxSplits), num(maxStrategies)
	m.extra = num(maxOverlapGroups)

	var oids []string
	for p := 1; p <= phases; p++ {
		for _, k := range []int{2, 3, 4, 6, 8, 9, 21, 22} {
			oids = append(oids, at(phaseEntry, k, p))
		}
	}
	for n := 1; n <= patterns; n++ {
		for k := 2; k <= 4; k++ {
			oids = append(oids, at(patternEntry, k, n))
		}
	}
	for n := 1; n <= strategies; n++ {
		oids = append(oids, at(strategyEntry, 2, n), at(strategyEntry, 5, n))
	}
	if v, err = c.get(oids...); err != nil {
		return err
	}
	rings, highest := 0, 0
	for p := 1; p <= phases; p++ {
		x := SignalPhase{Phase: p, Ring: num(at(phaseEntry, 22, p)), MinGreen: num(at(phaseEntry, 4, p)), MaxGreen: num(at(phaseEntry, 6, p)),
			Walk: num(at(phaseEntry, 2, p)), PedClear: num(at(phaseEntry, 3, p)), Yellow: float64(num(at(phaseEntry, 8, p))) / 10, Red: float64(num(at(phaseEntry, 9, p))) / 10}
		if options, ok := v.num(at(phaseEntry, 21, p)); ok && options&1 == 0 || x.Ring == 0 {
			continue
		}
		info.Phases = append(info.Phases, x)
		rings, highest = max(rings, x.Ring), p
	}
	if len(info.Phases) == 0 {
		return errors.New("the controller has no phase in use")
	}
	m.groups = (highest + 7) / 8
	ask := []string{}
	for n := 1; n <= patterns; n++ {
		cycle := num(at(patternEntry, 2, n))
		if cycle == 0 {
			continue
		}
		info.Patterns = append(info.Patterns, SignalPattern{Pattern: n, Cycle: cycle, Offset: num(at(patternEntry, 3, n))})
		if s := num(at(patternEntry, 4, n)); s >= 1 && s <= splits && len(info.Patterns) <= maxSplitRow {
			for _, x := range info.Phases {
				ask = append(ask, at(splitEntry, 3, s, x.Phase), at(splitEntry, 5, s, x.Phase))
			}
		}
	}
	for n := 1; n <= strategies; n++ {
		s := SignalStrategy{Strategy: n, Phases: []int{}}
		served, _ := v.bytes(at(strategyEntry, 2, n))
		text, _ := v.bytes(at(strategyEntry, 5, n))
		for _, b := range served {
			s.Phases = append(s.Phases, int(b))
		}
		if s.Text = strings.ToValidUTF8(string(text), "?"); len(served) > 0 {
			info.Strategies = append(info.Strategies, s)
		}
	}
	for r := 1; r <= rings; r++ {
		ask = append(ask, at(sequenceData, 1, r))
	}
	for d := 1; d <= detectors; d++ {
		ask = append(ask, at(detectorEntry, 2, d), at(detectorEntry, 4, d))
	}
	more, err := c.get(ask...)
	if err != nil {
		return err
	}
	for i := range info.Patterns {
		x := &info.Patterns[i]
		s := num(at(patternEntry, 4, x.Pattern))
		for _, p := range info.Phases {
			if t, ok := more.num(at(splitEntry, 3, s, p.Phase)); ok {
				x.Splits = append(x.Splits, int(t))
			}
			if on, _ := more.num(at(splitEntry, 5, s, p.Phase)); on != 0 {
				x.Coordinated = append(x.Coordinated, p.Phase)
			}
		}
		if len(x.Splits) != len(info.Phases) {
			x.Splits = nil
		}
	}
	for r := 1; r <= rings; r++ {
		order := []int{}
		sequence, _ := more.bytes(at(sequenceData, 1, r))
		for _, b := range sequence {
			order = append(order, int(b))
		}
		has := func(p int) bool {
			return slices.ContainsFunc(info.Phases, func(x SignalPhase) bool { return x.Phase == p && x.Ring == r })
		}
		order = slices.DeleteFunc(order, func(p int) bool { return !has(p) })
		if len(order) == 0 {
			for _, x := range info.Phases {
				if x.Ring == r {
					order = append(order, x.Phase)
				}
			}
		}
		info.Rings = append(info.Rings, order)
	}
	for d := 1; d <= detectors; d++ {
		options, _ := more.num(at(detectorEntry, 2, d))
		if p, _ := more.num(at(detectorEntry, 4, d)); p > 0 {
			info.Detectors = append(info.Detectors, SignalDetector{Detector: d, Phase: int(p), Calls: options>>7&1 == 1})
		}
	}
	m.info, m.infoAt, m.setID, m.given = info, now, id, false
	return nil
}

// SignalAttributes returns the description of the intersection when it is
// new, or nil.
func (c *Client) SignalAttributes() *SignalInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.signal.given || c.signal.info == nil {
		return nil
	}
	c.signal.given = true
	info := *c.signal.info
	return &info
}

// PatternCommand asks for a timing plan. Pattern 0 gives control back to
// the controller's own schedule.
type PatternCommand struct {
	Pattern int
	Minutes int
}

const (
	defaultHold = 60
	maxHold     = 24 * 60
)

// ParsePattern reads a command: 3, "free", "flash", null (to give control
// back), or an object with minutes too.
func ParsePattern(b json.RawMessage) (PatternCommand, error) {
	bad := errors.New(`a pattern is a number, "free", "flash", null to give control back, or like {"pattern": 3, "minutes": 30}`)
	p := PatternCommand{Minutes: defaultHold}
	var object struct {
		Pattern json.RawMessage `json:"pattern"`
		Minutes *int            `json:"minutes"`
	}
	if strings.HasPrefix(strings.TrimSpace(string(b)), "{") {
		if json.Unmarshal(b, &object) != nil || len(object.Pattern) == 0 {
			return p, bad
		}
		if b = object.Pattern; object.Minutes != nil {
			p.Minutes = *object.Minutes
		}
	}
	var v any
	if json.Unmarshal(b, &v) != nil {
		return p, bad
	}
	switch x := v.(type) {
	case nil:
	case float64:
		if x != math.Trunc(x) || x < 1 || x > 253 {
			return p, errors.New("patterns are numbered 1 to 253")
		}
		p.Pattern = int(x)
	case string:
		switch x {
		case "free":
			p.Pattern = patternFree
		case "flash":
			p.Pattern = PatternFlash
		default:
			return p, bad
		}
	default:
		return p, bad
	}
	if p.Minutes < 1 || p.Minutes > maxHold {
		return p, fmt.Errorf("minutes must be 1 to %d", maxHold)
	}
	return p, nil
}

// HoldPattern has the controller run a pattern for a while. The controller
// must hear of it again within its backup time, or it goes back to its own
// schedule; ReadSignal does that, so it has to be called at least three
// times in that time, which every tells.
func (c *Client) HoldPattern(p PatternCommand, every time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := &c.signal
	v, err := c.get(unitBackupTime, operationalMode, systemPatternControl, maxPatterns)
	if err != nil {
		return err
	}
	now, _ := v.num(systemPatternControl)
	theirs := now != 0 && (m.hold == nil || int(now) != m.hold.pattern)
	if p.Pattern == 0 {
		if theirs {
			return fmt.Errorf("another system has the controller on %s; it was left alone", planName(int(now)))
		}
		if err := c.set(systemPatternControl, 0); err != nil {
			return err
		}
		m.hold = nil
		return nil
	}
	backup, _ := v.num(unitBackupTime)
	manual, _ := v.num(operationalMode)
	count, _ := v.num(maxPatterns)
	switch {
	case backup == 0:
		return errors.New("the controller has no backup time (unitBackupTime is 0), so nothing would end the command if this edge node stopped; set one on the controller first")
	case time.Duration(backup)*time.Second < 3*every:
		return fmt.Errorf("the controller's backup time of %d s is too short for a reading every %s; read it more often", backup, every)
	case manual != 0:
		return fmt.Errorf("the controller is set to %s by hand, which goes before this command", planName(int(manual)))
	case theirs:
		return fmt.Errorf("another system has the controller on %s", planName(int(now)))
	case p.Pattern < patternFree && p.Pattern > int(count):
		return fmt.Errorf("the controller has patterns up to %d", count)
	}
	if p.Pattern < patternFree {
		v, err := c.get(at(patternEntry, 2, p.Pattern))
		if err != nil {
			return err
		}
		if cycle, _ := v.num(at(patternEntry, 2, p.Pattern)); cycle == 0 {
			return fmt.Errorf("pattern %d is not programmed on the controller", p.Pattern)
		}
	}
	if err := c.set(systemPatternControl, p.Pattern); err != nil {
		return err
	}
	at := c.now()
	m.hold = &patternHold{p.Pattern, at.Add(time.Duration(p.Minutes) * time.Minute), at.Add(time.Duration(backup) * time.Second / 3)}
	// It takes the controller a moment to act on it, so the next readings
	// tell by control and plan whether it does.
	if v, err = c.get(systemPatternControl); err != nil {
		return err
	}
	if n, ok := v.num(systemPatternControl); ok && int(n) != p.Pattern {
		m.hold = nil
		return errors.New("the controller took the command but does not keep it")
	}
	return nil
}

// keepHold renews the command, ends it when its time is over, and drops it
// when somebody else took over.
func (c *Client) keepHold(v values, now time.Time, out map[string]any) error {
	m := &c.signal
	n, ok := v.num(systemPatternControl)
	if h := m.hold; h != nil && ok {
		switch {
		case int(n) != h.pattern:
			// Another system, or the controller lost our word for too long.
			m.hold = nil
		case !now.Before(h.until):
			if err := c.set(systemPatternControl, 0); err != nil {
				return fmt.Errorf("could not give control back yet: %w", err)
			}
			m.hold, n = nil, 0
		case !now.Before(h.renew):
			if err := c.set(systemPatternControl, h.pattern); err != nil {
				return fmt.Errorf("could not renew the command for %s: %w", planName(h.pattern), err)
			}
			h.renew = now.Add(time.Duration(m.info.BackupTime) * time.Second / 3)
		}
	}
	if ok {
		out["command"] = planName(int(n))
	}
	if left := 0.0; ok {
		if m.hold != nil {
			left = math.Ceil(m.hold.until.Sub(now).Minutes())
		}
		out["command_minutes_left"] = left
	}
	return nil
}

// PriorityRequest asks for a green for a vehicle (NTCIP 1211).
type PriorityRequest struct {
	Strategy int    `json:"strategy"`
	Arrive   int    `json:"arrive"` // seconds from now that it reaches the stop line
	Depart   int    `json:"depart"` // and is through; default 10 later
	Vehicle  string `json:"vehicle"`
	Class    int    `json:"class"` // 1 goes before all others, 10 (the default) after them
	Level    int    `json:"level"`
}

// ParsePriority reads a request, like {"strategy": 4, "arrive": 30,
// "vehicle": "BUS-12"}.
func ParsePriority(b json.RawMessage) (PriorityRequest, error) {
	var q PriorityRequest
	if json.Unmarshal(b, &q) != nil {
		return q, errors.New(`a priority request is like {"strategy": 4, "arrive": 30, "depart": 40, "vehicle": "BUS-12"}`)
	}
	if q.Depart == 0 {
		q.Depart = q.Arrive + 10
	}
	if q.Class == 0 {
		q.Class = 10
	}
	if q.Level == 0 {
		q.Level = 10
	}
	switch {
	case q.Strategy < 1 || q.Strategy > 255:
		return q, errors.New("strategy must be 1 to 255; the controller lists its strategies")
	case q.Arrive < 1 || q.Arrive > 600 || q.Depart < q.Arrive || q.Depart > 900:
		return q, errors.New("arrive must be 1 to 600 seconds, and depart not before it")
	case q.Class < 1 || q.Class > 10 || q.Level < 1 || q.Level > 10:
		return q, errors.New("class and level must be 1 to 10")
	case len(q.Vehicle) > 17:
		return q, errors.New("vehicle holds 17 characters")
	}
	return q, nil
}

// RequestPriority sends a request. The controller decides what comes of it.
func (c *Client) RequestPriority(q PriorityRequest) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := &c.signal
	v, err := c.get(maxStrategies)
	if err != nil {
		return err
	}
	switch n, ok := v.num(maxStrategies); {
	case !ok:
		return errors.New("the controller has no signal priority (NTCIP 1211)")
	case q.Strategy > int(n):
		return fmt.Errorf("the controller has strategies up to %d", n)
	}
	if m.request++; m.request == 0 {
		m.request = 1
	}
	vehicle := fmt.Sprintf("%-17s", q.Vehicle)
	b := append([]byte{m.request}, vehicle...)
	b = append(b, byte(q.Class), byte(q.Level), byte(q.Strategy))
	b = binary.BigEndian.AppendUint16(b, uint16(q.Arrive))
	b = binary.BigEndian.AppendUint16(b, uint16(q.Depart))
	if err := c.set(prgPriorityRequest, b); err != nil {
		var refusal *setError
		if errors.As(err, &refusal) && refusal.full() {
			return errors.New("the controller has no room for another request")
		}
		return err
	}
	// Its table tells what became of it. (The standard's own message for
	// that has a size that doesn't fit its fields.)
	var oids []string
	for n := 1; n <= 10; n++ {
		oids = append(oids, at(requestID, n), at(requestVehicle, n), at(requestStatus, n))
	}
	if v, err = c.get(oids...); err != nil {
		return err
	}
	for n := 1; n <= 10; n++ {
		id, _ := v.num(at(requestID, n))
		who, _ := v.bytes(at(requestVehicle, n))
		if s, _ := v.num(at(requestStatus, n)); byte(id) == m.request && string(who) == vehicle && s > 7 && s != 13 && s != 14 {
			return fmt.Errorf("the controller turned the request down: %s", strings.ReplaceAll(requestStates(s), "_", " "))
		}
	}
	return nil
}
