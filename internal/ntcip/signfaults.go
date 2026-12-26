package ntcip

import (
	"fmt"
	"strings"
)

// What is wrong with a sign, in detail. Most of it came with version 2 of
// NTCIP 1203: a table for each kind of part, and a map with a bit per part
// that has failed.
const (
	signErrors2     = dms + ".9.7"
	failedPixels    = signErrors2 + ".2.0"
	pixelRow        = signErrors2 + ".3.1" // pixelFailureEntry: how it was found, index
	controllerError = signErrors2 + ".10.0"
	pixelTestRows   = signErrors2 + ".19.0"
	pixelShownRows  = signErrors2 + ".20.0"
	tempWarnings    = dms + ".9.9.7.0"
	tempCriticals   = dms + ".9.9.8.0"
)

const (
	partsShown  = 10 // of each kind, in the list of faults
	readingsMax = 16 // sensors of each kind
)

// partTable is the table of one kind of part.
type partTable struct {
	stream  string // failed_<stream> counts the failed ones
	what    string // for a part without a description
	maps    []int  // of failed parts
	count   int
	table   int
	status  int // column
	states  func(int64) string
	reading int // column; 0 for none
	name    string
	per     float64 // units of it in one
}

var partTables = []*partTable{
	{stream: "power_supplies", what: "power supply", maps: []int{11}, count: 12, table: 13, status: 4, reading: 5, name: "voltage", per: 100,
		states: names("failed", "", "no output", "voltage out of range", "current out of range")},
	{stream: "climate_units", what: "climate unit", maps: []int{14}, count: 16, table: 17, status: 4,
		states: names("failed", "", "failed", "not monitored")},
	{stream: "lamps", what: "lamp", maps: []int{5, 6}, count: 23, table: 24, status: 4,
		states: names("failed", "", "stuck off", "stuck on")},
	{stream: "drums", what: "drum", maps: []int{25}, count: 26, table: 27, status: 4,
		states: names("failed", "", "did not lock in place", "stuck", "in the wrong position", "position unknown")},
	{stream: "light_sensors", what: "light sensor", maps: []int{28}, count: 29, table: 30, status: 4,
		states: names("failed", "", "failed")},
	{stream: "humidity_sensors", what: "humidity sensor", maps: []int{31}, count: 32, table: 33, status: 4, reading: 3, name: "humidity", per: 1,
		states: names("failed", "", "failed")},
	{stream: "temperature_sensors", what: "temperature sensor", maps: []int{34}, count: 35, table: 36, status: 8, reading: 3, name: "temperature", per: 1,
		states: names("failed", "", "failed")},
}

func (t *partTable) at(column, row int) string {
	return fmt.Sprintf("%s.%d.1.%d.%d", signErrors2, t.table, column, row)
}

var controllerErrors = []string{"other fault", "PROM error", "processor error", "RAM error", "no contact with the display"}

// pixelFaults has the bits of pixelFailureStatus.
var pixelFaults = []string{"stuck on", "wrong color", "electrical fault", "mechanical fault", "stuck off", "partly failed"}

// set lists the numbers, from 1, of the bits that are on.
func set(m []byte) (out []int) {
	for i := range len(m) * 8 {
		if m[i/8]>>(i%8)&1 == 1 {
			out = append(out, i+1)
		}
	}
	return out
}

// readFaults adds what the tables say: failed_pixels, and for each kind of
// part the sign has failed_<parts>; the readings of its sensors, such as
// temperature1; and faults, a line for each fault. A sign of version 1 has
// only failed pixels and the state of the controller.
func (c *Client) readFaults(out map[string]any) error {
	ask := []string{failedPixels, controllerError, pixelTestRows, pixelShownRows, tempWarnings, tempCriticals}
	for _, t := range partTables {
		ask = append(ask, fmt.Sprintf("%s.%d.0", signErrors2, t.count))
		for _, m := range t.maps {
			ask = append(ask, fmt.Sprintf("%s.%d.0", signErrors2, m))
		}
	}
	v, err := c.get(ask...)
	if err != nil {
		return err
	}
	var lines []string
	add := func(what, state string) {
		if state != "" {
			lines = append(lines, what+": "+state)
		}
	}
	known := false
	if n, ok := v.num(controllerError); ok {
		known = true
		for _, i := range set([]byte{byte(n)}) {
			if i <= len(controllerErrors) {
				add("Controller", controllerErrors[i-1])
			}
		}
	}
	if n, ok := v.num(failedPixels); ok {
		known = true
		out["failed_pixels"] = float64(n)
		if err := c.pixelLines(v, int(n), add); err != nil {
			return err
		}
	}
	for _, t := range partTables {
		n, ok := v.num(fmt.Sprintf("%s.%d.0", signErrors2, t.count))
		if !ok || n == 0 {
			continue
		}
		known = true
		if err := c.partLines(t, int(n), v, out, add); err != nil {
			return err
		}
	}
	if known {
		out["faults"] = strings.Join(lines, "\n")
	}
	return nil
}

