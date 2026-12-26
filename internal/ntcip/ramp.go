package ntcip

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// NTCIP 1207 objects, below the ramp meter control node.
const (
	rmc           = devices + ".2"
	refreshLimit  = rmc + ".1.1.0" // seconds after which a command that isn't repeated lapses; 0 for never
	roadFlow      = rmc + ".2.5.0" // vehicles an hour in each lane
	roadOccupancy = rmc + ".2.6.0" // tenths of a percent
	roadSpeed     = rmc + ".2.7.0" // km/h
	roadStatus    = rmc + ".2.8.1.3"
	meterLanes    = rmc + ".3.1.2.0"
	meterConfig   = rmc + ".3.1.3.1"  // by lane
	meterControl  = rmc + ".3.1.7.1"  // by lane
	meterStatus   = rmc + ".3.1.8.1"  // by lane
	queueFlags    = rmc + ".3.3.10.1" // by lane and queue: 1 flag, 2 detector status
	planCount     = rmc + ".4.2.0"
)

// Columns of the above.
const (
	absoluteMin, absoluteMax, systemMin, systemMax = 10, 11, 12, 13 // of meterConfig

	meterMode, commAction, commPlan, commRate, commVehicles = 1, 10, 11, 12, 13 // of meterControl

	requestSource, implementSource, implementAction, implementPlan, implementVehicles = 1, 2, 3, 4, 6 // of meterStatus
	requestAction, commState, activeRate, activeInterval, demandStatus, cycleCount    = 7, 11, 13, 18, 23, 25
)

var (
	meterActions   = names("dark", "rest_in_green", "fixed_rate", "traffic_responsive", "emergency_green", "hold_meter", "hold_non_meter", "hold_rest_in_green")
	meterSources   = names("manual", "communications", "interconnect", "time_base", "default")
	meterIntervals = names("initialization", "pre_metering_non_green", "pre_metering_green", "startup_alert", "startup_warning", "startup_green", "startup_yellow", "startup_red",
		"red", "green", "yellow", "shutdown_green", "shutdown_yellow", "shutdown_red", "shutdown_warning", "post_metering_green")
	roadLaneStates = names("working", "disabled", "partial_failure", "failed")
	loopStates     = names("other", "ok", "erratic", "max_presence", "no_activity", "disabled", "error", "max_presence_dependent", "no_activity_dependent")
)

const (
	fromComm    = 2 // of meterSources
	skipAction  = 6
	noComm      = 7 // of commState
	firstMeters = 4 // interval at which metering starts, and the last of it
	lastMeters  = 11
)

// RampInfo says what a ramp meter is, in the attribute ramp.
type RampInfo struct {
	Version int         `json:"version"`
	Lanes   []MeterLane `json:"lanes"`
	Plans   int         `json:"plans"` // traffic responsive ones, numbered from 1
	// Refresh is after how many seconds a command that isn't repeated
	// lapses, and 0 if it never does.
	Refresh int `json:"refresh"`
}

// MeterLane is a metered lane and the rates that it takes, in vehicles an
// hour. MaxRate is 0 without a limit.
type MeterLane struct {
	Number  int `json:"number"`
	MinRate int `json:"minRate"`
	MaxRate int `json:"maxRate"`
}

// MeterCommand is what a ramp meter is to do.
type MeterCommand struct {
	Lane     int    `json:"lane"`             // default all that are in use
	Action   string `json:"action"`           // one of meterCommands
	Rate     int    `json:"rate"`             // for fixed_rate: vehicles an hour
	Vehicles int    `json:"vehiclesPerGreen"` // default 1
	Plan     int    `json:"plan"`             // for traffic_responsive, default 1
	Minutes  int    `json:"minutes"`          // until it ends by itself, default 60
}

// Release is the action that ends a command, and leaves the meter to the
// next source it has: its schedule, or its default.
const Release = "release"

var meterCommands = []string{"dark", "rest_in_green", "fixed_rate", "traffic_responsive", "emergency_green", Release}

// maxMeterMinutes is the longest that a command can last.
const maxMeterMinutes = 24 * 60

