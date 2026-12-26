package ntcip

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// NTCIP 1218 objects, which are the same in versions 1 and 1A unless noted.
const (
	rsu = devices + ".18"

	rsuRadios      = rsu + ".1.2.1" // rsuRadioEntry
	radioName      = rsuRadios + ".2"
	radioEnable    = rsuRadios + ".3"
	radioType      = rsuRadios + ".4"
	radioChannel   = rsuRadios + ".8"
	radioPower     = rsuRadios + ".10"
	rsuSatellites  = rsu + ".2.1.0"
	repeatEnable   = rsu + ".3.2.1.8"
	rsuLatitude    = rsu + ".6.6.0"
	rsuLongitude   = rsu + ".6.7.0"
	rsuElevation   = rsu + ".6.8.0"
	rsuDeviation   = rsu + ".6.10.0"
	enrollStatus   = rsu + ".8.2.0"
	enrollExpires  = rsu + ".8.6.0"
	certPSID       = rsu + ".8.10.1.2"
	certState      = rsu + ".8.10.1.3"
	certHours      = rsu + ".8.10.1.4"
	countPSID      = rsu + ".11.2.1.2"
	countDirection = rsu + ".11.2.1.4"
	countTotal     = rsu + ".11.2.1.6"
	rsuUptime      = rsu + ".12.1.0"
	rsuTemperature = rsu + ".12.2.0"
	rsuMIB         = rsu + ".13.1.0"
	rsuFirmware    = rsu + ".13.2.0"
	rsuLocation    = rsu + ".13.3.0"
	rsuID          = rsu + ".13.4.0"
	rsuMode        = rsu + ".16.2.0"
	rsuModeStatus  = rsu + ".16.3.0"
	rsuReboot      = rsu + ".16.4.0"
	rsuClock       = rsu + ".16.5.0"
	rsuStatus      = rsu + ".16.10.0"
	rsuPC5         = rsu + ".16.11.0" // version 1A
	serviceName    = rsu + ".19.2.1.2"
	serviceStatus  = rsu + ".19.2.1.3"
	serviceDesc    = rsu + ".19.2.1.4"
)

const (
	rsuStandby = 2
	rsuOperate = 3
)

var (
	rsuModes     = names("other", "standby", "operate", "fault")
	rsuStates    = names("other", "ok", "warning", "critical", "unknown")
	rsuClocks    = names("other", "crystal", "gnss", "ntp")
	pc5States    = names("other", "ok", "suspended", "error")
	enrollStates = names("other", "unknown", "not_enrolled", "enrolled")
	certStates   = names("other", "valid", "not_valid", "future", "expiring", "unknown")
	radioTypes   = names("other", "dsrc", "c-v2x")
)

// roadside is what a client knows of a roadside unit.
type roadside struct {
	radios, certs, counters, services []int
	psids                             map[int]string // of counters
	directions                        map[int]string
	certFor                           map[int]string
	serviceNames                      map[int]string
	found                             time.Time
	uptime                            int64
	totals                            map[string]float64 // at the last reading
	read                              time.Time
	described                         bool
}

// messageKinds are the PSIDs, in the P-encoding of IEEE 1609.12, of what
// roadside units and vehicles mostly send.
var messageKinds = map[string]string{"20": "bsm", "27": "psm", "8000": "rtcm", "8002": "spat_map", "8003": "tim", "8007": "wsa",
	"E0000015": "ssm", "E0000016": "srm", "00": "any"}

func messageKind(psid string) string {
	if k := messageKinds[psid]; k != "" {
		return k
	}
	return "psid_" + strings.ToLower(psid)
}

// trimPSID writes a PSID in as many digits as it has. Units may fill it up
// to 4 octets with zeros; its first bits say how long it really is.
func trimPSID(b []byte) string {
	for len(b) > 1 && b[0] == 0 {
		b = b[1:]
	}
	if len(b) == 0 {
		return "00"
	}
	size := 1
	switch {
	case b[0] >= 0xe0:
		size = 4
	case b[0] >= 0xc0:
		size = 3
	case b[0] >= 0x80:
		size = 2
	}
	if len(b) > size && strings.Trim(string(b[size:]), "\x00") == "" {
		b = b[:size]
	}
	return strings.ToUpper(hex.EncodeToString(b))
}

