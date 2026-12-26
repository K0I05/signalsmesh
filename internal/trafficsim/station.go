package trafficsim

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Station is a simulated data collection station (NTCIP 1206, version 1):
// an array of sensors in each lane, and two binned studies, one of vehicle
// class by array and one of speed by array. It writes their counts to data
// files, one each hour for each study, which it serves over FTP. The studies
// are fixed; SNMP can read how they are set up, but not change it.
type Station struct {
	device
	lanes   []*lane
	studies []*study
	files   []*dataFile // from the oldest
	last    int         // number of the newest

	battery int // tenths of a volt
	current int // mA
	ftpOff  bool
	kept    map[string][]byte // finished files, encoded
}

// How long files are kept, and how much there is from before the start.
const (
	keepFiles = 48 * time.Hour
	backfill  = 24 * time.Hour
)

// The vehicle criteria that the bins are over.
const (
	criterionClass = devices + ".9.1.6"
	criterionSpeed = devices + ".9.1.7" // cm/s
	criterionArray = devices + ".9.4.9.1.1"
)

type study struct {
	number    int
	criterion string
	limits    []int // of the bins of heading 1: each from one to the next
	of        func(v vehicle) int
	recording bool

	from   time.Time // of the interval under way
	counts [][]int   // by array, then bin
}

// record is a row of the data structure table.
type record struct {
	index    int
	from, to time.Time
	data     []byte // empty when nothing passed
}

type dataFile struct {
	number   int
	study    *study
	from, to time.Time // the hour it is for
	open     bool
	records  []record
}

func (f *dataFile) name(s *Station) string {
	return fmt.Sprintf("/data/s%d%s.dcm", f.study.number, time.Unix(int64(s.local(f.from)), 0).UTC().Format("060102T15"))
}

// NewStation makes a data collection station with a day of data.
func NewStation(cfg Config) (*Station, error) {
	if cfg.Version > 1 {
		return nil, errors.New("NTCIP 1206 has only version 1")
	}
	cfg.Version = 1
	if cfg.Lanes == 0 {
		cfg.Lanes = 4
	}
	if cfg.Period == 0 {
		cfg.Period = 15 * time.Minute
	}
	if cfg.Lanes < 1 || cfg.Lanes > 8 || cfg.Period < time.Minute || time.Hour%cfg.Period != 0 {
		return nil, errors.New("a station has 1 to 8 lanes, and an interval that goes evenly into an hour and is a minute or more")
	}
	s := &Station{battery: 128, current: 450, kept: map[string][]byte{}}
	s.setUp(cfg, "station", "Simulated data collection station, NTCIP 1206 version 1")
	s.load(devices+".9", "station.txt")
	cms := func(kmh int) int { return (kmh*1000 + 18) / 36 }
	s.studies = []*study{
		{number: 1, criterion: criterionClass, limits: []int{1, 2, 3, 4, 5}, of: func(v vehicle) int { return v.class }, recording: true},
		{number: 2, criterion: criterionSpeed, limits: []int{0, cms(50), cms(70), cms(90), cms(110), cms(300)},
			of: func(v vehicle) int { return int(v.speed / 0.036) }, recording: true},
	}
	s.advance = s.step
	s.rows = s.tables
	s.attach()
	begin := s.started.Add(-backfill).Truncate(time.Hour)
	s.lanes = newLanes(cfg.Lanes, cfg.Seed, begin)
	for _, st := range s.studies {
		st.begin(begin, cfg.Lanes)
	}
	s.step(s.started)
	return s, nil
}

func (st *study) begin(from time.Time, arrays int) {
	st.from, st.counts = from, make([][]int, arrays)
	for i := range st.counts {
		st.counts[i] = make([]int, len(st.limits)-1)
	}
}

func (st *study) count(array int, v vehicle) {
	x := st.of(v)
	for i := range len(st.limits) - 1 {
		if x >= st.limits[i] && x < st.limits[i+1] {
			st.counts[array][i]++
		}
	}
}

// packet is the counts the way a data file has them: the size of a count,
// then the counts, with the bins of heading 1 going round fastest.
func (st *study) packet() []byte {
	most := 0
	for _, a := range st.counts {
		most = max(most, slices.Max(a))
	}
	if most == 0 {
		return nil
	}
	size := 1
	for most>>(8*size) > 0 {
		size++
	}
	out := []byte{byte(size)}
	for _, a := range st.counts {
		for _, n := range a {
			out = append(out, binary.BigEndian.AppendUint32(nil, uint32(n))[4-size:]...)
		}
	}
	return out
}