// ParseMeterCommand reads a command and fills in the defaults.
func ParseMeterCommand(b []byte) (MeterCommand, error) {
	m := MeterCommand{Vehicles: 1, Plan: 1, Minutes: 60}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, errors.New(`a ramp meter takes {"action": "fixed_rate", "rate": 600, "minutes": 60}`)
	}
	switch {
	case !slices.Contains(meterCommands, m.Action):
		return m, fmt.Errorf("action must be one of %s", strings.Join(meterCommands, ", "))
	case m.Lane < 0 || m.Lane > 255:
		return m, errors.New("lane must be 1 to 255, or left out for all")
	case m.Action == "fixed_rate" && (m.Rate < 1 || m.Rate > math.MaxUint16):
		return m, errors.New("fixed_rate needs a rate, in vehicles an hour")
	case m.Vehicles < 1 || m.Vehicles > 255:
		return m, errors.New("vehiclesPerGreen must be 1 to 255")
	case m.Plan < 1 || m.Plan > 255:
		return m, errors.New("plan must be 1 to 255")
	case m.Minutes < 1 || m.Minutes > maxMeterMinutes:
		return m, fmt.Errorf("minutes must be 1 to %d", maxMeterMinutes)
	}
	return m, nil
}

func (m MeterCommand) number() int { return slices.Index(meterCommands, m.Action) + 1 }

// objects are what to write for a lane, with the action last. Only what the
// action uses is written, and compared later.
func (m MeterCommand) objects(lane int) []object {
	at := func(col int) string { return cell(meterControl, col, lane) }
	var out []object
	switch m.Action {
	case "fixed_rate":
		out = append(out, object{at(commRate), m.Rate}, object{at(commVehicles), m.Vehicles})
	case "traffic_responsive":
		out = append(out, object{at(commPlan), m.Plan}, object{at(commVehicles), m.Vehicles})
	}
	return append(out, object{at(commAction), m.number()})
}

func cell(table string, col, row int) string { return fmt.Sprintf("%s.%d.%d", table, col, row) }

// ReadRamp reads a ramp meter. Of the main road it reports mainline.flow
// (vehicles an hour in each lane), .occupancy (percent), .speed (km/h) and
// mainline<n>.status for each lane; of the metered lanes lane<n>.metering,
// .interval (what the signal shows), .action and .source (what it does and
// who told it to), .rate (vehicles an hour, 0 when it isn't metering),
// .vehicles_per_green, .plan, .demand_detector, .queue (whether there is
// one at any of the lane's queue detectors) and, in version 2, .cycles in
// the last calculation interval.
func (c *Client) ReadRamp() (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	lanes, err := c.meters()
	if err != nil {
		return nil, []error{err}
	}
	ask := []string{roadFlow, roadOccupancy, roadSpeed}
	for _, n := range lanes {
		for _, col := range []int{implementSource, implementAction, implementPlan, implementVehicles, activeRate, activeInterval, demandStatus, cycleCount} {
			ask = append(ask, cell(meterStatus, col, n))
		}
	}
	v, err := c.get(ask...)
	if err != nil {
		return nil, []error{err}
	}
	out := map[string]any{}
	if n, ok := v.num(roadFlow); ok {
		out["mainline.flow"] = float64(n)
	}
	if n, ok := v.num(roadOccupancy); ok {
		out["mainline.occupancy"] = tenths(n)
	}
	if n, ok := v.num(roadSpeed); ok && n > 0 { // 0 when nobody came by
		out["mainline.speed"] = float64(n)
	}
	for _, n := range lanes {
		name := fmt.Sprintf("lane%d.", n)
		for col, says := range map[int]func(int64) string{implementSource: meterSources, implementAction: meterActions, demandStatus: loopStates} {
			if x, ok := v.num(cell(meterStatus, col, n)); ok {
				out[name+map[int]string{implementSource: "source", implementAction: "action", demandStatus: "demand_detector"}[col]] = says(x)
			}
		}
		for col, stream := range map[int]string{implementPlan: "plan", implementVehicles: "vehicles_per_green", activeRate: "rate", cycleCount: "cycles"} {
			if x, ok := v.num(cell(meterStatus, col, n)); ok {
				out[name+stream] = float64(x)
			}
		}
		if x, ok := v.num(cell(meterStatus, activeInterval, n)); ok {
			out[name+"interval"] = meterIntervals(x)
			metering := x >= firstMeters && x <= lastMeters
			if out[name+"metering"] = metering; !metering && x < 12 { // it still counts down while it shuts down
				out[name+"rate"] = 0.0
			}
		}
	}
	var errs []error
	if states, err := c.column(roadStatus); err != nil {
		errs = append(errs, err)
	} else {
		for i := range states {
			if n, ok := states.num(i); ok {
				out["mainline"+i+".status"] = roadLaneStates(n)
			}
		}
	}
	if flags, err := c.column(queueFlags + ".1"); err != nil {
		errs = append(errs, err)
	} else {
		for i := range flags {
			lane, _, _ := strings.Cut(i, ".")
			n, ok := flags.num(i)
			if name := "lane" + lane + ".queue"; ok && out["lane"+lane+".interval"] != nil {
				before, _ := out[name].(bool)
				out[name] = before || n == 1
			}
		}
	}
	return out, errs
}

