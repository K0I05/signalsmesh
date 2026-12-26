package ntcip

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// NTCIP 1206 objects.
const (
	stationID       = dcm + ".2.1.0"
	batteryVoltage  = dcm + ".2.2.0"
	chargingCurrent = dcm + ".2.3.0"
	siteID          = dcm + ".4.1.0"
	siteText        = dcm + ".4.3.0"
	studyTypes      = dcm + ".5.5.1.2"
	studyFiles      = dcm + ".5.5.1.7"
	studyState      = dcm + ".6.23.1.2"
	filterRows      = dcm + ".6.8.1"    // by filter and index: 3 what, 4 from, 5 below
	binFilters      = dcm + ".6.11.1.4" // by study, heading and label
	recordSeconds   = dcm + ".7.7.1.3"
	fileRows        = dcm + ".7.11.1" // by place and number: 3 name, 4 start, 5 end, 6 size, 8 state

	// The clock of NTCIP 1201.
	globalTime = devices + ".6.3.1.0"
	localTime  = devices + ".6.3.6.0"
)

var (
	studyKinds  = names("other", "binned", "per_vehicle", "event", "array_parameters", "io_parameters", "log")
	studyStates = names("other", "idle", "primed", "recording", "validating", "error")
	// What bins can be over, below dcm.
	binKinds = map[string]string{"4.9.1.1": "array", "4.7.1": "array" /* in the standard's examples */, "1.5": "axles", "1.6": "class", "1.7": "speed", "1.8": "length",
		"1.19": "gap", "1.20": "headway", "1.25": "weight"}
)

const binnedStudy = 2

// StationInfo says what a data collection station is set up to count, in
// the attribute counter.
type StationInfo struct {
	ID          string         `json:"id,omitempty"`
	Site        string         `json:"site,omitempty"`
	Description string         `json:"description,omitempty"`
	Studies     []StationStudy `json:"studies"`
}

// StationStudy is a study: what is counted, by what.
type StationStudy struct {
	Number  int    `json:"number"`
	Type    string `json:"type"`
	Seconds int    `json:"interval,omitempty"`
	// Bins say what the parts of a stream name stand for.
	Bins []StationBin `json:"bins,omitempty"`
}

// StationBin is a range that vehicles are counted in. Speeds are in km/h,
// lengths in meters, and the rest as the station has them.
type StationBin struct {
	Name  string  `json:"name"` // as in stream names, such as class2
	From  float64 `json:"from"`
	Below float64 `json:"below"`
}

// bin is a range of a heading of a study.
type bin struct {
	what      string // array, class, speed or so
	from, end int64  // up to, but not including, the end
	name      string
}

// headings are the bins of a study, by heading and then label, in order.
type headings [][]bin

// Reading is what was counted over a time that has passed.
type Reading struct {
	Time   time.Time // the end of it
	Values map[string]any
}

// StationState is what has been read of a station's files, to be kept until
// the next time.
type StationState struct {
	Files map[string]int64 `json:"files"` // sizes, by name
	Last  map[int]int64    `json:"last"`  // end of the last row, by study, in the station's time
}

// maxBins limits the streams of a study.
const maxBins = 200

// ReadStation reads how a data collection station is: battery_voltage (V),
// charging_current (mA), clock_error (seconds it is ahead) and for each
// study its status, as study<n>.status. The counts are in ReadCounts.
func (c *Client) ReadStation() (map[string]any, []error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	states, err := c.column(studyState)
	if err != nil {
		return nil, []error{err}
	}
	v, err := c.get(batteryVoltage, chargingCurrent, globalTime, localTime)
	if err != nil {
		return nil, []error{err}
	}
	out := map[string]any{}
	if n, ok := v.num(batteryVoltage); ok {
		out["battery_voltage"] = tenths(n)
	}
	if n, ok := v.num(chargingCurrent); ok {
		out["charging_current"] = float64(n)
	}
	if _, ahead, ok := clockOf(v, time.Now()); ok {
		out["clock_error"] = math.Round(ahead.Seconds())
	}
	for index := range states {
		if n, ok := states.num(index); ok {
			out["study"+index+".status"] = studyStates(n)
		}
	}
	if len(out) == 0 {
		return nil, []error{errors.New("the device answers but is no data collection station (NTCIP 1206)")}
	}
	return out, nil
}

