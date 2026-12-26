package ntcip

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// NTCIP 1210 objects.
const (
	maxSections       = ssm + ".1.1.0"
	sectionName       = ssm + ".1.2.1.3"
	maxIntersections  = ssm + ".2.1.0"
	intersectionEntry = ssm + ".2.2.1" // section .3, description .4
	intersectionState = ssm + ".9.1.1" // see ReadMaster
	sectionControl    = ssm + ".10.1.1"
	manualEnable      = sectionControl + ".1"
	centralEnable     = sectionControl + ".5"
	centralOperation  = sectionControl + ".6"
	patternOutput     = sectionControl + ".15"
	patternMode       = sectionControl + ".17"
	failedCount       = sectionControl + ".23"
	maxMasterPatterns = ssm + ".11.2.0"
	masterCycle       = ssm + ".11.3.1.2" // by section and pattern
	masterBackupTime  = ssm + ".24.2.0"
)

var (
	masterModes = names("other", "schedule_after_algorithm", "algorithm", "schedule", "central", "manual", "none")
	commStates  = names("other", "no_answer", "ok", "not_tried")
)

const (
	enabled        = 2
	commOK         = 3
	describeCycles = 20 // patterns of a section whose cycle is described
)

// MasterInfo describes what a field master looks after.
type MasterInfo struct {
	Sections      []MasterSection      `json:"sections"`
	Intersections []MasterIntersection `json:"intersections"`
	Patterns      int                  `json:"patterns"` // numbered from 1
	BackupTime    int                  `json:"backupTime"`
}

// MasterSection is a group of intersections that run the same pattern.
type MasterSection struct {
	Section int    `json:"section"`
	Name    string `json:"name"`
	Cycles  []int  `json:"cycles"` // seconds, of pattern 1 on; 0 for none given
}

// MasterIntersection is a signal controller of a master.
type MasterIntersection struct {
	Intersection int    `json:"intersection"`
	Section      int    `json:"section"`
	Name         string `json:"name"`
}

type masterMemory struct {
	info   *MasterInfo
	infoAt time.Time
	given  string // the description that MasterAttributes gave last
	report reporter
	holds  map[int]*patternHold // by section
}

// ReadMaster reads a field master for traffic signals (NTCIP 1210). It
// reports values that changed, and all of them once a minute:
//
//	section1.pattern, section1.plan           what the master wants there; standby leaves it to the controllers
//	section1.mode                             who chose it: manual, central, schedule, algorithm or none
//	section1.failed_intersections             that have not answered for long
//	section1.command, section1.command_minutes_left   the pattern held for HoldSection
//	intersection1.communication               ok, no_answer or not_tried
//	intersection1.pattern, .plan, .control, .alarms   while the master reaches it
func (c *Client) ReadMaster() (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := &c.master
	now := c.now()
	if m.info == nil || now.Sub(m.infoAt) > fullReport {
		if err := c.masterInfo(now); err != nil {
			return nil, []error{err}
		}
	}
	var oids []string
	for _, s := range m.info.Sections {
		for _, column := range []string{centralEnable, centralOperation, patternOutput, patternMode, failedCount} {
			oids = append(oids, at(column, s.Section))
		}
	}
	for _, x := range m.info.Intersections {
		for _, k := range []int{1, 2, 3, 4, 5, 11} { // pattern, short alarms, alarms 1 and 2, control, communication
			oids = append(oids, at(intersectionState, k, x.Intersection))
		}
	}
	v, err := c.get(oids...)
	if err != nil {
		return nil, []error{err}
	}
	out := map[string]any{}
	var errs []error
	for _, s := range m.info.Sections {
		name := fmt.Sprintf("section%d.", s.Section)
		if n, ok := v.num(at(patternOutput, s.Section)); ok {
			out[name+"pattern"], out[name+"plan"] = float64(n), masterPlan(n)
		}
		if n, ok := v.num(at(patternMode, s.Section)); ok {
			out[name+"mode"] = masterModes(n)
		}
		if n, ok := v.num(at(failedCount, s.Section)); ok {
			out[name+"failed_intersections"] = float64(n)
		}
		if err := c.keepSection(v, s.Section, now, out); err != nil {
			errs = append(errs, err)
		}
	}
	for _, x := range m.info.Intersections {
		num := func(k int) int64 { n, _ := v.num(at(intersectionState, k, x.Intersection)); return n }
		name := fmt.Sprintf("intersection%d.", x.Intersection)
		comm := num(11)
		if comm == 0 {
			continue
		}
		if out[name+"communication"] = commStates(comm); comm != commOK {
			continue // the rest is from before
		}
		out[name+"pattern"], out[name+"plan"] = float64(num(1)), planName(int(num(1)))
		out[name+"control"] = controlSources(num(5))
		out[name+"alarms"] = signalAlarms(num(3), num(4), num(2))
	}
	return m.report.changed(out, now), errs
}