// meters are the numbers of the metered lanes that are in use.
func (c *Client) meters() ([]int, error) {
	v, err := c.get(meterLanes)
	if err != nil {
		return nil, err
	}
	n, ok := v.num(meterLanes)
	if !ok {
		return nil, errors.New("the device answers but is no ramp meter (NTCIP 1207)")
	}
	modes, err := c.column(fmt.Sprintf("%s.%d", meterControl, meterMode))
	if err != nil {
		return nil, err
	}
	var out []int
	for i := range int(min(n, 255)) {
		if mode, ok := modes.num(fmt.Sprint(i + 1)); !ok || mode != 0 {
			out = append(out, i+1)
		}
	}
	return out, nil
}

// RampAttributes says what the ramp meter is, as the attribute ramp. It
// asks once an hour, and returns nothing in between.
func (c *Client) RampAttributes() (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.detector.describedAt) < recheck {
		return nil, nil
	}
	info, err := c.ramp()
	if err != nil {
		return nil, err
	}
	c.detector.describedAt = time.Now()
	return map[string]any{"ramp": info}, nil
}

func (c *Client) ramp() (RampInfo, error) {
	lanes, err := c.meters()
	if err != nil {
		return RampInfo{}, err
	}
	info := RampInfo{Version: 1, Lanes: []MeterLane{}}
	ask := []string{refreshLimit, planCount, cell(meterStatus, cycleCount, 1)}
	for _, n := range lanes {
		for _, col := range []int{absoluteMin, absoluteMax, systemMin, systemMax} {
			ask = append(ask, cell(meterConfig, col, n))
		}
	}
	v, err := c.get(ask...)
	if err != nil {
		return info, err
	}
	refresh, _ := v.num(refreshLimit)
	plans, _ := v.num(planCount)
	info.Refresh, info.Plans = int(refresh), int(plans)
	if _, ok := v[cell(meterStatus, cycleCount, 1)]; ok {
		info.Version = 2
	}
	for _, n := range lanes {
		l := MeterLane{Number: n}
		for _, col := range []int{absoluteMin, systemMin, absoluteMax, systemMax} {
			x, _ := v.num(cell(meterConfig, col, n))
			if x == 0 {
				continue // no such limit
			}
			if col == absoluteMin || col == systemMin {
				l.MinRate = max(l.MinRate, int(x))
			} else if l.MaxRate == 0 || int(x) < l.MaxRate {
				l.MaxRate = int(x)
			}
		}
		info.Lanes = append(info.Lanes, l)
	}
	return info, nil
}

