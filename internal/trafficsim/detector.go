package trafficsim

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Detector is a simulated vehicle detector: one zone in each lane, that
// follows version 1 or 2 of NTCIP 1209. Version 1 has only the last two
// samples of each zone; version 2 has more, by class of vehicle.
type Detector struct {
	device
	lanes  []*lane
	zones  []*zone
	events []bool // outputs beyond those of the zones: see eventOutputs
	modes  []outputMode
	ready  time.Time
}

// outputMode is what an output does when its zone fails, and whether it is
// held on or off whatever happens. One object, outputFailsafeMode, sets both.
type outputMode struct {
	failsafe, override int // each one of the below, or 0
	last               int // what the object reads as
}

const (
	failsafeOn = iota + 1
	failsafeOff
	overrideOn
	overrideOff
	normalMode
)

const (
	zoneMeters = 2.0
	missing    = 65535
	// samplesKept is how many samples version 2 keeps, with the one under way.
	samplesKept = 4
)

// Status of a zone or of a sample, as in both versions.
const (
	statusOther = iota + 1
	statusOK
	statusInitializing
	statusNoActivity
	statusMaxPresence
	statusConfiguration
	statusErratic
	statusDisabled
	statusOverride
	statusSensor
	statusInput // from here on in version 2 only
	statusContrast
	statusSuspended
	statusPaired
)

var zoneStatusNames = []string{"", "other", "OK", "initializing", "no activity", "max presence", "configuration error",
	"erratic counts", "disabled", "override active", "sensor failure", "input data integrity", "poor contrast", "auto suspended", "paired zone fault"}

// eventOutputs are outputs that go on for something other than a vehicle in
// a zone, the way detectors report incidents.
var eventOutputs = []string{"STOPPED VEHICLE", "WRONG WAY"}

type zone struct {
	fault    int // status put on it by hand; 0 for none
	start    time.Time
	period   int
	samples  []sample // the one under way, then the finished ones from the newest
	sequence int

	from, to time.Time // the last vehicle over it
	class    int
	counted  time.Time // until when its occupancy is counted
}

type sample struct {
	end      time.Time
	sequence int
	status   int
	badTime  time.Duration // not working; all of it makes the values missing
	length   time.Duration
	volume   []int // by class, 0 for all
	occupied []time.Duration
	speeds   []float64
}

func newSample(sequence int) sample {
	n := len(classes) + 1
	return sample{sequence: sequence, status: statusOK, volume: make([]int, n), occupied: make([]time.Duration, n), speeds: make([]float64, n)}
}

// NewDetector makes a vehicle detector.
func NewDetector(cfg Config) (*Detector, error) {
	if cfg.Version == 0 {
		cfg.Version = 1
	}
	if cfg.Version != 1 && cfg.Version != 2 {
		return nil, errors.New("NTCIP 1209 has versions 1 and 2")
	}
	if cfg.Lanes == 0 {
		cfg.Lanes = 4
	}
	if cfg.Period == 0 {
		cfg.Period = 20 * time.Second
	}
	period := int(cfg.Period.Seconds())
	if cfg.Lanes < 1 || cfg.Lanes > 8 || period < 1 || period > 3600 {
		return nil, errors.New("a detector has 1 to 8 lanes and a sample period of 1 to 3600 seconds")
	}
	d := &Detector{events: make([]bool, len(eventOutputs))}
	d.setUp(cfg, "detector", fmt.Sprintf("Simulated vehicle detector, NTCIP 1209 version %d", cfg.Version))
	d.load(devices+".4", fmt.Sprintf("detector%d.txt", cfg.Version))
	d.lanes = newLanes(cfg.Lanes, cfg.Seed, d.started)
	for i := range d.lanes {
		d.constant("sensorZoneSamplePeriod", period)
		d.zones = append(d.zones, &zone{start: d.started, period: period, samples: []sample{newSample(1)}, sequence: 1, counted: d.started})
		at := []uint32{uint32(i + 1)}
		d.col("sensorZoneLabel").store(at, fmt.Appendf(nil, "LANE %d", i+1))
		d.col("outputLabel").store(at, fmt.Appendf(nil, "LANE %d", i+1))
		d.col("outputSensorZoneNumber").store(at, i+1)
	}
	for range d.outputs() {
		d.modes = append(d.modes, outputMode{failsafe: failsafeOff, last: failsafeOff})
	}
	for i, name := range eventOutputs {
		d.col("outputLabel").store([]uint32{uint32(cfg.Lanes + i + 1)}, []byte(name))
	}
	d.advance = d.step
	d.rows = d.tables
	d.attach()
	return d, nil
}

func (d *Detector) outputs() int { return len(d.zones) + len(d.events) }

