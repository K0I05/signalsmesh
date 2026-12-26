// Package ascsim is a simulated traffic signal controller. It runs an
// intersection the way actuated controllers do, with rings and barriers,
// detectors, coordination, preemption and priority, and speaks NTCIP 1202
// over SNMP, strictly by version 1 or 2 of the standard, and NTCIP 1211.
// It shares no code with internal/ntcip, so that a misreading of the
// standards on one side shows up when the two meet.
package ascsim

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/snmpsim"
)

// Config describes a controller.
type Config struct {
	Name           string
	Version        int    // of NTCIP 1202: 1 or 2 (the default)
	Community      string // for reading; default public
	WriteCommunity string // default Community
	V2c            bool   // also answer SNMP version 2c
	NoPriority     bool   // leave out signal priority (NTCIP 1211)
	Traffic        int    // percent of ordinary traffic; 0 means 100, negative none
	Seed           uint64 // of the traffic; 0 for a different one each time

	Now func() time.Time // for tests
}

// Controller is a simulated signal controller.
type Controller struct {
	cfg   Config
	mu    sync.Mutex
	agent *snmpsim.Agent[*Controller]
	rand  *rand.Rand

	started time.Time     // when the current time was tick 0
	ticks   int           // tenths of a second carried out so far
	clock   time.Duration // how far the controller's clock is from ours

	db *database
	tx transaction

	rings    [maxRings]ringState
	phases   [maxPhases + 1]phaseState
	overlaps [maxOverlaps + 1]overlapState
	order    [maxRings][]int // phases by ring, in the running sequence
	groups   [][]int         // concurrency groups, in the order they come
	group    int             // the one being served
	flash    int             // unitFlashStatus
	toFlash  bool            // clearing the intersection for automatic flash
	restart  int             // tenths of start-up flash left

	control controls
	plan    plan
	pre     preemptor
	inputs  inputs
	traffic []*approach
	loops   [maxDetectors + 1]loop
	buttons [maxPedDetectors + 1]loop
	volume  volumes
	prio    priority

	powerOff   bool
	silent     bool
	restarted  bool // Power Restart, until it is read
	cycleZero  bool // Local Cycle Zero, until it is read
	booted     time.Time
	dbMakeID   int
	portFailed bool
}

// inputs are what the cabinet tells the controller.
type inputs struct {
	localFlash, mmuFlash, stopTime, lowBattery bool
	alarms                                     int
	preempt                                    [maxPreempts + 1]bool
}

// controls are the objects by which a central system steers the
// controller. They fall back to zero when it goes quiet.
type controls struct {
	phase       [2][8]int // by group and column of phaseControlGroupTable
	ring        [9]int
	unit        int
	special     [maxSpecial + 1]int
	pattern     int
	sync        int
	syncAt      int // tick at which the system cycle was at zero
	preempt     [maxPreempts + 1]int
	contacted   bool
	lastSet     int
	backup      bool
	specialTime int // from the time base
}

// Columns of the control tables.
const (
	ctlPhaseOmit = 2
	ctlPedOmit   = 3
	ctlHold      = 4
	ctlForceOff  = 5
	ctlVehCall   = 6
	ctlPedCall   = 7

	ctlStopTime     = 2
	ctlRingForceOff = 3
	ctlMax2         = 4
	ctlMaxInhibit   = 5
	ctlPedRecycle   = 6
	ctlRedRest      = 7
	ctlOmitRedClear = 8
)

func (k *controls) onPhase(column, p int) bool {
	return k.phase[(p-1)/8][column]&bit((p-1)%8+1) != 0
}

func (k *controls) onRing(column, r int) bool { return k.ring[column]&bit(r+1) != 0 }

