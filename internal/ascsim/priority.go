package ascsim

import (
	"encoding/binary"
	"slices"
	"time"

	"github.com/gosnmp/gosnmp"
)

// The states of a priority request (priorityRequestStatusInPRS of NTCIP
// 1211).
const (
	reqIdle          = 1
	reqReady         = 2
	reqOverridden    = 3
	reqActive        = 4
	reqCanceled      = 8
	reqReservice     = 9
	reqLived         = 10
	reqTimer         = 11
	reqStrategy      = 12
	reqCompleted     = 13
	reqNotNeeded     = 14
	reqFlash         = 15
	maxRequests      = 10
	noVehicle        = "INVALID-VEH-ID-##"
	maxReserviceTime = 65535
)

type request struct {
	id, class, level, strategy int
	vehicle                    string
	arrive, depart             int // seconds after the message
	received                   int // tick
	asked                      int // when, by the vehicle's own clock; 0 if it didn't say
	status                     int
	served                     bool // its phases were green when it was due
	altered                    bool // the timing was changed for it
}

type priority struct {
	requests  [maxRequests]request
	reservice int // ticks since the last strategy was completed
	adjusted  [maxRings]int
	extended  [maxPhases + 1]int // longer maximums, in tenths
	lastPhase [maxRings]int
	buffer    *request // whose status was asked for
}

// strategies is what vehicles can ask for: a movement, by its phases.
var strategies = [maxStrategies]struct {
	phases, omits, pedOmits []byte
	text                    string
}{
	{[]byte{2, 6}, nil, nil, "Main road, both ways"},
	{[]byte{2}, nil, nil, "Main road, phase 2"},
	{[]byte{6}, nil, nil, "Main road, phase 6"},
	{[]byte{4, 8}, nil, nil, "Side road, both ways"},
	{[]byte{4}, []byte{3}, nil, "Side road, phase 4, skipping 3"},
	{[]byte{8}, []byte{7}, nil, "Side road, phase 8, skipping 7"},
	{[]byte{1, 6}, nil, nil, "Main road, phase 6 with left turn"},
	{[]byte{5, 2}, nil, nil, "Main road, phase 2 with left turn"},
}

// The messages of NTCIP 1211, all of whole bytes with the high one first.
const (
	msgRequest       = 1
	msgUpdate        = 2
	msgStatusControl = 3
	msgStatusBuffer  = 4
	msgCancel        = 5
	msgClear         = 6
	msgProgram       = 7
	msgRequestAt     = 8
	msgUpdateAt      = 9
)

func parseRequest(b []byte) (request, bool) {
	q := request{id: int(b[0]), vehicle: string(b[1:18]), class: int(b[18]), level: int(b[19]), strategy: int(b[20])}
	ok := q.id > 0 && q.class >= 1 && q.class <= 10 && q.level >= 1 && q.level <= 10 && q.strategy > 0
	if len(b) >= 25 {
		q.arrive, q.depart = int(binary.BigEndian.Uint16(b[21:])), int(binary.BigEndian.Uint16(b[23:]))
		ok = ok && q.arrive > 0 && q.depart > 0
	}
	if len(b) == 29 {
		q.asked = int(binary.BigEndian.Uint32(b[25:]))
	}
	return q, ok
}

func (x *priority) find(q request) *request {
	for i := range x.requests {
		o := &x.requests[i]
		if o.status > reqIdle && o.id == q.id && o.vehicle == q.vehicle && o.class == q.class && o.level == q.level && o.strategy == q.strategy {
			return o
		}
	}
	return nil
}

func (q *request) active() bool { return q.status == reqActive || q.status == reqNotNeeded }

// open tells whether a request can still be served.
func (q *request) open() bool { return q.active() || q.status == reqReady || q.status == reqOverridden }

// message carries out what a vehicle sends, as sections 4.2.3.1 to 4.2.3.6
// of version 2 have it.
func (c *Controller) message(kind int, q request) gosnmp.SNMPError {
	x := &c.prio
	if kind == msgRequest {
		i := slices.IndexFunc(x.requests[:], func(o request) bool { return o.status <= reqIdle })
		if i < 0 {
			return gosnmp.NoSuchName // no room
		}
		q.status = reqReady
		if x.reservice <= c.db.one(reservice+q.class-1)*10 {
			q.status = reqReservice
		}
		x.requests[i] = q
		return gosnmp.NoError
	}
	old := x.find(q)
	if old == nil {
		return gosnmp.NoSuchName
	}
	switch kind {
	case msgUpdate:
		old.arrive, old.depart, old.received, old.asked = q.arrive, q.depart, q.received, q.asked
	case msgStatusControl:
		x.buffer = old
	case msgCancel:
		if old.open() {
			old.status = reqCanceled
		}
	case msgClear:
		if old.open() {
			return gosnmp.GenErr
		}
		*old = request{}
	}
	return gosnmp.NoError
}