func (c *Client) findRoadside() error {
	if c.unit != nil && time.Since(c.unit.found) < recheck {
		return nil
	}
	u := &roadside{found: time.Now(), psids: map[int]string{}, directions: map[int]string{}, certFor: map[int]string{}, serviceNames: map[int]string{}}
	if c.unit != nil {
		u.totals, u.read, u.uptime = c.unit.totals, c.unit.read, c.unit.uptime
	}
	// The indexes can't be read themselves, so go by another column.
	rows := func(oid string, each func(n int, v any)) ([]int, error) {
		found, err := c.column(oid)
		if err != nil {
			return nil, err
		}
		var list []int
		for index, v := range found {
			if n, err := strconv.Atoi(index); err == nil {
				list = append(list, n)
				if each != nil {
					each(n, v)
				}
			}
		}
		slices.Sort(list)
		return list, nil
	}
	var err error
	if u.radios, err = rows(radioType, nil); err != nil {
		return err
	}
	if u.services, err = rows(serviceName, func(n int, v any) {
		if b, ok := v.([]byte); ok {
			u.serviceNames[n] = readable(b)
		}
	}); err != nil {
		return err
	}
	if len(u.radios) == 0 && len(u.services) == 0 {
		return errors.New("the device answers but is no roadside unit (NTCIP 1218)")
	}
	if u.certs, err = rows(certPSID, func(n int, v any) {
		b, _ := v.([]byte)
		var kinds []string
		for ; len(b) >= 4; b = b[4:] {
			kinds = append(kinds, messageKind(trimPSID(b[:4])))
		}
		if len(b) > 0 {
			kinds = append(kinds, messageKind(trimPSID(b)))
		}
		u.certFor[n] = strings.Join(kinds, ", ")
	}); err != nil {
		return err
	}
	if u.counters, err = rows(countPSID, func(n int, v any) {
		b, _ := v.([]byte)
		u.psids[n] = messageKind(trimPSID(b))
	}); err != nil {
		return err
	}
	if _, err = rows(countDirection, func(n int, v any) {
		d, _ := v.(int64)
		u.directions[n] = map[int64]string{1: "received", 2: "sent"}[d]
	}); err != nil {
		return err
	}
	c.unit = u
	return nil
}

func readable(b []byte) string { return strings.TrimSpace(strings.ToValidUTF8(string(b), "?")) }