// clockOf compares the station's clock with ours: how far its local time is
// from UTC, and how far it is ahead of the real time. Without its UTC
// clock, time zones are taken to be whole quarters of an hour.
func clockOf(v values, now time.Time) (zone, ahead time.Duration, ok bool) {
	local, ok := v.num(localTime)
	if !ok {
		return 0, 0, false
	}
	if utc, has := v.num(globalTime); has {
		return time.Duration(local-utc) * time.Second, time.Unix(utc, 0).Sub(now), true
	}
	diff := time.Unix(local, 0).Sub(now)
	zone = diff.Round(15 * time.Minute)
	return zone, diff - zone, true
}

// StationAttributes says what the station counts, as the attribute counter.
func (c *Client) StationAttributes() (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.detector.describedAt) < recheck {
		return nil, nil
	}
	v, err := c.get(stationID, siteID, siteText)
	if err != nil {
		return nil, err
	}
	info := StationInfo{Studies: []StationStudy{}}
	for oid, p := range map[string]*string{stationID: &info.ID, siteID: &info.Site, siteText: &info.Description} {
		if b, ok := v.bytes(oid); ok {
			*p = label(b)
		}
	}
	var columns [3]values
	for i, oid := range []string{studyTypes, studyFiles, recordSeconds} {
		if columns[i], err = c.column(oid); err != nil {
			return nil, err
		}
	}
	bins, err := c.binSetup()
	if err != nil {
		return nil, err
	}
	for index := range columns[0] {
		n, err := strconv.Atoi(index)
		kind, ok := columns[0].num(index)
		if err != nil || !ok {
			continue
		}
		s := StationStudy{Number: n, Type: studyKinds(kind)}
		if f, ok := columns[1].num(index); ok {
			seconds, _ := columns[2].num(fmt.Sprintf("%d.1", f))
			s.Seconds = int(seconds)
		}
		for _, h := range bins[n] {
			for _, b := range h {
				if b.what != "array" {
					scale := map[string]float64{"speed": 0.036, "length": 0.01}[b.what]
					s.Bins = append(s.Bins, StationBin{b.name, round(b.from, scale), round(b.end, scale)})
				}
			}
		}
		info.Studies = append(info.Studies, s)
	}
	slices.SortFunc(info.Studies, func(a, b StationStudy) int { return a.Number - b.Number })
	c.detector.describedAt = time.Now()
	return map[string]any{"counter": info}, nil
}

func round(n int64, scale float64) float64 {
	if scale == 0 {
		return float64(n)
	}
	return math.Round(float64(n)*scale*10) / 10
}

// binSetup reads how the studies are binned, by study.
func (c *Client) binSetup() (map[int]headings, error) {
	rows, err := c.column(binFilters)
	if err != nil {
		return nil, err
	}
	var parts [3]values
	for i := range parts {
		if parts[i], err = c.column(fmt.Sprintf("%s.%d", filterRows, i+3)); err != nil {
			return nil, err
		}
	}
	filters := map[int64]bin{}
	for index := range parts[1] {
		filter, first, ok := strings.Cut(index, ".")
		n, err := strconv.ParseInt(filter, 10, 64)
		if !ok || err != nil || first != "1" {
			continue // a bin with several conditions is told by the first
		}
		what, _ := parts[0].bytes(index)
		b := bin{what: strings.TrimPrefix(strings.TrimPrefix(string(what), "."), dcm+".")}
		b.from, _ = parts[1].num(index)
		b.end, _ = parts[2].num(index)
		filters[n] = b
	}
	var places [][4]int64
	for index := range rows {
		var p [4]int64
		if n, _ := fmt.Sscanf(index, "%d.%d.%d", &p[0], &p[1], &p[2]); n != 3 {
			continue
		}
		p[3], _ = rows.num(index)
		places = append(places, p)
	}
	return arrange(places, filters), nil
}