// step brings the counts and files to the present.
func (s *Station) step(now time.Time) {
	for {
		end := s.studies[0].from.Add(s.cfg.Period)
		if end.After(now) {
			break
		}
		s.pass(end)
		for _, st := range s.studies {
			s.write(st, end)
			st.begin(end, len(s.lanes))
		}
	}
	s.pass(now)
	hour := now.Truncate(time.Hour)
	for _, f := range s.files {
		if f.open && !f.to.After(hour) {
			f.open, s.stale = false, true
		}
	}
	if n := slices.IndexFunc(s.files, func(f *dataFile) bool { return f.to.After(now.Add(-keepFiles)) }); n > 0 {
		for _, f := range s.files[:n] {
			delete(s.kept, f.name(s))
		}
		s.files, s.stale = slices.Delete(s.files, 0, n), true
	}
}

func (s *Station) pass(until time.Time) {
	for i, l := range s.lanes {
		l.until(until, func(v vehicle) {
			for _, st := range s.studies {
				st.count(i, v)
			}
		})
	}
}

// write adds the interval that ends to the file of its hour.
func (s *Station) write(st *study, end time.Time) {
	if !st.recording {
		return
	}
	var f *dataFile
	hour := st.from.Truncate(time.Hour)
	for _, x := range s.files {
		if x.study == st && x.from.Equal(hour) {
			f = x
		}
	}
	if f == nil {
		s.last++
		f = &dataFile{number: s.last, study: st, from: hour, to: hour.Add(time.Hour), open: true}
		s.files, s.stale = append(s.files, f), true
	}
	f.records = append(f.records, record{len(f.records) + 1, st.from, end, st.packet()})
	delete(s.kept, f.name(s))
}

func (s *Station) encoded(f *dataFile) []byte {
	b, ok := s.kept[f.name(s)]
	if !ok {
		b = s.encode(f)
		s.kept[f.name(s)] = b
	}
	return b
}

func (s *Station) file(at []uint32) *dataFile {
	for _, f := range s.files {
		if f.number == int(at[1]) {
			return f
		}
	}
	return s.files[0] // not reached: the tree has only the files there are
}

func (s *Station) tables(index string) [][]uint32 {
	arrays := count(s.cfg.Lanes)
	switch index {
	case "dcmVCIndex":
		return count(3)
	case "dcmIOAMArrNum.dcmIOAMIONum": // two loops in each lane
		var out [][]uint32
		for i := range uint32(s.cfg.Lanes) {
			out = append(out, []uint32{i + 1, 2*i + 1}, []uint32{i + 1, 2*i + 2})
		}
		return out
	case "dcmSCStudyNum", "dcmDREStudyNum":
		return count(len(s.studies))
	case "dcmSAMStudyNum.dcmSAMArrNum":
		return cross(count(len(s.studies)), arrays)
	case "dcmBFDBinnedFilterNum.dcmBinnedFilterIndex":
		return cross(count(len(s.filters())), count(1))
	case "dcmBSCStudyNum.dcmBSCHeadingNum.dcmBSCLabelNum":
		var out [][]uint32
		for i, st := range s.studies {
			for b := range len(st.limits) - 1 {
				out = append(out, []uint32{uint32(i + 1), 1, uint32(b + 1)})
			}
			for _, a := range arrays {
				out = append(out, []uint32{uint32(i + 1), 2, a[0]})
			}
		}
		return out
	case "dcmFSFileStrucNum.dcmFileStrucIndex":
		return cross(count(1), count(len(fileObjects)))
	case "dcmFPFileStudyIndex.dcmFPFileStrucNum":
		return cross(count(len(s.studies)), count(1))
	case "dcmFDSLogIOIndex.dcmFDSFileNumber":
		var out [][]uint32
		for _, f := range s.files {
			out = append(out, []uint32{1, uint32(f.number)})
		}
		return out
	}
	return nil
}

// filter is a bin: a criterion within limits.
type filter struct {
	criterion string
	low, high int
}

// filters are the bins of all studies; the arrays come first, and are used
// by both.
func (s *Station) filters() []filter {
	var out []filter
	for i := range s.cfg.Lanes {
		out = append(out, filter{criterionArray, i + 1, i + 2})
	}
	for _, st := range s.studies {
		for i := range len(st.limits) - 1 {
			out = append(out, filter{st.criterion, st.limits[i], st.limits[i+1]})
		}
	}
	return out
}