// New makes a controller. It starts up in flash, as after a power cut.
func New(cfg Config) (*Controller, error) {
	switch cfg.Version {
	case 0:
		cfg.Version = 2
	case 1, 2:
	default:
		return nil, errors.New("the version of NTCIP 1202 is 1 or 2")
	}
	if cfg.Traffic == 0 {
		cfg.Traffic = 100
	}
	if cfg.Traffic > 300 {
		return nil, errors.New("traffic is at most 300 percent")
	}
	if cfg.Community == "" {
		cfg.Community = "public"
	}
	if cfg.WriteCommunity == "" {
		cfg.WriteCommunity = cfg.Community
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Seed == 0 {
		cfg.Seed = rand.Uint64()
	}
	c := &Controller{cfg: cfg, started: cfg.Now(), rand: rand.New(rand.NewPCG(cfg.Seed, 1202))}
	_, zone := c.started.Zone()
	c.db = defaults(zone)
	c.agent = &snmpsim.Agent[*Controller]{Device: c, Tree: treeFor(cfg.Version, !cfg.NoPriority), Lock: &c.mu,
		Community: cfg.Community, WriteCommunity: cfg.WriteCommunity, V2c: cfg.V2c, MaxPacket: 1472,
		Awake: func() bool { c.advance(); return !c.powerOff && !c.silent }, Commit: c.commit, Enumerations: enumerations}
	c.traffic = approaches()
	c.boot()
	return c, nil
}

// boot starts the controller, as when power returns. Its parameters stay.
func (c *Controller) boot() {
	c.booted, c.restarted, c.powerOff = c.cfg.Now(), true, false
	c.control, c.plan, c.pre, c.prio, c.tx = controls{}, plan{source: byTimebase, freeWhy: freeOther}, preemptor{}, priority{reservice: maxReserviceTime * 10}, transaction{state: txNormal}
	c.volume = volumes{}
	for p := range c.phases {
		c.phases[p] = phaseState{}
	}
	c.arrange(1)
	c.flash, c.restart = flashStartup, c.db.one(startUpFlash)*10
	if c.restart == 0 {
		c.start()
	}
}

// Serve answers SNMP and keeps the signals running until the context ends.
func (c *Controller) Serve(ctx context.Context, conn net.PacketConn) error {
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				c.mu.Lock()
				c.advance()
				c.mu.Unlock()
			}
		}
	}()
	return c.agent.Serve(ctx, conn)
}

// now is the controller's own clock.
func (c *Controller) now() time.Time {
	return c.started.Add(time.Duration(c.ticks)*100*time.Millisecond + c.clock)
}

// advance carries out everything up to the present.
func (c *Controller) advance() {
	due := int(c.cfg.Now().Sub(c.started) / (100 * time.Millisecond))
	if due-c.ticks > 36000 { // the computer slept; don't live through it
		c.ticks = due - 600
	}
	for c.ticks < due {
		c.ticks++
		if !c.powerOff {
			c.step()
		}
	}
}

// step is a tenth of a second.
func (c *Controller) step() {
	c.drive()
	c.detect()
	if back := c.db.one(backupTime) * 10; c.control.contacted && back > 0 && c.ticks-c.control.lastSet >= back {
		c.control = controls{backup: true, specialTime: c.control.specialTime}
	}
	c.expireRequests()
	if c.restart > 0 {
		if c.restart--; c.restart == 0 && !c.inputs.mmuFlash && !c.inputs.localFlash {
			c.start()
		}
	}
	c.choosePlan()
	c.coordinate()
	c.watchPreempts()
	c.watchFlash()
	c.prioritize()
	if c.flash == flashNone {
		c.runRings()
		c.runOverlaps()
	}
	c.watchCalls()
}

// arrange puts the phases in the order of a sequence.
func (c *Controller) arrange(sequence int) {
	if sequence < 1 || sequence > maxSequences {
		sequence = 1
	}
	c.order, c.groups = c.ordering(sequence)
	for r := range c.rings {
		c.rings[r].place = slices.Index(c.order[r], c.rings[r].phase)
	}
	c.group = 0
	for r := range c.rings {
		if p := max(c.rings[r].phase, c.rings[r].next); p > 0 {
			c.group = c.groupOf(p)
		}
	}
}

func (c *Controller) groupOf(p int) int {
	return max(0, slices.IndexFunc(c.groups, func(g []int) bool { return slices.Contains(g, p) }))
}

func (c *Controller) concurrent(p, q int) bool {
	return slices.Contains(c.db.phase.text(p, concurrency), byte(q))
}