func (d *Detector) tables(index string) [][]uint32 {
	switch index {
	case "zone":
		return count(len(d.zones))
	case "output":
		return count(d.outputs())
	case "group":
		return count((d.outputs() + 7) / 8)
	case "zone.class":
		return cross(count(len(d.zones)), count(len(classes)+1))
	case "zone.entry.class":
		return cross(cross(count(len(d.zones)), count(samplesKept)), count(len(classes)+1))
	}
	return nil // no cameras
}

func (d *Detector) attach() {
	d.constant("sensorZoneOptions", []byte{0x80})
	d.constant("maxSensorZones", len(d.zones))
	d.constant("maxOutputNumber", d.outputs())
	d.constant("maxOutputGroups", (d.outputs()+7)/8)
	d.read("sensorSystemReset", func([]uint32) any { return 0 })
	d.col("sensorSystemReset").wrote = func(_ []uint32, v any) {
		switch v.(int) {
		case 1, 2, 3: // it starts over
			d.restart()
		case 5:
			for _, z := range d.zones {
				z.begin(d.clock(), z.period)
			}
		}
	}
	d.read("sensorSystemStatus", func([]uint32) any {
		if d.clock().Before(d.ready) {
			return 3
		}
		return 2
	})
	for _, name := range []string{"sensorZoneNumber", "outputNumber", "outputGroupNumber"} {
		d.read(name, first)
	}
	zoneOf := func(at []uint32) *zone { return d.zones[at[0]-1] }
	d.read("sensorZoneOptionsStatus", func(at []uint32) any {
		b, _ := d.col("sensorZoneOptions").stored(at).([]byte)
		return []byte{b[0] & 0x80}
	})
	d.col("sensorZoneSamplePeriod").check = func(_ []uint32, v any) gosnmp.SNMPError {
		if v.(int) > 3600 {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
	d.col("sensorZoneSamplePeriod").wrote = func(at []uint32, v any) { zoneOf(at).begin(d.clock(), v.(int)) }
	d.read("outputFailsafeMode", func(at []uint32) any { return d.modes[at[0]-1].last })
	d.col("outputFailsafeMode").wrote = func(at []uint32, v any) {
		m := &d.modes[at[0]-1]
		switch n := v.(int); n {
		case failsafeOn, failsafeOff:
			m.failsafe, m.last = n, n
		case overrideOn, overrideOff:
			m.override, m.last = n, n
		case normalMode:
			m.override = 0 // and it goes on to read as before
		}
	}
	d.read("outputModeStatus", func(at []uint32) any {
		b := byte(0)
		if d.modes[at[0]-1].failsafe == failsafeOn {
			b |= 1 << 7
		}
		if d.modes[at[0]-1].override == overrideOn {
			b |= 1 << 6
		}
		return []byte{b}
	})
	d.read("outputGroupOutputState", func(at []uint32) any {
		b := byte(0)
		for i := range 8 {
			if n := int(at[0]-1)*8 + i + 1; n <= d.outputs() && d.output(n) {
				b |= 1 << i // the first output is the lowest bit
			}
		}
		return []byte{b} // a string of one octet, not a number
	})
	// The two latest finished samples, all classes together.
	for i, names := range [][]string{{"endTime", "volumeData", "percentOccupancy", "speedData", "zoneStatus"},
		{"endTimeBuffer", "volumeDataBuffer", "percentOccupancyBuffer", "speedDataBuffer", "zoneStatusBuffer"}} {
		d.reads(names, func(at []uint32) (sample, int) { return zoneOf(at).sample(i + 1), 0 })
	}
	d.read("zoneInductanceChange", func(at []uint32) any {
		if d.occupied(int(at[0])) {
			return 40000
		}
		return 0
	})
	if d.cfg.Version == 1 {
		return
	}
	d.constant("sensorTechnology", 2)
	d.constant("maxSampleDataEntries", samplesKept)
	d.constant("functionalCapabilities", []byte{0x07})
	d.constant("numSampleDataEntries", samplesKept)
	d.constant("numSensorZoneClass", len(classes)+1)
	d.read("sensorZoneStatus", func(at []uint32) any { return d.status(int(at[0])) })
	d.read("sampleEntryNum", func(at []uint32) any { return int(at[1]) })
	d.read("sampleZoneClass", func(at []uint32) any { return int(at[2]) })
	d.reads([]string{"sampleEndTime", "sampleVolumeData", "samplePercentOccupancy", "sampleSpeedData", "sampleZoneStatus"},
		func(at []uint32) (sample, int) { return zoneOf(at).sample(int(at[1]) - 1), int(at[2]) - 1 })
	d.read("sampleSequenceNumber", func(at []uint32) any { return zoneOf(at).sample(int(at[1])-1).sequence % 65536 })
	d.read("zoneClassLabel", func(at []uint32) any {
		if at[1] == 1 {
			return "all"
		}
		return classNames[at[1]-2]
	})
}

func first(at []uint32) any { return int(at[0]) }

// reads attaches the five objects of a sample.
func (d *Detector) reads(names []string, of func(at []uint32) (sample, int)) {
	for i, f := range []func(s sample, class int) any{
		func(s sample, _ int) any {
			if s.end.IsZero() {
				return uint32(0)
			}
			return d.local(s.end)
		},
		func(s sample, c int) any {
			if s.missing() {
				return missing
			}
			return s.volume[c]
		},
		func(s sample, c int) any {
			if s.missing() {
				return missing
			}
			return min(int(math.Round(1000*s.occupied[c].Seconds()/s.length.Seconds())), 1000)
		},
		func(s sample, c int) any {
			if s.missing() || s.volume[c] == 0 {
				return missing
			}
			return min(int(math.Round(10*s.speeds[c]/float64(s.volume[c]))), 2550)
		},
		func(s sample, _ int) any { return s.status },
	} {
		d.read(names[i], func(at []uint32) any { s, c := of(at); return f(s, c) })
	}
}

// missing is when a sample has no values: it had no time to count, or the
// zone did not work for any of it.
func (s sample) missing() bool { return s.length <= 0 || s.badTime >= s.length }

// sample is the one under way (0) or a finished one, from the newest.
func (z *zone) sample(i int) sample {
	if i < len(z.samples) {
		return z.samples[i]
	}
	s := newSample(0)
	s.status = statusInitializing
	return s
}

// begin starts a new sample period.
func (z *zone) begin(now time.Time, period int) {
	z.start, z.period, z.counted = now, period, now
	z.samples[0] = newSample(z.sequence)
}

func (d *Detector) restart() {
	now := d.clock()
	d.ready = now.Add(5 * time.Second)
	for _, z := range d.zones {
		z.samples = make([]sample, 1)
		z.begin(now, z.period)
	}
}

// status is how a zone is now.
func (d *Detector) status(n int) int {
	z, now := d.zones[n-1], d.clock()
	options, _ := d.col("sensorZoneOptions").stored([]uint32{uint32(n)}).([]byte)
	switch {
	case options[0]&0x80 == 0:
		return statusDisabled
	case now.Before(d.ready):
		return statusInitializing
	case z.fault != 0:
		return z.fault
	case d.cfg.Version == 1:
		return statusOK
	}
	if limit := d.number("sensorZoneMaxPresenceFaultTime", n); limit > 0 && d.lanes[n-1].Standing && now.Sub(d.lanes[n-1].stopped) > time.Duration(limit)*time.Second {
		return statusMaxPresence
	}
	last := z.to
	if last.IsZero() {
		last = d.started
	}
	if limit := d.number("sensorZoneNoActivityFaultTime", n); limit > 0 && !d.lanes[n-1].Standing && now.Sub(last) > time.Duration(limit)*time.Second {
		return statusNoActivity
	}
	return statusOK
}

func (d *Detector) occupied(n int) bool {
	if n < 1 || n > len(d.zones) || d.status(n) != statusOK && d.status(n) != statusMaxPresence {
		return false
	}
	z, now := d.zones[n-1], d.clock()
	return d.lanes[n-1].Standing || !now.Before(z.from) && now.Before(z.to)
}

// output says whether one is on.
func (d *Detector) output(n int) bool {
	switch d.modes[n-1].override {
	case overrideOn:
		return true
	case overrideOff:
		return false
	}
	if z := d.number("outputSensorZoneNumber", n); z >= 1 && z <= len(d.zones) && d.status(z) >= statusConfiguration && d.status(z) != statusOverride {
		return d.modes[n-1].failsafe == failsafeOn
	}
	if i := n - len(d.zones) - 1; i >= 0 && d.number("outputSensorZoneNumber", n) == 0 {
		return d.events[i]
	}
	return d.occupied(d.number("outputSensorZoneNumber", n))
}

// step brings the zones to the present.
func (d *Detector) step(now time.Time) {
	for i, z := range d.zones {
		status := d.status(i + 1)
		for {
			end := now
			finish := z.period > 0 && !z.start.Add(time.Duration(z.period)*time.Second).After(now)
			if finish {
				end = z.start.Add(time.Duration(z.period) * time.Second)
			}
			s := &z.samples[0]
			working, from := status == statusOK, z.counted
			d.lanes[i].until(end, func(v vehicle) {
				z.count(v.at, d.lanes[i].Standing)
				z.from, z.to, z.class = v.at, v.at.Add(v.over(zoneMeters)), v.class
				if working {
					for _, c := range []int{0, v.class} {
						s.volume[c]++
						s.speeds[c] += v.speed
					}
				}
			})
			z.count(end, d.lanes[i].Standing)
			if !working {
				// What went over it since was not seen.
				s.status, s.badTime = status, s.badTime+max(end.Sub(from), 0)
			}
			s.length = end.Sub(z.start)
			if !finish {
				break
			}
			s.end = end
			z.sequence++
			z.start = end
			z.samples = append([]sample{newSample(z.sequence)}, z.samples[:min(len(z.samples), samplesKept-1)]...)
		}
	}
}

// count adds the time that the last vehicle covered the zone until t.
func (z *zone) count(t time.Time, standing bool) {
	s := &z.samples[0]
	from, to := z.counted, z.to
	if z.from.After(from) {
		from = z.from
	}
	if to.After(t) {
		to = t
	}
	if standing {
		from, to = z.counted, t
	}
	if part := to.Sub(from); part > 0 {
		s.occupied[0] += part
		if z.class > 0 {
			s.occupied[z.class] += part
		}
	}
	if t.After(z.counted) {
		z.counted = t
	}
}

// State is what the web page shows.
func (d *Detector) State() State {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.catchUp()
	st := d.state(fmt.Sprintf("Vehicle detector, NTCIP 1209 version %d", d.cfg.Version))
	samples := Table{Title: "Last finished sample", Head: []string{"Zone", "Vehicles", "Occupancy", "Mean speed", "Status"}}
	for i, z := range d.zones {
		n := i + 1
		color := "off"
		if d.occupied(n) {
			color = "on"
		}
		st.Lights = append(st.Lights, Light{fmt.Sprintf("Lane %d", n), color, zoneStatusNames[d.status(n)]})
		s := z.sample(1)
		row := []string{fmt.Sprint(n), "-", "-", "-", zoneStatusNames[s.status]}
		if !s.missing() {
			row[1] = fmt.Sprint(s.volume[0])
			row[2] = fmt.Sprintf("%.1f %%", 100*s.occupied[0].Seconds()/s.length.Seconds())
			if s.volume[0] > 0 {
				row[3] = fmt.Sprintf("%.0f km/h", s.speeds[0]/float64(s.volume[0]))
			}
		}
		samples.Rows = append(samples.Rows, row)
	}
	for i, on := range d.events {
		color := "off"
		if on {
			color = "red"
		}
		st.Lights = append(st.Lights, Light{fmt.Sprintf("Output %d", len(d.zones)+i+1), color, eventOutputs[i]})
	}
	st.Tables = append(st.Tables, samples)
	st.Controls = append(st.Controls, laneControls(d.lanes)...)
	names := zoneStatusNames[1:]
	if d.cfg.Version == 1 {
		names = zoneStatusNames[1 : statusSensor+1]
	}
	for i, z := range d.zones {
		st.Controls = append(st.Controls, Control{Group: "Break it", Label: fmt.Sprintf("Zone %d reports", i+1), Do: "zone", N: i + 1,
			Type: "select", Value: zoneStatusNames[cmp.Or(z.fault, statusOK)], Options: names})
	}
	for i, on := range d.events {
		st.Controls = append(st.Controls, Control{Group: "Incidents", Label: eventOutputs[i], Do: "event", N: i + 1, Type: "toggle", Value: on})
	}
	st.Controls = append(st.Controls, d.commonControls()...)
	return st
}

// Do carries out an action:
//
//	traffic (n: lane, 0 for all; text: a level), flow, speed (n, value)
//	zone (n; text: the status it reports, OK to repair it)
//	event (n: 1 for a stopped vehicle, 2 for a wrong-way driver; on)
//	communications (on), loss (percent), delay (ms), skip (minutes)
func (d *Detector) Do(a Action) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.catchUp()
	defer d.catchUp()
	if done, err := doLanes(d.lanes, d.clock(), a); done {
		return err
	}
	switch a.Do {
	case "zone":
		if a.N < 1 || a.N > len(d.zones) {
			return errors.New("no such zone")
		}
		for i, name := range zoneStatusNames {
			if name != "" && name == a.Text && (d.cfg.Version == 2 || i <= statusSensor) {
				if d.zones[a.N-1].fault = i; i == statusOK {
					d.zones[a.N-1].fault = 0
				}
				return nil
			}
		}
		return errors.New("no such status")
	case "event":
		if a.N < 1 || a.N > len(d.events) {
			return errors.New("no such incident")
		}
		d.events[a.N-1] = a.On
		return nil
	}
	return d.do(a)
}