// fileObjects are what each data file starts with, in this order.
var fileObjects = []string{devices + ".9.5.5", devices + ".9.7.7", devices + ".9.4.1", devices + ".9.6.8", devices + ".9.6.11"}

func (s *Station) attach() {
	s.read("dcmBatteryVoltage", func([]uint32) any { return s.battery })
	s.read("dcmChargingCurrent", func([]uint32) any { return s.current })
	s.constant("dcmDeviceId", s.cfg.Name)
	s.constant("dcmSiteDescription", "SIMULATED STATION")
	s.constant("dcmNumArrays", s.cfg.Lanes)
	s.constant("dcmNumFileStructures", 1)
	// Where a column is an index of its table, it says which row it is in.
	for i, names := range [][]string{
		{"dcmVCIndex", "dcmIOAMArrNum", "dcmSCStudyNum", "dcmDREStudyNum", "dcmSAMStudyNum", "dcmBFDBinnedFilterNum", "dcmBSCStudyNum",
			"dcmFSFileStrucNum", "dcmFPFileStudyIndex", "dcmFDSLogIOIndex"},
		{"dcmIOAMIONum", "dcmSAMArrNum", "dcmBinnedFilterIndex", "dcmBSCHeadingNum", "dcmFileStrucIndex", "dcmFPFileStrucNum", "dcmFDSFileNumber"},
		{"dcmBSCLabelNum"}} {
		for _, name := range names {
			s.read(name, func(at []uint32) any { return int(at[i]) })
		}
	}
	for table, name := range map[string]string{"VCT": "dcmVCIndex", "LIOMT": "dcmIOAMArrNum", "SCT": "dcmSCStudyNum", "DRET": "dcmDREStudyNum", "ASMT": "dcmSAMStudyNum",
		"BFDT": "dcmBFDBinnedFilterNum", "BSCT": "dcmBSCStudyNum", "FST": "dcmFSFileStrucNum", "FPT": "dcmFPFileStudyIndex", "FDST": "dcmFDSLogIOIndex"} {
		index := s.col(name).index
		s.read("dcm"+table+"CurNumRows", func([]uint32) any { return len(s.tables(index)) })
		s.read("dcm"+table+"MaxNumRows", func([]uint32) any { return max(len(s.tables(index)), 100) })
	}
	s.read("dcmVCOID", func(at []uint32) any { return "." + []string{criterionClass, criterionSpeed, criterionArray}[at[0]-1] })
	s.constant("dcmVCBitMap", 1<<1)
	s.read("dcmSCFileStudyIndex", first)
	s.read("dcmFPRecInt", func([]uint32) any { return int(s.cfg.Period.Seconds()) })
	if s.cfg.OER {
		s.constant("dcmFPEncodingCode", 3)
	}
	s.read("dcmBinHeading", func(at []uint32) any { return "." + s.filters()[at[0]-1].criterion })
	s.read("dcmBinMinimumValue", func(at []uint32) any { return s.filters()[at[0]-1].low })
	s.read("dcmBinMaximumValue", func(at []uint32) any { return s.filters()[at[0]-1].high })
	s.read("dcmBSCFilterNum", func(at []uint32) any {
		n := int(at[2])
		if at[1] == 2 {
			return n
		}
		n += s.cfg.Lanes
		for _, st := range s.studies[:at[0]-1] {
			n += len(st.limits) - 1
		}
		return n
	})
	s.read("dcmFileStrucOID", func(at []uint32) any { return "." + fileObjects[at[1]-1] })
	s.read("dcmDREStatus", func(at []uint32) any {
		if s.studies[at[0]-1].recording {
			return 4
		}
		return 2
	})
	s.col("dcmDREControl").wrote = func(at []uint32, v any) {
		s.studies[at[0]-1].recording = v == 1 || v == 3 && s.studies[at[0]-1].recording
	}
	s.read("dcmFDSFileName", func(at []uint32) any { return s.file(at).name(s) })
	s.read("dcmFDSStartTime", func(at []uint32) any { return s.local(s.file(at).from) })
	s.read("dcmFDSEndTime", func(at []uint32) any {
		if f := s.file(at); !f.open {
			return s.local(f.to)
		}
		return s.local(s.clock())
	})
	s.read("dcmFDSFileSize", func(at []uint32) any { return len(s.encoded(s.file(at))) })
	s.read("dcmFDSOpenFlag", func(at []uint32) any {
		if s.file(at).open {
			return 1
		}
		return 2
	})
	for _, c := range s.order {
		if c.writable && c.index != "-" && c.name != "dcmDREControl" && c.name != "dcmFDSDownloadFlag" {
			c.check = func([]uint32, any) gosnmp.SNMPError { return gosnmp.GenErr } // the studies are fixed
		}
	}
}