func (c *Client) pixelLines(v values, n int, add func(what, state string)) error {
	var rows []string
	for k, oid := range []string{pixelTestRows, pixelShownRows} {
		m, _ := v.num(oid)
		for i := 1; i <= int(m) && len(rows) < partsShown; i++ {
			rows = append(rows, fmt.Sprintf("%d.%d", k+2, i))
		}
	}
	if n > 0 && len(rows) == 0 { // version 1 doesn't say how they were found
		add("Pixels", fmt.Sprintf("%d failed", n))
		return nil
	}
	var oids []string
	for _, r := range rows {
		for col := 3; col <= 5; col++ {
			oids = append(oids, fmt.Sprintf("%s.%d.%s", pixelRow, col, r))
		}
	}
	// A pixel that failed a moment ago or was repaired must not be taken for
	// an object that the sign lacks.
	p, err := c.fresh(oids...)
	if err != nil {
		return err
	}
	for i := range rows {
		x, ok := p.num(oids[3*i])
		y, _ := p.num(oids[3*i+1])
		status, _ := p.num(oids[3*i+2])
		if !ok {
			continue
		}
		state := []string{}
		for _, b := range set([]byte{byte(status)}) {
			if b <= len(pixelFaults) {
				state = append(state, pixelFaults[b-1])
			}
		}
		if len(state) == 0 {
			state = []string{"failed"}
		}
		add(fmt.Sprintf("Pixel at column %d, row %d", x, y), strings.Join(state, ", "))
	}
	if n > len(rows) {
		add("Pixels", fmt.Sprintf("%d more failed", n-len(rows)))
	}
	return nil
}

func (c *Client) partLines(t *partTable, n int, v values, out map[string]any, add func(what, state string)) error {
	bad := map[int]bool{}
	for _, m := range t.maps {
		b, _ := v.bytes(fmt.Sprintf("%s.%d.0", signErrors2, m))
		for _, i := range set(b) {
			if i <= n {
				bad[i] = true
			}
		}
	}
	out["failed_"+t.stream] = float64(len(bad))
	past := map[int]string{}
	if t.name == "temperature" {
		for _, l := range []struct{ oid, text string }{{tempWarnings, "past its warning limit"}, {tempCriticals, "past its critical limit"}} {
			b, _ := v.bytes(l.oid)
			for _, i := range set(b) {
				past[i] = l.text
			}
		}
	}
	var oids []string
	var listed []int // parts with something to say
	for i := 1; i <= n; i++ {
		if t.reading > 0 && i <= readingsMax {
			oids = append(oids, t.at(t.reading, i))
		}
		if (bad[i] || past[i] != "") && len(listed) < partsShown {
			listed = append(listed, i)
			oids = append(oids, t.at(2, i), t.at(t.status, i))
		}
	}
	p, err := c.get(oids...)
	if err != nil {
		return err
	}
	for i := 1; i <= min(n, readingsMax) && t.reading > 0; i++ {
		if x, ok := p.num(t.at(t.reading, i)); ok && !(bad[i] && t.name != "voltage") {
			out[fmt.Sprintf("%s%d", t.name, i)] = float64(x) / t.per
		}
	}
	for _, i := range listed {
		what := fmt.Sprintf("%s %d", t.what, i)
		if b, _ := p.bytes(t.at(2, i)); len(strings.TrimSpace(decodeText(b))) > 0 {
			what = strings.TrimSpace(decodeText(b))
		} else {
			what = strings.ToUpper(what[:1]) + what[1:]
		}
		if bad[i] {
			state := "failed"
			if s, ok := p.num(t.at(t.status, i)); ok && t.states(s) != "" && t.states(s) != "unknown" {
				state = t.states(s)
			}
			add(what, state)
			continue
		}
		state := past[i]
		if x, ok := p.num(t.at(t.reading, i)); ok {
			state = fmt.Sprintf("%d °C, %s", x, state)
		}
		add(what, state)
	}
	if n := len(bad); n > partsShown {
		add("Others", fmt.Sprintf("%d %s failed in all", n, strings.ReplaceAll(t.stream, "_", " ")))
	}
	return nil
}

// fresh gets objects that come and go: missing ones are asked for again the
// next time.
func (c *Client) fresh(oids ...string) (values, error) {
	for _, o := range oids {
		delete(c.missing, o)
	}
	v, err := c.get(oids...)
	for _, o := range oids {
		delete(c.missing, o)
	}
	return v, err
}
