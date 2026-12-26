package ntcip

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// More NTCIP 1209 objects; those from version 2 on are marked.
const (
	systemStatus  = tss + ".1.2.0"
	occupancyType = tss + ".1.3.0"
	zoneLabel     = tssZones + ".5"
	technology    = tss + ".1.7.0"   // 2
	zoneClasses   = tss + ".3.3.1.2" // 2, numSensorZoneClass
	classLabel    = tss + ".3.5.1.1" // 2, by zone and class
)

var (
	detectorStates = names("other", "ok", "initializing", "pending_configuration_change", "validating_configuration",
		"diagnostic_error", "configuration_error", "pending_configuration_error")
	technologies   = names("other", "inductive_loop", "machine_vision")
	occupancyTypes = names("normalized_other", "not_normalized", "zone", "normalized_six_foot_loop", "normalized_two_meter_loop",
		"normalized_other")
)

// maxClasses is how many classes of vehicle are read. The standard allows
// 255, but schemes in use have fewer.
const maxClasses = 20

// DetectorInfo says what a detector is, in an attribute.
type DetectorInfo struct {
	Version    int            `json:"version"` // of NTCIP 1209
	Technology string         `json:"technology,omitempty"`
	Occupancy  string         `json:"occupancyType,omitempty"`
	Zones      []DetectorZone `json:"zones"`
}

// DetectorZone is a detection zone.
type DetectorZone struct {
	Number  int    `json:"number"`
	Label   string `json:"label,omitempty"`
	Seconds int    `json:"samplePeriod"` // 0 when it collects nothing
	// Classes are the kinds of vehicle it tells apart, by number.
	Classes map[int]string `json:"classes,omitempty"`
}

type detectorState struct {
	classes     map[int]int // by zone; 0 where it has none
	classesAt   time.Time
	describedAt time.Time
}

// systemStatus adds the stream status, how the detector as a whole is.
func (c *Client) systemStatus(out map[string]any) []error {
	v, err := c.get(systemStatus)
	if err != nil {
		return []error{err}
	}
	if n, ok := v.num(systemStatus); ok {
		out["status"] = detectorStates(n)
	}
	return nil
}

// findClasses asks how many classes each zone tells apart.
func (c *Client) findClasses() error {
	d := &c.detector
	if d.classes != nil && time.Since(d.classesAt) < recheck {
		return nil
	}
	rows, err := c.column(zoneClasses)
	if err != nil {
		return err
	}
	d.classes, d.classesAt = map[int]int{}, time.Now()
	for index := range rows {
		z, err := strconv.Atoi(index)
		if n, ok := rows.num(index); ok && err == nil {
			d.classes[z] = min(int(n), maxClasses)
		}
	}
	return nil
}

// readClasses adds the vehicles of each class in the sample with this
// sequence number.
func (c *Client) readClasses(z int, sequence int64, out map[string]any) error {
	if err := c.findClasses(); err != nil {
		return err
	}
	n := c.detector.classes[z]
	if n < 2 {
		return nil // none, or only all together
	}
	at := func(column string, class int) string { return fmt.Sprintf("%s.%d.2.%d", column, z, class) }
	var ask []string
	for class := 2; class <= n; class++ {
		ask = append(ask, at(sampleVolume, class), at(sampleSpeed, class))
	}
	// Last, so that it shows whether the next sample came in between.
	v, err := c.get(append(ask, at(sampleSequence, 1))...)
	if err != nil {
		return err
	}
	if q, ok := v.num(at(sampleSequence, 1)); !ok || q != sequence {
		return nil
	}
	for class := 2; class <= n; class++ {
		name := fmt.Sprintf("zone%d.class%d", z, class)
		if n, ok := v.num(at(sampleVolume, class)); ok && n != missingCount {
			out[name+".volume"] = float64(n)
		}
		if n, ok := v.num(at(sampleSpeed, class)); ok && n <= 2550 {
			out[name+".speed"] = tenths(n)
		}
	}
	return nil
}

// DetectorAttributes says what the detector is, as the attribute detector.
// It asks once an hour, and returns nothing in between.
func (c *Client) DetectorAttributes() (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.detector.describedAt) < recheck {
		return nil, nil
	}
	if err := c.findClasses(); err != nil {
		return nil, err
	}
	v, err := c.get(occupancyType, technology)
	if err != nil {
		return nil, err
	}
	info := DetectorInfo{Version: 1, Zones: []DetectorZone{}}
	if n, ok := v.num(technology); ok {
		info.Technology = technologies(n)
	}
	if n, ok := v.num(occupancyType); ok {
		info.Occupancy = occupancyTypes(n)
	}
	if _, ok := v[technology]; ok || len(c.detector.classes) > 0 {
		info.Version = 2
	}
	labels, err := c.column(classLabel)
	if err != nil {
		return nil, err
	}
	for _, z := range c.zones {
		row := fmt.Sprintf(".%d", z)
		if v, err = c.get(zoneLabel+row, zonePeriod+row); err != nil {
			return nil, err
		}
		zone := DetectorZone{Number: z}
		if b, ok := v.bytes(zoneLabel + row); ok {
			zone.Label = label(b)
		}
		if n, ok := v.num(zonePeriod + row); ok {
			zone.Seconds = int(n)
		}
		for class := 2; class <= c.detector.classes[z]; class++ {
			if b, ok := labels.bytes(fmt.Sprintf("%d.%d", z, class)); ok && len(b) > 0 {
				if zone.Classes == nil {
					zone.Classes = map[int]string{}
				}
				zone.Classes[class] = label(b)
			}
		}
		info.Zones = append(info.Zones, zone)
	}
	c.detector.describedAt = time.Now()
	return map[string]any{"detector": info}, nil
}

// label is a name set on a device, without the padding some keep.
func label(b []byte) string { return strings.Trim(decodeText(b), " \x00") }