// CommandMeter gives a command to a lane of a ramp meter, or to all, and
// returns once the meter says that it goes by it. If it goes by something
// else, such as what was set by hand at the cabinet, the command is taken
// back. It says which lanes it was given to, also if it was taken back, and
// how soon the command lapses unless it is repeated with RenewMeter.
func (c *Client) CommandMeter(m MeterCommand) ([]int, time.Duration, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	info, err := c.ramp()
	if err != nil {
		return nil, 0, err
	}
	var lanes []int
	for _, l := range info.Lanes {
		if m.Lane != 0 && m.Lane != l.Number {
			continue
		}
		lanes = append(lanes, l.Number)
		if m.Action == "fixed_rate" && (m.Rate < l.MinRate || l.MaxRate > 0 && m.Rate > l.MaxRate) {
			most := "any"
			if l.MaxRate > 0 {
				most = fmt.Sprint(l.MaxRate)
			}
			return nil, 0, fmt.Errorf("lane %d meters at %d to %s vehicles an hour", l.Number, l.MinRate, most)
		}
	}
	if len(lanes) == 0 {
		if m.Lane == 0 {
			return nil, 0, errors.New("the ramp meter has no lane in use")
		}
		return nil, 0, fmt.Errorf("the ramp meter has no lane %d in use", m.Lane)
	}
	if m.Action == Release {
		return lanes, 0, c.release(lanes)
	}
	if m.Action == "traffic_responsive" && info.Plans > 0 && m.Plan > info.Plans {
		return nil, 0, fmt.Errorf("the ramp meter has plans 1 to %d", info.Plans)
	}
	if info.Refresh == 0 {
		return nil, 0, errors.New("this meter would keep a command for ever if the network failed: its communications refresh threshold is 0. Set that at the meter first, to 300 seconds for example")
	}
	var all []object
	for _, n := range lanes {
		all = append(all, m.objects(n)...)
	}
	if err := c.setAll(all...); err != nil {
		return nil, 0, err
	}
	for _, n := range lanes {
		if err := c.obeys(m, n); err != nil {
			if back := c.release(lanes); back != nil {
				err = fmt.Errorf("%w; and the command could not be taken back: %w", err, back)
			}
			return lanes, 0, err
		}
	}
	return lanes, time.Duration(info.Refresh) * time.Second, nil
}

func (c *Client) release(lanes []int) error {
	var all []object
	for _, n := range lanes {
		all = append(all, object{cell(meterControl, commAction, n), skipAction})
	}
	return c.setAll(all...)
}

// obeys waits until a lane goes by a command.
func (c *Client) obeys(m MeterCommand, lane int) error {
	source, action := cell(meterStatus, requestSource, lane), cell(meterStatus, requestAction, lane)
	deadline := time.Now().Add(5 * time.Second)
	for {
		v, err := c.get(source, action)
		if err != nil {
			return err
		}
		s, ok := v.num(source)
		a, _ := v.num(action)
		if ok && s == fromComm && a == int64(m.number()) {
			return nil
		}
		if time.Now().After(deadline) {
			if ok && s != fromComm {
				return fmt.Errorf("lane %d stays under %s control, which comes before commands from the network; the command was taken back", lane, strings.ReplaceAll(meterSources(s), "_", " "))
			}
			return fmt.Errorf("lane %d does not go by the command; it was taken back", lane)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// ErrOvertaken says that somebody else commands a ramp meter now.
var ErrOvertaken = errors.New("somebody else has given the ramp meter another command")

// RenewMeter repeats a command for a lane so that it does not lapse, unless
// it has been replaced by somebody else's: then the error is ErrOvertaken.
func (c *Client) RenewMeter(m MeterCommand, lane int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ifOurs(m, lane, m.objects(lane))
}

// ReleaseMeter ends a command for a lane, unless it has been replaced.
func (c *Client) ReleaseMeter(m MeterCommand, lane int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ifOurs(m, lane, []object{{cell(meterControl, commAction, lane), skipAction}})
}

func (c *Client) ifOurs(m MeterCommand, lane int, then []object) error {
	ours := m.objects(lane)
	state := cell(meterStatus, commState, lane)
	ask := []string{state}
	for _, o := range ours {
		ask = append(ask, o.oid)
	}
	v, err := c.get(ask...)
	if err != nil {
		return err
	}
	lapsed, _ := v.num(state)
	for _, o := range ours {
		// Some meters show a command that lapsed as another number.
		if n, ok := v.num(o.oid); ok && n != int64(o.value.(int)) && !(lapsed == noComm && o.oid == cell(meterControl, commAction, lane) && n >= skipAction) {
			return ErrOvertaken
		}
	}
	return c.setAll(then...)
}