// ---- data files, annex C.2 of the standard ----

// encoding is one of the two ways to write a data file.
type encoding struct {
	oer bool
	bytes.Buffer
}

func (e *encoding) length(n int) {
	switch {
	case n < 1<<7:
		e.WriteByte(byte(n))
	case n < 1<<8:
		e.Write([]byte{0x81, byte(n)})
	default:
		e.Write([]byte{0x82, byte(n >> 8), byte(n)})
	}
}

func (e *encoding) item(tag byte, b []byte) {
	if !e.oer {
		e.WriteByte(tag)
	}
	e.length(len(b))
	e.Write(b)
}

func (e *encoding) object(oid []uint32) {
	b := []byte{}
	if len(oid) > 2 && oid[0] == 1 && oid[1] == 3 {
		b, oid = []byte{0x2b}, oid[2:]
	}
	for _, n := range oid {
		part := []byte{byte(n & 0x7f)}
		for n >>= 7; n > 0; n >>= 7 {
			part = append([]byte{0x80 | byte(n&0x7f)}, part...)
		}
		b = append(b, part...)
	}
	e.item(6, b)
}

// number writes one with a highest value, which OER takes its size from.
func (e *encoding) number(tag byte, n, highest int64) {
	size := 1
	if e.oer {
		for highest>>(8*size) > 0 {
			size++
		}
		e.Write(binary.BigEndian.AppendUint64(nil, uint64(n))[8-size:])
		return
	}
	for n>>(8*size-1) > 0 { // and room for the sign
		size++
	}
	e.item(tag, binary.BigEndian.AppendUint64(nil, uint64(n))[8-size:])
}

// sequence writes what f does as one; in OER it has no marks, only, for a
// list, the number of its parts.
func (e *encoding) sequence(list int, f func(e *encoding)) {
	if e.oer {
		if list >= 0 {
			e.WriteByte(byte(list))
		}
		f(e)
		return
	}
	inner := &encoding{}
	f(inner)
	e.item(0x30, inner.Bytes())
}

func (e *encoding) value(o *object) {
	switch x := o.get().(type) {
	case []byte:
		e.item(4, x)
	case string:
		e.object(parseOID(x))
	case uint32:
		e.number(0x41, int64(x), 1<<32-1)
	case int:
		e.number(2, int64(x), max(o.col.high, slices.Max(append(o.col.also, 0))))
	}
}

func (s *Station) encode(f *dataFile) []byte {
	type pair struct {
		oid []uint32
		row []*object
	}
	node := parseOID(devices + ".9")
	var pairs []pair
	for _, o := range fileObjects {
		oid := parseOID(o)
		for _, c := range s.order {
			if len(c.oid) < len(oid) || !slices.Equal(c.oid[:len(oid)], oid) || c.index != "-" && c.oid[len(c.oid)-1] != 1 {
				continue
			}
			if c.index == "-" {
				pairs = append(pairs, pair{oid, []*object{{col: c, at: []uint32{0}, kind: c.kind}}})
				continue
			}
			for _, at := range s.tables(c.index) {
				if !s.concerns(f.study, o, at) {
					continue
				}
				p := pair{oid: oid}
				for _, d := range s.order {
					if len(d.oid) == len(c.oid) && slices.Equal(d.oid[:len(d.oid)-1], c.oid[:len(c.oid)-1]) {
						p.row = append(p.row, &object{col: d, at: at, kind: d.kind})
					}
				}
				pairs = append(pairs, p)
			}
		}
	}
	e := &encoding{oer: s.cfg.OER}
	e.sequence(-1, func(e *encoding) {
		e.object(append(slices.Clone(node), 10))
		e.number(2, int64(s.number("dcmMibVersionNumber")), 65535)
		e.sequence(len(pairs)+1, func(e *encoding) {
			e.sequence(-1, func(e *encoding) { // from here on numbers are below the node
				e.object(append(slices.Clone(node), 9))
				e.object(node)
			})
			for _, p := range pairs {
				e.sequence(-1, func(e *encoding) {
					e.object(p.oid[len(node):])
					if len(p.row) == 1 {
						e.value(p.row[0])
						return
					}
					e.sequence(-1, func(e *encoding) {
						for _, o := range p.row {
							e.value(o)
						}
					})
				})
			}
		})
		e.sequence(-1, func(e *encoding) {
			e.object([]uint32{6, 30})
			e.sequence(len(f.records), func(e *encoding) {
				for _, r := range f.records {
					e.sequence(-1, func(e *encoding) {
						e.number(2, int64(f.study.number), 255)
						e.number(2, int64(r.index), 255)
						e.number(0x41, int64(s.local(r.from)), 1<<32-1)
						e.number(0x41, int64(s.local(r.to)), 1<<32-1)
						e.number(2, int64(min(len(r.data), 1)), 1<<24-1)
						e.number(2, 2, 2) // no encoding of its own
						e.item(4, r.data)
					})
				}
			})
		})
	})
	return e.Bytes()
}