// Flash states (unitFlashStatus).
const (
	flashOther = iota + 1
	flashNone
	flashAutomatic
	flashLocal
	flashFault
	flashMMU
	flashStartup
	flashPreempt
)

// start leaves flash with the phases that startup names.
func (c *Controller) start() {
	c.flash, c.toFlash = flashNone, false
	c.rings = [maxRings]ringState{}
	c.overlaps = [maxOverlaps + 1]overlapState{}
	for p := 1; p <= maxPhases; p++ {
		how, r := c.db.phase.at(p, startup), c.db.phase.at(p, ring)-1
		if !c.db.enabled(p) || how <= startNotOn || r >= maxRings || c.rings[r].phase != 0 {
			continue
		}
		switch g := &c.rings[r]; how {
		case startGreenWalk, startGreenNoWalk:
			c.phases[p].pedCall = how == startGreenWalk && c.db.phase.at(p, walk) > 0
			c.begin(g, r, p)
		case startYellow, startRedClear:
			g.phase, g.step = p, stepYellow
			if how == startRedClear {
				g.step = stepRedClear
			}
		}
	}
	c.settle()
}

// startAt leaves flash with the given phases in green.
func (c *Controller) startAt(phases []int) {
	c.flash, c.toFlash = flashNone, false
	c.rings = [maxRings]ringState{}
	c.overlaps = [maxOverlaps + 1]overlapState{}
	for _, p := range phases {
		if r := c.db.phase.at(p, ring) - 1; c.db.enabled(p) && r < maxRings && c.rings[r].phase == 0 {
			c.begin(&c.rings[r], r, p)
		}
	}
	c.settle()
}

// settle finds the group and the places in the sequence after a start.
func (c *Controller) settle() {
	for r := range c.rings {
		if p := c.rings[r].phase; p > 0 {
			c.group = c.groupOf(p)
		}
	}
	for r := range c.rings {
		c.rings[r].place = slices.Index(c.order[r], c.rings[r].phase)
		if c.rings[r].phase == 0 {
			c.rings[r].place = c.entrance(r, c.group) - 1
		}
	}
}

// watchFlash goes in and out of flash.
func (c *Controller) watchFlash() {
	stop := func(why int) {
		c.flash, c.toFlash = why, false
		c.rings = [maxRings]ringState{}
		c.pre.current = 0
	}
	switch {
	case c.flash == flashStartup && c.restart > 0:
	case c.inputs.mmuFlash:
		stop(flashMMU)
	case c.inputs.localFlash:
		stop(flashLocal)
	case c.flash == flashMMU || c.flash == flashLocal || c.flash == flashStartup:
		c.start()
	case c.pre.current > 0 && !(c.flash == flashAutomatic && c.db.preempt.at(c.pre.current, preControl)&2 != 0):
		if c.flash == flashAutomatic {
			c.exitFlash()
		}
		c.toFlash = false
	case c.plan.wanted == patternFlash && c.flash == flashNone:
		// Clear the intersection first.
		c.toFlash = true
		if !slices.ContainsFunc(c.rings[:], func(g ringState) bool { return g.phase > 0 }) {
			stop(flashAutomatic)
		}
	case c.plan.wanted != patternFlash && c.flash == flashAutomatic:
		c.exitFlash()
	case c.plan.wanted != patternFlash:
		c.toFlash = false
	}
}

func (c *Controller) exitFlash() {
	var exit []int
	for p := 1; p <= maxPhases; p++ {
		if c.db.phase.at(p, options)&optFlashExit != 0 {
			exit = append(exit, p)
		}
	}
	if len(exit) == 0 {
		c.start()
		return
	}
	c.startAt(exit)
}

// Lights is what a signal head shows: any of r, y, g, or empty.
type Lights string

// flashing is what a flashing lamp does now: on for half of each second.
func (c *Controller) flashing() bool { return c.ticks%10 < 5 }

func (c *Controller) String() string {
	return fmt.Sprintf("%s (NTCIP 1202 version %d)", c.cfg.Name, c.cfg.Version)
}