// setup finds the same in the header of a data file, if it is there.
func (f *stationFile) setup() map[int]headings {
	filters := map[int64]bin{}
	for _, r := range f.tables["6.8"] {
		if len(r) < 5 || r[1] != int64(1) {
			continue
		}
		n, _ := r[0].(int64)
		what, _ := r[2].(string)
		b := bin{what: strings.TrimPrefix(what, dcm+".")}
		b.from, _ = r[3].(int64)
		b.end, _ = r[4].(int64)
		filters[n] = b
	}
	var places [][4]int64
	for _, r := range f.tables["6.11"] {
		var p [4]int64
		for i := range min(len(p), len(r)) {
			p[i], _ = r[i].(int64)
		}
		places = append(places, p)
	}
	if len(filters) == 0 {
		return nil
	}
	return arrange(places, filters)
}

// arrange puts bins in the order that the counts have: places are study,
// heading, label and filter.
func arrange(places [][4]int64, filters map[int64]bin) map[int]headings {
	slices.SortFunc(places, func(a, b [4]int64) int { return slices.Compare(a[:], b[:]) })
	out := map[int]headings{}
	var last [4]int64
	for _, p := range places {
		study := int(p[0])
		if p[0] != last[0] || p[1] != last[1] {
			out[study] = append(out[study], nil)
		}
		last = p
		b := filters[p[3]]
		kind, known := binKinds[b.what]
		if !known {
			kind = fmt.Sprintf("heading%d_", p[1])
		}
		// An array or a class goes by its own number, a range by its label.
		n := p[2]
		if (kind == "array" || kind == "class") && b.end == b.from+1 {
			n = b.from
		}
		b.what, b.name = kind, fmt.Sprintf("%s%d", kind, n)
		h := out[study]
		h[len(h)-1] = append(h[len(h)-1], b)
	}
	return out
}

// counts reads the counts of one recording interval into streams: how many
// passed each array of sensors, and how many of those in each bin.
func (h headings) counts(study int, data []byte) (map[string]any, []byte, error) {
	bins := 1
	for _, b := range h {
		if bins *= len(b); bins > 1<<16 {
			return nil, nil, errors.New("too many bins")
		}
	}
	size := int(data[0])
	if size < 1 || size > 4 || len(data) < 1+size*bins {
		return nil, nil, fmt.Errorf("study %d has data for other bins than it is set up with", study)
	}
	sums := map[string]float64{}
	for i := range bins {
		n := 0
		for _, c := range data[1+i*size : 1+(i+1)*size] {
			n = n<<8 | int(c)
		}
		// Heading 1 goes round fastest.
		at, rest := fmt.Sprintf("study%d", study), i
		var names []string
		for _, b := range h {
			if one := b[rest%len(b)]; one.what == "array" {
				at += "." + one.name
			} else {
				names = append(names, one.name)
			}
			rest /= len(b)
		}
		sums[at+".volume"] += float64(n)
		if bins <= maxBins {
			for _, name := range names {
				sums[at+"."+name+".volume"] += float64(n)
			}
		}
	}
	out := map[string]any{}
	for k, n := range sums {
		out[k] = n
	}
	return out, data[1+size*bins:], nil
}

// dataFile is one that the station has.
type dataFile struct {
	name             string
	start, end, size int64
	state            int64
}

const (
	fileOpen   = 1
	fileClosed = 2
)