// ReadRoadside reads a roadside unit: mode, status, uptime (hours),
// temperature, satellites, clock_source, latitude, longitude, elevation and
// position_deviation (meters off its reference location); radio<n>.enabled,
// .channel and .power (dBm); pc5_status on version 1A; stored_messages and
// stored_messages_on; sent_<kind> and received_<kind>, messages since it
// started, with their _rate per second; enrollment, enrollment_days,
// certificates_valid and certificate_hours, what the one that ends first has
// left; and error and faults, a line for each thing that is wrong.
func (c *Client) ReadRoadside() (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.findRoadside(); err != nil {
		return nil, []error{err}
	}
	u := c.unit
	ask := []string{rsuSatellites, rsuLatitude, rsuLongitude, rsuElevation, rsuDeviation, enrollStatus, enrollExpires, rsuUptime, rsuTemperature,
		rsuModeStatus, rsuClock, rsuStatus, rsuPC5}
	row := func(oid string, n int) string { return fmt.Sprintf("%s.%d", oid, n) }
	for _, x := range []struct {
		rows []int
		cols []string
	}{{u.radios, []string{radioEnable, radioChannel, radioPower}}, {u.services, []string{serviceStatus, serviceDesc}},
		{u.certs, []string{certState, certHours}}, {u.counters, []string{countTotal}}} {
		for _, n := range x.rows {
			for _, col := range x.cols {
				ask = append(ask, row(col, n))
			}
		}
	}
	v, err := c.get(ask...)
	if err != nil {
		return nil, []error{err}
	}
	now := time.Now()
	stored, err := c.column(repeatEnable)
	if err != nil {
		return nil, []error{err}
	}

	out := map[string]any{}
	var faults []string
	word := func(stream, oid string, names func(int64) string) string {
		n, ok := v.num(oid)
		if !ok {
			return ""
		}
		s := names(n)
		out[stream] = s
		return s
	}
	// number leaves out what is outside of the range: values that stand for
	// none.
	number := func(stream, oid string, by float64, low, high int64) {
		if n, ok := v.num(oid); ok && n >= low && n <= high {
			out[stream] = float64(n) / by
		}
	}
	if word("mode", rsuModeStatus, rsuModes) == "fault" {
		faults = append(faults, "In fault mode: it takes nothing but new software")
	}
	overall := word("status", rsuStatus, rsuStates)
	word("clock_source", rsuClock, rsuClocks)
	if word("pc5_status", rsuPC5, pc5States) == "error" {
		faults = append(faults, "C-V2X radio: error")
	}
	number("temperature", rsuTemperature, 1, -100, 100)
	number("satellites", rsuSatellites, 1, 0, 128)
	number("latitude", rsuLatitude, 1e7, -900000000, 900000000)
	number("longitude", rsuLongitude, 1e7, -1800000000, 1800000000)
	number("elevation", rsuElevation, 100, -100000, 1000000)
	number("position_deviation", rsuDeviation, 1, 0, 20000)

	restarted := false
	if n, ok := v.num(rsuUptime); ok {
		out["uptime"] = math.Round(float64(n)/36) / 100
		restarted = n < u.uptime
		u.uptime = n
	}
	for _, n := range u.radios {
		name := fmt.Sprintf("radio%d", n)
		if on, ok := v.num(row(radioEnable, n)); ok {
			out[name+".enabled"] = on == 1
		}
		number(name+".channel", row(radioChannel, n), 1, 0, 255)
		number(name+".power", row(radioPower, n), 1, -127, 127)
	}
	on := 0
	for _, x := range stored {
		if x == int64(1) {
			on++
		}
	}
	out["stored_messages"], out["stored_messages_on"] = float64(len(stored)), float64(on)

	// One kind of message can have a counter for each channel.
	totals := map[string]float64{}
	for _, n := range u.counters {
		if x, ok := v.num(row(countTotal, n)); ok && u.directions[n] != "" {
			totals[u.directions[n]+"_"+u.psids[n]] += float64(x)
		}
	}
	seconds := now.Sub(u.read).Seconds()
	for k, x := range totals {
		out[k] = x
		if was, ok := u.totals[k]; ok && !restarted && x >= was && seconds > 0 {
			out[k+"_rate"] = math.Round((x-was)/seconds*100) / 100
		}
	}
	u.totals, u.read = totals, now

	for _, n := range u.services {
		s, ok := v.num(row(serviceStatus, n))
		if state := rsuStates(s); ok && (state == "warning" || state == "critical") {
			line := fmt.Sprintf("%s: %s", u.serviceNames[n], state)
			if b, _ := v.bytes(row(serviceDesc, n)); len(b) > 0 {
				line += ", " + readable(b)
			}
			faults = append(faults, line)
		}
	}
	if len(faults) == 0 && (overall == "warning" || overall == "critical") {
		faults = append(faults, "Status: "+overall)
	}

	word("enrollment", enrollStatus, enrollStates)
	if b, ok := v.bytes(enrollExpires); ok {
		if t, ok := dateAndTime(b); ok {
			out["enrollment_days"] = math.Floor(t.Sub(now).Hours() / 24)
		}
	}
	valid, least := 0, int64(-1)
	for _, n := range u.certs {
		state, ok := v.num(row(certState, n))
		if !ok {
			continue
		}
		left, hasLeft := v.num(row(certHours, n))
		if left == 255 { // it has ended
			left = 0
			state = 3
		}
		switch certStates(state) {
		case "valid", "expiring":
			valid++
		case "not_valid":
			faults = append(faults, fmt.Sprintf("Certificate %d (%s): not valid", n, u.certFor[n]))
		}
		if hasLeft && certStates(state) != "future" && (least < 0 || left < least) {
			least = left
		}
	}
	if len(u.certs) > 0 {
		out["certificates_valid"] = float64(valid)
	}
	if least >= 0 {
		out["certificate_hours"] = float64(least)
	}
	out["error"], out["faults"] = len(faults) > 0, strings.Join(faults, "\n")
	return out, nil
}

// dateAndTime reads SNMP's DateAndTime, of 8 octets in UTC or 11 with the
// time zone.
func dateAndTime(b []byte) (time.Time, bool) {
	if len(b) != 8 && len(b) != 11 || b[2] < 1 || b[2] > 12 || b[3] < 1 || b[3] > 31 {
		return time.Time{}, false
	}
	t := time.Date(int(b[0])<<8|int(b[1]), time.Month(b[2]), int(b[3]), int(b[4]), int(b[5]), int(b[6]), 0, time.UTC)
	if len(b) == 11 {
		off := time.Duration(b[9])*time.Hour + time.Duration(b[10])*time.Minute
		if b[8] == '+' {
			off = -off
		}
		t = t.Add(off)
	}
	return t, true
}

// RoadsideInfo describes a roadside unit.
type RoadsideInfo struct {
	ID       string      `json:"id,omitempty"`
	Location string      `json:"location,omitempty"`
	Firmware string      `json:"firmware,omitempty"`
	MIB      string      `json:"mib,omitempty"`
	Radios   []RadioInfo `json:"radios"`
}

// RadioInfo is one radio of a roadside unit.
type RadioInfo struct {
	Number int    `json:"number"`
	Name   string `json:"name,omitempty"`
	Type   string `json:"type"`
}

