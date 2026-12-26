package ntcip

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"
)

// NTCIP 1209 objects.
const (
	tssZones       = tss + ".1.5.1" // sensorZoneEntry
	zonePeriod     = tssZones + ".4"
	zoneStatus     = tssZones + ".14"
	tssSamples     = tss + ".3.4.1" // sampleDataEntry: zone, entry, class
	sampleEnd      = tssSamples + ".3"
	sampleVolume   = tssSamples + ".4"
	sampleOcc      = tssSamples + ".5"
	sampleSpeed    = tssSamples + ".6"
	sampleState    = tssSamples + ".7"
	sampleSequence = tssSamples + ".8"
	outputZone     = tss + ".2.2.1.2" // outputConfigurationEntry: output
	outputState    = tss + ".2.4.1.2" // outputGroupEntry: group of eight outputs
	outputMode     = tss + ".2.2.1.4" // outputConfigurationEntry: output
	// The last finished sample period, all vehicle classes together.
	lastSample = ".2.1"

	tssOld    = tss + ".3.1.1" // dataCollectionEntry, version 1 of the standard
	oldEnd    = tssOld + ".1"
	oldVolume = tssOld + ".2"
	oldOcc    = tssOld + ".3"
	oldSpeed  = tssOld + ".4"
	oldState  = tssOld + ".5"
)

// missingCount is the standards' "no value" for unsigned 16-bit objects.
const missingCount = 65535

var zoneStates = names("other", "ok", "initializing", "no_activity", "max_presence", "configuration_error",
	"erratic_counts", "disabled", "override", "sensor_failure", "input_data_integrity", "poor_contrast",
	"auto_suspended", "paired_zone_fault")

// names makes the lookup for an enumeration that starts at 1.
func names(list ...string) func(int64) string {
	return func(n int64) string {
		if n < 1 || int(n) > len(list) {
			return "unknown"
		}
		return list[n-1]
	}
}

// ReadDetector reads the vehicle detection zones asked for, or all of
// them. Each zone reports zone<n>.status on every read, and once per
// finished sample period zone<n>.volume (vehicles counted), .flow (the same
// as vehicles an hour), .occupancy (percent of the time covered) and .speed
// (mean, km/h). A sample already reported is left out, so counts can be
// added up however often the detector is read. Where the detector tells
// classes of vehicle apart (version 2), there is also a volume and a speed
// for each, as zone<n>.class2.volume and so on; class 1 is all together.
func (c *Client) ReadDetector(zones []int) (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.zones) == 0 || time.Since(c.zonesAt) > recheck {
		if err := c.findZones(); err != nil {
			return nil, []error{err}
		}
	}
	out := map[string]any{}
	var errs []error
	var use []int
	for _, z := range c.zones {
		if len(zones) == 0 || slices.Contains(zones, z) {
			use = append(use, z)
		}
	}
	for _, n := range zones {
		if !slices.Contains(use, n) {
			errs = append(errs, fmt.Errorf("the detector has no zone %d", n))
		}
	}
	for _, z := range use {
		if err := c.readZone(z, out); err != nil {
			return out, append(errs, err)
		}
	}
	return out, append(errs, c.systemStatus(out)...)
}