func masterPlan(n int64) string {
	if n == 0 {
		return "standby"
	}
	return planName(int(n))
}

// masterInfo learns which sections and intersections there are.
func (c *Client) masterInfo(now time.Time) error {
	m := &c.master
	v, err := c.get(maxSections, maxIntersections, maxMasterPatterns, masterBackupTime)
	if err != nil {
		return err
	}
	sections, ok := v.num(maxSections)
	if !ok {
		return errors.New("the device answers but has no sections (NTCIP 1210)")
	}
	count, _ := v.num(maxIntersections)
	patterns, _ := v.num(maxMasterPatterns)
	backup, _ := v.num(masterBackupTime)
	info := &MasterInfo{Sections: []MasterSection{}, Intersections: []MasterIntersection{}, Patterns: int(patterns), BackupTime: int(backup)}
	var oids []string
	for n := 1; n <= int(count); n++ {
		oids = append(oids, at(intersectionEntry, 3, n))
	}
	if v, err = c.get(oids...); err != nil {
		return err
	}
	used := map[int]bool{}
	oids = nil
	for n := 1; n <= int(count); n++ {
		if s, _ := v.num(at(intersectionEntry, 3, n)); s >= 1 && s <= sections {
			info.Intersections = append(info.Intersections, MasterIntersection{Intersection: n, Section: int(s)})
			oids = append(oids, at(intersectionEntry, 4, n))
			used[int(s)] = true
		}
	}
	for s := 1; s <= int(sections); s++ {
		if !used[s] {
			continue
		}
		info.Sections = append(info.Sections, MasterSection{Section: s, Cycles: []int{}})
		oids = append(oids, at(sectionName, s))
		for p := 1; p <= min(describeCycles, int(patterns)); p++ {
			oids = append(oids, at(masterCycle, s, p))
		}
	}
	if v, err = c.get(oids...); err != nil {
		return err
	}
	longest := 64
	if len(info.Intersections) > 80 {
		longest = 20 // attributes hold 16 KiB
	}
	text := func(oid string) string {
		b, _ := v.bytes(oid)
		r := []rune(strings.ToValidUTF8(string(b), "?"))
		return string(r[:min(longest, len(r))])
	}
	for i := range info.Intersections {
		x := &info.Intersections[i]
		x.Name = text(at(intersectionEntry, 4, x.Intersection))
	}
	for i := range info.Sections {
		s := &info.Sections[i]
		s.Name = text(at(sectionName, s.Section))
		for p := 1; p <= min(describeCycles, int(patterns)); p++ {
			n, _ := v.num(at(masterCycle, s.Section, p))
			s.Cycles = append(s.Cycles, int(n))
		}
	}
	m.info, m.infoAt = info, now
	return nil
}

// MasterAttributes returns the description of the master when it is new,
// or nil.
func (c *Client) MasterAttributes() *MasterInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := &c.master
	if m.info == nil {
		return nil
	}
	b, _ := json.Marshal(m.info)
	if string(b) == m.given {
		return nil
	}
	m.given = string(b)
	info := *m.info
	return &info
}

// ParseSection reads which section a command is for, in an object like
// {"section": 1, "pattern": 3, "minutes": 30}.
func ParseSection(b json.RawMessage) (int, PatternCommand, error) {
	var in struct {
		Section int `json:"section"`
	}
	if json.Unmarshal(b, &in) != nil || in.Section < 1 {
		return 0, PatternCommand{}, errors.New(`a command for a field master is like {"section": 1, "pattern": 3, "minutes": 30}`)
	}
	p, err := ParsePattern(b)
	return in.Section, p, err
}