// RoadsideAttributes describes the unit, as "rsu", a RoadsideInfo. It is nil
// when nothing is new since the last call.
func (c *Client) RoadsideAttributes() (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.unit == nil || c.unit.described {
		return nil, nil
	}
	ask := []string{rsuID, rsuLocation, rsuFirmware, rsuMIB}
	for _, n := range c.unit.radios {
		ask = append(ask, fmt.Sprintf("%s.%d", radioName, n), fmt.Sprintf("%s.%d", radioType, n))
	}
	v, err := c.get(ask...)
	if err != nil {
		return nil, err
	}
	text := func(oid string) string { b, _ := v.bytes(oid); return readable(b) }
	info := RoadsideInfo{ID: text(rsuID), Location: text(rsuLocation), Firmware: text(rsuFirmware), MIB: text(rsuMIB), Radios: []RadioInfo{}}
	for _, n := range c.unit.radios {
		kind, _ := v.num(fmt.Sprintf("%s.%d", radioType, n))
		info.Radios = append(info.Radios, RadioInfo{n, text(fmt.Sprintf("%s.%d", radioName, n)), radioTypes(kind)})
	}
	c.unit.described = true
	return map[string]any{"rsu": info}, nil
}

// RoadsideOrder is something to have a roadside unit do.
type RoadsideOrder struct {
	Mode   string // operate or standby, in which its radios are off
	Reboot bool
	Radio  int // to switch on or off
	On     bool
}

var radioStream = regexp.MustCompile(`^radio([1-9]\d?)\.enabled$`)

// ParseRoadside reads an order: a value for the stream mode, reboot or
// radio<n>.enabled.
func ParseRoadside(stream string, value json.RawMessage) (RoadsideOrder, error) {
	var o RoadsideOrder
	switch m := radioStream.FindStringSubmatch(stream); {
	case stream == "mode":
		if json.Unmarshal(value, &o.Mode); o.Mode != "operate" && o.Mode != "standby" {
			return o, errors.New("the mode must be operate or standby")
		}
	case stream == "reboot":
		if json.Unmarshal(value, &o.Reboot); !o.Reboot {
			return o, errors.New("write true to reboot it")
		}
	case m != nil:
		o.Radio, _ = strconv.Atoi(m[1])
		if string(value) != "null" && json.Unmarshal(value, &o.On) == nil {
			break
		}
		var n float64
		if json.Unmarshal(value, &n) != nil || string(value) == "null" || n != 0 && n != 1 {
			return o, errors.New("switch a radio with true or false")
		}
		o.On = n == 1
	default:
		return o, fmt.Errorf("%q is not writable on a roadside unit", stream)
	}
	return o, nil
}

// settle is how long a unit gets to change its mode.
const settle = 10 * time.Second

// CommandRoadside carries out an order. For a mode or a radio it returns
// once the unit says that it is so, for a reboot once the unit has agreed.
func (c *Client) CommandRoadside(o RoadsideOrder) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.findRoadside(); err != nil {
		return err
	}
	if o.Reboot {
		if err := c.set(rsuReboot, 1); err != nil {
			return fmt.Errorf("could not reboot it: %w", err)
		}
		return nil
	}
	mode, err := c.get(rsuModeStatus)
	if err != nil {
		return err
	}
	now, _ := mode.num(rsuModeStatus)
	if o.Radio > 0 {
		if !slices.Contains(c.unit.radios, o.Radio) {
			return fmt.Errorf("the unit has no radio %d", o.Radio)
		}
		if o.On && now == rsuStandby {
			return errors.New("the unit is in standby, where all radios are off: set its mode to operate first")
		}
		want := 0
		if o.On {
			want = 1
		}
		oid := fmt.Sprintf("%s.%d", radioEnable, o.Radio)
		if err := c.set(oid, want); err != nil {
			return fmt.Errorf("could not switch the radio: %w", err)
		}
		return c.took(oid, want, "radio's state")
	}
	want := map[string]int64{"standby": rsuStandby, "operate": rsuOperate}[o.Mode]
	if err := c.set(rsuMode, int(want)); err != nil {
		if refused(err) && rsuModes(now) == "fault" {
			return errors.New("the unit is in fault mode, where it takes nothing but new software")
		}
		return fmt.Errorf("could not set the mode: %w", err)
	}
	for until := time.Now().Add(settle); ; time.Sleep(200 * time.Millisecond) {
		v, err := c.get(rsuModeStatus)
		if err != nil {
			return fmt.Errorf("sent, but could not check it: %w", err)
		}
		if now, ok := v.num(rsuModeStatus); !ok || now == want {
			return nil
		} else if time.Now().After(until) {
			return fmt.Errorf("the unit accepted the mode but is still in %s", rsuModes(now))
		}
	}
}