// expireRequests lets requests lapse.
func (c *Controller) expireRequests() {
	x := &c.prio
	if x.reservice < maxReserviceTime*10 {
		x.reservice++
	}
	for i := range x.requests {
		q := &x.requests[i]
		if age := c.ticks - q.received; q.status > reqIdle && age >= c.db.one(timeToLive)*10 {
			switch {
			case q.status == reqReady || q.status == reqOverridden:
				q.status, q.received = reqLived, c.ticks // shown for as long again
			case !q.active():
				*q = request{}
			}
		}
	}
}

// prioritize picks the request to serve, and bends the timing for it: a
// green that would end before the vehicle is through lasts longer, and
// the phases in its way get less.
func (c *Controller) prioritize() {
	x := &c.prio
	var best *request
	for i := range x.requests {
		q := &x.requests[i]
		if !q.open() {
			continue
		}
		switch {
		case c.flash != flashNone:
			q.status = reqFlash
			continue
		case q.strategy > maxStrategies || !c.servable(q):
			q.status = reqStrategy
			continue
		}
		// An active one gives way only to a higher class.
		if best == nil || q.class < best.class ||
			q.class == best.class && (q.active() && !best.active() || q.active() == best.active() && q.level < best.level) {
			best = q
		}
	}
	for r := range x.lastPhase {
		if p := c.rings[r].phase; p != x.lastPhase[r] {
			x.lastPhase[r], x.adjusted[r] = p, 0
			x.extended[max(p, 0)] = 0
		}
	}
	for i := range x.requests {
		if q := &x.requests[i]; q != best && q.open() && best != nil && best.class < q.class {
			q.status = reqOverridden
		} else if q != best && q.status == reqOverridden {
			q.status = reqReady
		}
	}
	if best == nil || c.pre.current > 0 {
		return
	}
	since := c.ticks - best.received
	arrive, depart := best.arrive*10-since, best.depart*10-since
	if !best.active() {
		if arrive > 600 {
			return // too early to do anything
		}
		best.status = reqNotNeeded
	}
	phases := strategies[best.strategy-1].phases
	on := true
	for _, b := range phases {
		on = on && c.green(int(b))
	}
	if on && arrive <= 0 {
		best.served = true
	}
	if depart <= 0 && (on || best.served) || best.served && !on {
		best.status = reqCompleted
		best.received = c.ticks
		x.reservice = 0
		return
	}
	if depart < -600 {
		best.status, best.received = reqTimer, c.ticks
		return
	}
	split := max(1, c.plan.split)
	if c.plan.running == 0 {
		split = c.db.pattern.at(max(1, min(maxPatterns, c.db.one(defaultPattern))), patSplit)
	}
	for r := range c.rings {
		g := &c.rings[r]
		p := g.phase
		if p == 0 || g.step != stepGreen || x.adjusted[r] != 0 {
			continue
		}
		reduce, extend := c.db.split1211.at(splitRow(split, p), 1), c.db.split1211.at(splitRow(split, p), 2)
		if slices.Contains(phases, byte(p)) {
			left := int(g.force * 10)
			if c.plan.running == 0 {
				left = c.maximum(p, r) - g.conflict
			}
			// Only if the vehicle can still make this green.
			if left <= 5 && depart > left && depart-left <= extend*10 {
				x.adjusted[r] = depart - left
				if c.plan.running > 0 {
					g.force += float64(depart-left) / 10
				}
				x.extended[p] = depart - left
				best.status, best.altered = reqActive, true
			}
			continue
		}
		if slices.ContainsFunc(phases, func(b byte) bool { return !c.concurrent(p, int(b)) }) && reduce > 0 {
			x.adjusted[r] = -reduce * 10
			if c.plan.running > 0 {
				g.force -= float64(reduce)
			}
			x.extended[p] = -reduce * 10
			best.status, best.altered = reqActive, true
		}
	}
}

func (c *Controller) servable(q *request) bool {
	return !slices.ContainsFunc(strategies[q.strategy-1].phases, func(b byte) bool { return !c.db.enabled(int(b)) })
}

// current is the strategy at work, or 0.
func (x *priority) current() int {
	for _, q := range x.requests {
		if q.active() {
			return q.strategy
		}
	}
	return 0
}

func (x *priority) calls(c *Controller, p int) bool {
	s := x.current()
	return s > 0 && slices.Contains(strategies[s-1].phases, byte(p))
}

func (x *priority) omits(c *Controller, p int) bool {
	s := x.current()
	return s > 0 && slices.Contains(strategies[s-1].omits, byte(p)) && !c.plan.coordinated(c, p)
}

func (x *priority) omitsPed(c *Controller, p int) bool {
	s := x.current()
	return s > 0 && slices.Contains(strategies[s-1].pedOmits, byte(p)) && !c.nonActuated(p)
}

// adjust is what priority adds to a phase's maximum, in tenths.
func (x *priority) adjust(p int) int { return x.extended[p] }

// globalTime is a tick as the seconds that NTCIP 1201 counts.
func (c *Controller) globalTime(tick int) int {
	return int(c.started.Add(time.Duration(tick)*100*time.Millisecond + c.clock).Unix())
}
