package ascsim

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/gosnmp/gosnmp"
)

//go:embed page.html
var pageHTML []byte

// Web serves a page that shows the intersections and breaks them on
// request. With localOnly it answers only requests addressed to this
// computer, so that a web site can't reach it by pointing a name of its own
// here.
func Web(controllers []*Controller, addresses []string, localOnly bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
		w.Write(pageHTML)
	})
	mux.HandleFunc("GET /api/controllers", func(w http.ResponseWriter, r *http.Request) {
		type entry struct {
			Name    string `json:"name"`
			Address string `json:"address"`
			Version int    `json:"version"`
		}
		list := []entry{}
		for i, c := range controllers {
			list = append(list, entry{c.cfg.Name, addresses[i], c.cfg.Version})
		}
		reply(w, list)
	})
	controller := func(w http.ResponseWriter, r *http.Request) *Controller {
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n < 1 || n > len(controllers) {
			http.Error(w, "no such controller", http.StatusNotFound)
			return nil
		}
		return controllers[n-1]
	}
	mux.HandleFunc("GET /api/controllers/{n}", func(w http.ResponseWriter, r *http.Request) {
		if c := controller(w, r); c != nil {
			reply(w, c.State())
		}
	})
	mux.HandleFunc("GET /api/controllers/{n}/events", func(w http.ResponseWriter, r *http.Request) {
		if c := controller(w, r); c != nil {
			c.stream(w, r)
		}
	})
	mux.HandleFunc("POST /api/controllers/{n}/actions", func(w http.ResponseWriter, r *http.Request) {
		c := controller(w, r)
		if c == nil {
			return
		}
		var a Action
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<12))
		if err == nil {
			err = json.Unmarshal(b, &a)
		}
		if err == nil {
			err = c.Do(a)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reply(w, c.State())
	})
	guarded := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if localOnly && !isLocal(r.Host) {
			http.Error(w, "open this page by localhost or 127.0.0.1", http.StatusForbidden)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

func isLocal(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	a, err := netip.ParseAddr(host)
	return host == "localhost" || err == nil && a.IsLoopback() || host == "[::1]"
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// State is the intersection as it is now.
type State struct {
	PowerOn       bool            `json:"powerOn"`
	Communicating bool            `json:"communicating"`
	Loss          int             `json:"loss"`
	DelayMS       int             `json:"delayMs"`
	Clock         string          `json:"clock"`
	Traffic       int             `json:"traffic"`
	Flash         string          `json:"flash"`
	Control       string          `json:"control"`
	Pattern       int             `json:"pattern"` // 254 free, 255 flash
	Wanted        int             `json:"wanted"`
	FreeWhy       string          `json:"freeWhy"`
	Cycle         int             `json:"cycle"` // 0 without coordination
	Position      float64         `json:"position"`
	Offset        int             `json:"offset"`
	Transition    bool            `json:"transition"`
	Rings         []RingState     `json:"rings"`
	Phases        []PhaseState    `json:"phases"`
	Lights        []string        `json:"lights"` // by channel
	Overlaps      []string        `json:"overlaps"`
	Detectors     []DetectorState `json:"detectors"`
	Preempts      []string        `json:"preempts"`
	Inputs        []bool          `json:"inputs"` // of the preempts
	Requests      []RequestState  `json:"requests"`
	Alarms        []string        `json:"alarms"`
	LocalFlash    bool            `json:"localFlash"`
	MMUFlash      bool            `json:"mmuFlash"`
	StopTime      bool            `json:"stopTime"`
	LowBattery    bool            `json:"lowBattery"`
	Alarm         bool            `json:"alarm"`
	PortFault     bool            `json:"portFault"`
}

type RingState struct {
	Phase int     `json:"phase"`
	Step  string  `json:"step"`
	Time  float64 `json:"time"`
	Next  int     `json:"next"`
	Ended string  `json:"ended"`
}

type PhaseState struct {
	Phase   int     `json:"phase"`
	Color   string  `json:"color"`
	Walk    string  `json:"walk"` // empty without a pedestrian signal
	Call    bool    `json:"call"`
	PedCall bool    `json:"pedCall"`
	Queue   int     `json:"queue"`
	Coming  int     `json:"coming"`
	Waiting int     `json:"waiting"` // on foot
	Start   float64 `json:"start"`   // in the cycle
	Force   float64 `json:"force"`
}

type DetectorState struct {
	Detector int    `json:"detector"`
	On       bool   `json:"on"`
	Fault    string `json:"fault"`
	Failed   bool   `json:"failed"`
}

type RequestState struct {
	Strategy string `json:"strategy"`
	Status   string `json:"status"`
	Arrives  int    `json:"arrives"` // seconds from now
}

var (
	stepNames  = []string{"red", "green", "yellow", "red clearance"}
	pedNames   = []string{"dont", "walk", "clear"}
	faultNames = []string{"none", "stuck", "silent", "chattering", "open loop"}
)

// State returns the intersection as it is now.
func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.advance()
	return c.state()
}

func (c *Controller) state() State {
	name := func(object string, v int) string {
		if names := enumerations[object]; v < len(names) {
			return names[v]
		}
		return ""
	}
	s := State{PowerOn: !c.powerOff, Communicating: !c.silent, Loss: c.agent.Loss, DelayMS: int(c.agent.Delay / time.Millisecond),
		Clock: c.local().Format("Mon 2006-01-02 15:04:05"), Traffic: max(0, c.cfg.Traffic),
		Flash: name("unitFlashStatus", c.flash), Control: name("unitControlStatus", c.plan.source), Pattern: patternFree, Wanted: c.plan.wanted,
		FreeWhy: name("localFreeStatus", c.plan.freeWhy), Transition: c.plan.transitioning,
		Rings: []RingState{}, Phases: []PhaseState{}, Requests: []RequestState{}, Alarms: []string{},
		LocalFlash: c.inputs.localFlash, MMUFlash: c.inputs.mmuFlash, StopTime: c.inputs.stopTime, LowBattery: c.inputs.lowBattery,
		Alarm: c.inputs.alarms != 0, PortFault: c.portFailed}
	if c.flash == flashAutomatic {
		s.Pattern = patternFlash
	} else if c.plan.running > 0 {
		s.Pattern, s.Cycle, s.Position, s.Offset = c.plan.running, c.plan.cycle, c.plan.pos, c.plan.offset
	}
	for r, g := range c.rings {
		if len(c.order[r]) == 0 {
			continue
		}
		why := ""
		for bit, w := range map[int]string{endedGap: "gap", endedMax: "maximum", endedForce: "force-off"} {
			if g.ended == bit {
				why = w
			}
		}
		s.Rings = append(s.Rings, RingState{g.phase, stepNames[g.step], float64(g.t) / 10, g.next, why})
	}
	for _, a := range c.traffic {
		p := a.phase
		x := PhaseState{Phase: p, Color: "red", Queue: a.queue, Coming: len(a.coming), Waiting: a.waiting}
		g := c.ringOf(p)
		if g != nil {
			x.Color = []string{"red", "green", "yellow", "red"}[g.step]
		}
		if c.param(p, walk) > 0 {
			x.Walk = pedNames[pedDont]
			if g != nil && g.step == stepGreen {
				x.Walk = pedNames[g.ped]
			}
		}
		if c.flash == flashNone && c.db.enabled(p) {
			x.Call = !c.green(p) && c.vehicleCall(p)
			x.PedCall = x.Walk != pedNames[pedWalk] && c.pedestrianCall(p)
		}
		if c.plan.running > 0 {
			x.Start, x.Force = c.plan.start[p], c.plan.force[p]
		}
		s.Phases = append(s.Phases, x)
	}
	for n := 1; n <= maxChannels; n++ {
		lit := ""
		if r, y, g := c.lights(n); !c.powerOff {
			for i, on := range []bool{r, y, g} {
				if on {
					lit += "ryg"[i : i+1]
				}
			}
		}
		s.Lights = append(s.Lights, lit)
	}
	for n := 1; n <= maxDetectors; n++ {
		if l := &c.loops[n]; c.db.detector.at(n, detCallPhase) > 0 {
			s.Detectors = append(s.Detectors, DetectorState{n, l.active, faultNames[l.fault], l.failed()})
		}
	}
	for n := 1; n <= maxPreempts; n++ {
		s.Preempts = append(s.Preempts, name("preemptState", c.pre.state(c, n)))
		s.Inputs = append(s.Inputs, c.inputs.preempt[n])
	}
	for _, q := range c.prio.requests {
		if q.status > reqIdle {
			text := fmt.Sprintf("strategy %d", q.strategy)
			if q.strategy <= maxStrategies {
				text = strategies[q.strategy-1].text
			}
			s.Requests = append(s.Requests, RequestState{text, name("priorityRequestStatusInPRS", q.status), q.arrive - (c.ticks-q.received)/10})
		}
	}
	for _, a := range []struct {
		on   bool
		name string
	}{{c.preempted(), "preempt"}, {c.localFree(), "coordination not running"}, {c.anyFailed(), "detector fault"}, {c.overdue(), "a call waits too long"},
		{c.inputs.alarms != 0, "alarm input"}, {c.inputs.lowBattery, "low battery"}, {c.portFailed, "cabinet bus fault"}, {c.inputs.stopTime, "timing stopped"}} {
		if a.on {
			s.Alarms = append(s.Alarms, a.name)
		}
	}
	return s
}

// Action is something a person does to the simulated intersection, or that
// befalls it.
type Action struct {
	Do    string `json:"do"`
	On    bool   `json:"on"`
	Value int    `json:"value"`
	Text  string `json:"text"`
}

// Do carries out an action:
//
//	power, communications (on: working)
//	localFlash, mmuFlash, stopTime, lowBattery, alarm, portFault (on: so)
//	loss (percent), delay (ms), traffic (percent), skip (minutes)
//	detector (value: its number, text: none, stuck, silent, chattering or open loop)
//	preempt (value: its number, on: the input is on)
//	button (value: the phase whose pedestrian button is pressed)
//	bus (value: the priority strategy it asks for, half a minute ahead)
func (c *Controller) Do(a Action) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.advance()
	within := func(low, high int) error {
		if a.Value < low || a.Value > high {
			return fmt.Errorf("the value must be %d to %d", low, high)
		}
		return nil
	}
	var err error
	switch a.Do {
	case "power":
		if a.On && c.powerOff {
			c.boot()
		} else if !a.On {
			c.powerOff = true
		}
	case "communications":
		c.silent = !a.On
	case "localFlash":
		c.inputs.localFlash = a.On
	case "mmuFlash":
		c.inputs.mmuFlash = a.On
	case "stopTime":
		c.inputs.stopTime = a.On
	case "lowBattery":
		c.inputs.lowBattery = a.On
	case "alarm":
		c.inputs.alarms = flags(a.On)
	case "portFault":
		c.portFailed = a.On
	case "loss":
		if err = within(0, 100); err == nil {
			c.agent.Loss = a.Value
		}
	case "delay":
		if err = within(0, 60000); err == nil {
			c.agent.Delay = time.Duration(a.Value) * time.Millisecond
		}
	case "traffic":
		if err = within(0, 300); err == nil {
			if c.cfg.Traffic = a.Value; a.Value == 0 {
				c.cfg.Traffic = -1
			}
		}
	case "skip":
		if err = within(1, 1440*31); err == nil {
			c.clock += time.Duration(a.Value) * time.Minute
		}
	case "detector":
		if err = within(1, maxDetectors); err == nil {
			i := slices.Index(faultNames, a.Text)
			if i < 0 {
				return errors.New("a detector's fault is none, stuck, silent, chattering or open loop")
			}
			c.loops[a.Value].fault = i
		}
	case "preempt":
		if err = within(1, maxPreempts); err == nil {
			c.inputs.preempt[a.Value] = a.On
		}
	case "button":
		if err = within(1, 8); err == nil {
			if a.Value%2 != 0 {
				return errors.New("that phase has no pedestrians")
			}
			c.buttons[a.Value/2].pulse = 5
			c.traffic[a.Value-1].waiting++
		}
	case "bus":
		if c.cfg.NoPriority {
			return errors.New("this controller has no signal priority")
		}
		if err = within(1, maxStrategies); err == nil {
			q := request{id: c.ticks%255 + 1, vehicle: "SIMULATED-BUS-001", class: 5, level: 5, strategy: a.Value, arrive: 30, depart: 38, received: c.ticks}
			if c.message(msgRequest, q) != gosnmp.NoError {
				err = errors.New("the controller has no room for another request")
			}
		}
	default:
		return fmt.Errorf("no such action: %q", a.Do)
	}
	return err
}

// stream sends the state as it changes, and new exchanges, as server-sent
// events.
func (c *Controller) stream(w http.ResponseWriter, r *http.Request) {
	out := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	last, seq := "", 0
	for {
		c.mu.Lock()
		c.advance()
		log := c.agent.Since(seq)
		state, _ := json.Marshal(c.state())
		c.mu.Unlock()
		msg := map[string]any{}
		if len(log) > 0 {
			msg["log"], seq = log, log[len(log)-1].Seq
		}
		if string(state) != last {
			msg["state"], last = json.RawMessage(state), string(state)
		}
		if len(msg) > 0 {
			b, _ := json.Marshal(msg)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
			if out.Flush() != nil {
				return
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}