// ReadCounts reads what a station's binned studies have counted since the
// last time, from its data files. Only the first time, it leaves out what is
// older than most. The state is to be kept once the readings are safe. A
// station that has a lot gives it in several goes; more says that there is.
func (c *Client) ReadCounts(access FileAccess, state StationState, most time.Duration) (readings []Reading, next StationState, more bool, errs []error) {
	next = StationState{Files: map[string]int64{}, Last: maps.Clone(state.Last)}
	if next.Last == nil {
		next.Last = map[int]int64{}
	}
	fail := func(err error) ([]Reading, StationState, bool, []error) {
		return readings, next, false, append(errs, err)
	}
	files, zone, bins, err := c.listFiles()
	if err != nil {
		return nil, state, false, []error{err}
	}
	oldest := time.Now().Add(zone - most).Unix()
	var get []dataFile
	for _, f := range files {
		size, seen := state.Files[f.name]
		if seen {
			next.Files[f.name] = size
		}
		if len(state.Last) == 0 && f.end < oldest {
			next.Files[f.name] = f.size
			continue
		}
		if f.state != fileOpen && f.state != fileClosed || seen && size == f.size {
			continue
		}
		get = append(get, f)
	}
	if len(get) == 0 {
		return nil, next, false, nil
	}
	const atOnce = 40
	if len(get) > atOnce {
		get, more = get[:atOnce], true
	}
	session, err := access.open()
	if err != nil {
		return fail(fmt.Errorf("the station's files can't be reached over FTP: %w", err))
	}
	defer session.close()
	for _, f := range get {
		b, err := session.read(f.name)
		if err != nil {
			return fail(fmt.Errorf("reading %s: %w", f.name, err))
		}
		file, err := parseStationFile(b)
		if err != nil {
			if f.state == fileClosed {
				errs = append(errs, fmt.Errorf("%s: %w", f.name, err))
				next.Files[f.name] = f.size // it won't get better
			}
			continue // or it was being written to
		}
		setup := file.setup()
		if setup == nil {
			setup = bins
		}
		for _, r := range file.rows {
			h := setup[r.study]
			if len(h) == 0 || r.end <= next.Last[r.study] || len(state.Last) == 0 && r.end < oldest || r.end <= r.start {
				continue
			}
			got, err := h.readings(r, zone)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", f.name, err))
				break
			}
			readings = append(readings, got...)
			next.Last[r.study] = r.end
		}
		next.Files[f.name] = f.size
	}
	return readings, next, more, errs
}

// readings are the recording intervals in a row of data.
func (h headings) readings(r dataRow, zone time.Duration) ([]Reading, error) {
	n, data := max(r.records, 1), r.data
	if len(data) == 0 || r.records == 0 {
		// Nothing passed: counts of zero.
		bins := 1
		for _, b := range h {
			bins *= len(b)
		}
		n, data = 1, append([]byte{1}, make([]byte, min(bins, 1<<16))...)
	}
	size := data[0]
	each := time.Duration(r.end-r.start) * time.Second / time.Duration(n)
	var out []Reading
	for i := range n {
		values, rest, err := h.counts(r.study, data)
		if err != nil {
			return nil, err
		}
		end := time.Unix(r.start, 0).Add(each*time.Duration(i+1) - zone)
		out = append(out, Reading{Time: end, Values: values})
		data = append([]byte{size}, rest...) // it is given only once
	}
	return out, nil
}

// maxClockError is how wrong a station's clock may be before its counts
// would be filed under a time that misleads.
const maxClockError = 5 * time.Minute

// listFiles lists the station's data files from the oldest, with the
// station's distance from UTC and how its studies are binned.
func (c *Client) listFiles() ([]dataFile, time.Duration, map[int]headings, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, err := c.get(globalTime, localTime)
	if err != nil {
		return nil, 0, nil, err
	}
	zone, ahead, ok := clockOf(v, time.Now())
	if !ok {
		return nil, 0, nil, errors.New("the station has no clock (NTCIP 1201), so its counts can't be put in time")
	}
	if ahead.Abs() > maxClockError {
		return nil, 0, nil, fmt.Errorf("the station's clock is wrong by %s, so its counts are left on it until that is put right", ahead.Abs().Round(time.Second))
	}
	var columns [5]values
	for i, n := range []int{3, 4, 5, 6, 8} {
		if columns[i], err = c.column(fmt.Sprintf("%s.%d", fileRows, n)); err != nil {
			return nil, 0, nil, err
		}
	}
	var files []dataFile
	for index := range columns[0] {
		b, ok := columns[0].bytes(index)
		if !ok || len(b) == 0 {
			continue
		}
		f := dataFile{name: string(b)}
		for i, p := range []*int64{&f.start, &f.end, &f.size, &f.state} {
			*p, _ = columns[i+1].num(index)
		}
		files = append(files, f)
	}
	slices.SortFunc(files, func(a, b dataFile) int { return cmp.Or(cmp.Compare(a.start, b.start), strings.Compare(a.name, b.name)) })
	if len(files) == 0 {
		return nil, zone, nil, nil
	}
	bins, err := c.binSetup()
	return files, zone, bins, err
}