// concerns says whether a row of a table belongs in the files of a study.
func (s *Station) concerns(st *study, table string, at []uint32) bool {
	if table != devices+".9.6.8" {
		return int(at[0]) == st.number
	}
	c := s.filters()[at[0]-1].criterion
	return c == criterionArray || c == st.criterion
}

// State is what the web page shows.
func (s *Station) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.catchUp()
	st := s.state("Data collection station, NTCIP 1206 version 1")
	for i := range s.lanes {
		n := 0
		for _, c := range s.studies[0].counts[i] {
			n += c
		}
		st.Lights = append(st.Lights, Light{fmt.Sprintf("Lane %d", i+1), "on", fmt.Sprintf("%d so far", n)})
	}
	clock := func(t time.Time) string { return time.Unix(int64(s.local(t)), 0).UTC().Format("Jan 2 15:04") }
	t := Table{Title: "Data files", Head: []string{"Number", "Name", "From", "Bytes", "State"}}
	for _, f := range slices.Backward(s.files) {
		if len(t.Rows) == 8 {
			break
		}
		state := "finished"
		if f.open {
			state = "open"
		}
		t.Rows = append(t.Rows, []string{fmt.Sprint(f.number), f.name(s), clock(f.from), fmt.Sprint(len(s.encoded(f))), state})
	}
	st.Facts = [][2]string{{"Counting since", clock(s.studies[0].from)}, {"Interval", s.cfg.Period.String()}, {"Files", fmt.Sprint(len(s.files))},
		{"Encoding", map[bool]string{false: "BER", true: "OER"}[s.cfg.OER]}}
	st.Tables = append(st.Tables, t)
	st.Controls = append(st.Controls, laneControls(s.lanes)...)
	for i, x := range s.studies {
		st.Controls = append(st.Controls, Control{Group: "Break it", Label: fmt.Sprintf("Study %d records", i+1), Do: "record", N: i + 1, Type: "toggle", Value: x.recording})
	}
	st.Controls = append(st.Controls, Control{Group: "Break it", Label: "Gives out files", Do: "ftp", Type: "toggle", Value: !s.ftpOff},
		Control{Group: "Break it", Label: "Battery", Do: "battery", Type: "number", Value: s.battery, Max: 255, Unit: "tenths of a volt"},
		Control{Group: "Break it", Label: "Charging current", Do: "current", Type: "number", Value: s.current, Min: -100000, Max: 100000, Unit: "mA"})
	st.Controls = append(st.Controls, s.commonControls()...)
	return st
}

// Do carries out an action:
//
//	traffic (n: lane, 0 for all; text: a level), flow, speed (n, value)
//	record (n: study; on), ftp (on), battery (tenths of a volt), current (mA)
//	communications (on), loss (percent), delay (ms), skip (minutes)
func (s *Station) Do(a Action) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.catchUp()
	defer s.catchUp()
	if done, err := doLanes(s.lanes, s.clock(), a); done {
		return err
	}
	switch a.Do {
	case "record":
		if a.N < 1 || a.N > len(s.studies) {
			return errors.New("no such study")
		}
		s.studies[a.N-1].recording = a.On
	case "ftp":
		s.ftpOff = !a.On
	case "battery":
		if a.Value < 0 || a.Value > 255 {
			return errors.New("the battery is 0 to 255 tenths of a volt")
		}
		s.battery = a.Value
	case "current":
		if a.Value < -100000 || a.Value > 100000 {
			return errors.New("the current is -100000 to 100000 mA")
		}
		s.current = a.Value
	default:
		return s.do(a)
	}
	return nil
}

// Counted is the vehicles of an interval by array and bin, as in the files,
// for tests. Its start is in the station's own time.
func (s *Station) Counted(study int, from time.Time) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.files {
		for _, r := range f.records {
			if f.study.number == study && r.from.Equal(from) {
				return r.data
			}
		}
	}
	return nil
}