// HoldSection has the master run a pattern in a section for a while. As
// with HoldPattern, the master must hear of it again within its backup
// time, which ReadMaster sees to.
func (c *Client) HoldSection(section int, p PatternCommand, every time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := &c.master
	v, err := c.get(maxSections, maxMasterPatterns, masterBackupTime, at(manualEnable, section), at(centralEnable, section), at(centralOperation, section))
	if err != nil {
		return err
	}
	sections, _ := v.num(maxSections)
	patterns, _ := v.num(maxMasterPatterns)
	backup, _ := v.num(masterBackupTime)
	manual, _ := v.num(at(manualEnable, section))
	on, _ := v.num(at(centralEnable, section))
	now, _ := v.num(at(centralOperation, section))
	theirs := on == enabled && (m.holds[section] == nil || int(now) != m.holds[section].pattern)
	switch {
	case section < 1 || section > int(sections):
		return fmt.Errorf("the master has sections 1 to %d", sections)
	case theirs && p.Pattern == 0:
		return fmt.Errorf("another system has section %d on %s; it was left alone", section, masterPlan(now))
	case p.Pattern == 0:
		if err := c.releaseSection(section); err != nil {
			return err
		}
		delete(m.holds, section)
		return nil
	case backup == 0:
		return errors.New("the master has no backup time (ssmUnitBackupTime is 0), so nothing would end the command if this edge node stopped; set one on the master first")
	case time.Duration(backup)*time.Second < 3*every:
		return fmt.Errorf("the master's backup time of %d s is too short for a reading every %s; read it more often", backup, every)
	case manual == enabled:
		return errors.New("the section is set by hand at the master (manualOperationEnable), which goes before this command")
	case theirs:
		return fmt.Errorf("another system has section %d on %s", section, masterPlan(now))
	case p.Pattern < patternFree && p.Pattern > int(patterns):
		return fmt.Errorf("the master has patterns up to %d", patterns)
	}
	if err := c.command(section, p.Pattern); err != nil {
		return err
	}
	at := c.now()
	if m.holds == nil {
		m.holds = map[int]*patternHold{}
	}
	m.holds[section] = &patternHold{p.Pattern, at.Add(time.Duration(p.Minutes) * time.Minute), at.Add(time.Duration(backup) * time.Second / 3)}
	return nil
}

func (c *Client) command(section, pattern int) error {
	return c.setAll(object{at(centralOperation, section), pattern}, object{at(centralEnable, section), enabled})
}

// releaseSection lets the master choose for itself. Standby would not do: with
// central operation enabled it leaves the intersections on their own.
func (c *Client) releaseSection(section int) error {
	return c.setAll(object{at(centralEnable, section), 1}, object{at(centralOperation, section), 0})
}

// keepSection renews a command, ends it when its time is over, and drops it
// when somebody else took over.
func (c *Client) keepSection(v values, section int, now time.Time, out map[string]any) error {
	m := &c.master
	on, ok := v.num(at(centralEnable, section))
	if !ok {
		return nil
	}
	n, _ := v.num(at(centralOperation, section))
	if h := m.holds[section]; h != nil {
		switch {
		case on != enabled || int(n) != h.pattern:
			delete(m.holds, section)
		case !now.Before(h.until):
			if err := c.releaseSection(section); err != nil {
				return fmt.Errorf("could not give section %d back yet: %w", section, err)
			}
			delete(m.holds, section)
			on = 1
		case !now.Before(h.renew):
			if err := c.command(section, h.pattern); err != nil {
				return fmt.Errorf("could not renew the command for section %d: %w", section, err)
			}
			h.renew = now.Add(time.Duration(m.info.BackupTime) * time.Second / 3)
		}
	}
	command, left := "", 0.0
	if on == enabled {
		command = masterPlan(n)
	}
	if h := m.holds[section]; h != nil {
		left = math.Ceil(h.until.Sub(now).Minutes())
	}
	name := fmt.Sprintf("section%d.", section)
	out[name+"command"], out[name+"command_minutes_left"] = command, left
	return nil
}