// ReadOutputs reads whether outputs of a detector are on: output<n>, and
// output<n>.status, the state of the zone that drives it. What makes an
// output switch on, such as a vehicle against the traffic, is set up on the
// device.
//
// An output can also be on without a detection. Its status is forced_on when
// someone switched it on for good, and failsafe_on when it goes on with a
// fault while the device does not say whether there is one.
func (c *Client) ReadOutputs(outputs []int) (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.outputsAt) > recheck {
		clear(c.outputZones)
		c.outputsAt = time.Now()
	}
	// Which zone is behind an output comes first: without the state of that
	// zone an output can't be judged.
	var ask []string
	for _, n := range outputs {
		if _, ok := c.outputZones[n]; !ok {
			ask = append(ask, fmt.Sprintf("%s.%d", outputZone, n))
		}
	}
	v, err := c.get(ask...)
	if err != nil {
		return nil, []error{err}
	}
	ask = nil
	for _, n := range outputs {
		if z, ok := v.num(fmt.Sprintf("%s.%d", outputZone, n)); ok {
			c.outputZones[n] = z
		}
		ask = append(ask, fmt.Sprintf("%s.%d", outputState, (n-1)/8+1), fmt.Sprintf("%s.%d", outputMode, n))
		if z := c.outputZones[n]; z > 0 {
			ask = append(ask, fmt.Sprintf("%s.%d", zoneStatus, z))
		}
	}
	slices.Sort(ask)
	if v, err = c.get(slices.Compact(ask)...); err != nil {
		return nil, []error{err}
	}
	out := map[string]any{}
	var errs []error
	for _, n := range outputs {
		bits, ok := v.bitmap(fmt.Sprintf("%s.%d", outputState, (n-1)/8+1)) // eight outputs share one
		if !ok {
			errs = append(errs, fmt.Errorf("the detector has no output %d", n))
			continue
		}
		name := fmt.Sprintf("output%d", n)
		out[name] = bits>>((n-1)%8)&1 == 1
		if s, ok := v.num(fmt.Sprintf("%s.%d", zoneStatus, c.outputZones[n])); ok {
			out[name+".status"] = zoneStates(s)
		}
		mode, _ := v.bitmap(fmt.Sprintf("%s.%d", outputMode, n))
		switch _, known := out[name+".status"]; {
		case mode&(1<<6) != 0:
			out[name+".status"] = "forced_on"
		case mode&(1<<7) != 0 && !known:
			out[name+".status"] = "failsafe_on"
		}
	}
	return out, errs
}

// bitmap reads a BITMAP8, an octet string of one byte. Some equipment may
// give a number instead.
func (v values) bitmap(oid string) (int64, bool) {
	if b, ok := v.bytes(oid); ok {
		if len(b) != 1 {
			return 0, false
		}
		return int64(b[0]), true
	}
	return v.num(oid)
}

func (c *Client) findZones() error {
	// Version 1 has no status in this table, so go by what both have.
	rows, err := c.column(zonePeriod)
	if err == nil && len(rows) == 0 {
		rows, err = c.column(zoneStatus)
	}
	if err != nil {
		return err
	}
	c.zones, c.zonesAt = nil, time.Now()
	for index := range rows {
		if n, err := strconv.Atoi(index); err == nil {
			c.zones = append(c.zones, n)
		}
	}
	if len(c.zones) == 0 {
		return errors.New("the device answers but has no detection zones (NTCIP 1209)")
	}
	slices.Sort(c.zones)
	return nil
}

func (c *Client) readZone(z int, out map[string]any) error {
	row := fmt.Sprintf(".%d", z)
	state, period, end, seq := zoneStatus+row, zonePeriod+row, sampleEnd+row+lastSample, sampleSequence+row+lastSample
	volume, occ, speed, sampled := sampleVolume+row+lastSample, sampleOcc+row+lastSample, sampleSpeed+row+lastSample, sampleState+row+lastSample
	v, err := c.get(state, period, end, seq, volume, occ, speed, sampled)
	if err != nil {
		return err
	}
	if _, ok := v[volume]; !ok { // equipment from before version 2
		end, volume, occ, speed, sampled = oldEnd+row, oldVolume+row, oldOcc+row, oldSpeed+row, oldState+row
		old, err := c.get(end, volume, occ, speed, sampled)
		if err != nil {
			return err
		}
		for k, x := range old {
			v[k] = x
		}
	}
	name := fmt.Sprintf("zone%d", z)
	if s, ok := v.num(state); ok {
		out[name+".status"] = zoneStates(s)
	} else if s, ok := v.num(sampled); ok {
		out[name+".status"] = zoneStates(s)
	}
	e, hasEnd := v[end]
	q, hasSeq := v.num(seq)
	if hasEnd || hasSeq {
		id := fmt.Sprint(e, "/", q)
		if c.seen[z] == id {
			return nil
		}
		c.seen[z] = id
	}
	if n, ok := v.num(volume); ok && n != missingCount {
		out[name+".volume"] = float64(n)
		if s, ok := v.num(period); ok && s > 0 {
			out[name+".flow"] = float64(n) * 3600 / float64(s)
		}
	}
	if n, ok := v.num(occ); ok && n <= 1000 {
		out[name+".occupancy"] = tenths(n)
	}
	if n, ok := v.num(speed); ok && n <= 2550 {
		out[name+".speed"] = tenths(n)
	}
	if hasSeq {
		return c.readClasses(z, q, out)
	}
	return nil
}

func tenths(n int64) float64 { return float64(n) / 10 }
