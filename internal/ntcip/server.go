package ntcip

import (
	"encoding/binary"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Server is an in-memory roadside device: an SNMP agent (versions 1 and
// 2c) holding any mix of a message sign, vehicle detectors and a weather
// station. It stands in for equipment in tests and in smedge's simulator.
type Server struct {
	Community      string // to read; default public
	WriteCommunity string // to write; default Community

	mu      sync.Mutex
	objects map[string]any // int or []byte, by OID
	order   []string       // OIDs in SNMP order; nil when out of date
	sign    *signState

	conn *net.UDPConn
	wg   sync.WaitGroup
}

// signState is what the simulated sign keeps besides its objects.
type signState struct {
	slots int
	until time.Time // end of the current message; zero for none
	now   func() time.Time
}

// Set stores an object: an int or a string.
func (s *Server) Set(oid string, v any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.put(oid, v)
}

func (s *Server) put(oid string, v any) {
	if s.objects == nil {
		s.objects = map[string]any{}
	}
	if t, ok := v.(string); ok {
		v = []byte(t)
	}
	if _, ok := s.objects[oid]; !ok {
		s.order = nil
	}
	s.objects[oid] = v
}

// Get returns an object: an int, a string, or nil.
func (s *Server) Get(oid string) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	if b, ok := s.objects[oid].([]byte); ok {
		return string(b)
	}
	return s.objects[oid]
}

// Remove takes objects away: the one given and all below it.
func (s *Server) Remove(oid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for o := range s.objects {
		if o == oid || strings.HasPrefix(o, oid+".") {
			delete(s.objects, o)
		}
	}
	s.order = nil
}

// AddSign makes the device a message sign with room for that many
// changeable messages, showing nothing.
func (s *Server) AddSign(slots int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sign = &signState{slots: slots, now: time.Now}
	s.put(maxChangeable, slots)
	for i := 1; i <= slots; i++ {
		s.putRow(memChangeable, i, "", "", 0, 0, 1, rowNotUsed)
	}
	for _, o := range []string{validateError, activateError, multiError} {
		s.put(o, 2)
	}
	s.put(multiErrorPos, 0)
	s.put(controlMode, 4)
	s.put(sourceMode, 8)
	s.put(activateState, 1)
	s.put(shortError, 0)
	s.put(doorOpen, 0)
	s.blank(1)
}

// SetClock replaces the clock of the sign, which must have been added.
func (s *Server) SetClock(now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sign.now = now
}

func (s *Server) putRow(memory, n int, multi, who string, beacon, pixel, priority, state int) {
	row := fmt.Sprintf(".%d.%d", memory, n)
	s.put(msgMulti+row, multi)
	s.put(msgOwner+row, who)
	s.put(msgBeacon+row, beacon)
	s.put(msgPixel+row, pixel)
	s.put(msgPriority+row, priority)
	s.put(msgStatus+row, state)
	crc := 0
	if state == rowValid && multi != "" {
		crc = int(messageCRC([]byte(multi), byte(beacon), byte(pixel)))
	}
	s.put(msgCRC+row, crc)
}

func (s *Server) blank(number int) {
	s.putRow(memCurrent, 1, "", "", 0, 0, number, rowValid)
	s.put(tableSource, string([]byte{memBlank, byte(number >> 8), byte(number), 0, 0}))
	s.put(timeLeft, forever)
	s.sign.until = time.Time{}
}

// AddZone gives the device a detection zone, numbered from 1.
func (s *Server) AddZone(n int, period time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := "." + strconv.Itoa(n)
	s.put(zonePeriod+row, int(period.Seconds()))
	s.put(zoneStatus+row, 2)
	s.put(sampleSequence+row+lastSample, 0)
}

// SetOutput switches an output of the detector, driven by a zone, on or off.
func (s *Server) SetOutput(n, zone int, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.put(outputZone+"."+strconv.Itoa(n), zone)
	group := fmt.Sprintf("%s.%d", outputState, (n-1)/8+1)
	bits := make([]byte, 1) // BITMAP8, an octet string
	if b, ok := s.objects[group].([]byte); ok {
		bits[0] = b[0]
	}
	bit := byte(1) << ((n - 1) % 8)
	if bits[0] &^= bit; on {
		bits[0] |= bit
	}
	s.put(group, bits)
}

// SetOutputMode sets how an output fails: on with a fault, or forced on.
func (s *Server) SetOutputMode(n int, failsafeOn, forcedOn bool) {
	var b byte
	if failsafeOn {
		b |= 1 << 7
	}
	if forcedOn {
		b |= 1 << 6
	}
	s.Set(outputMode+"."+strconv.Itoa(n), string([]byte{b}))
}

// SetZoneStatus sets a zone's state, as numbered in the standard (2 is OK).
func (s *Server) SetZoneStatus(n, status int) {
	s.Set(zoneStatus+"."+strconv.Itoa(n), status)
}

// Sample finishes a sample period of a zone: vehicles counted, the percent
// of time covered and the mean speed in km/h.
func (s *Server) Sample(n, volume int, occupancy, speed float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := "." + strconv.Itoa(n) + lastSample
	seq, _ := s.objects[sampleSequence+row].(int)
	s.put(sampleSequence+row, (seq+1)%65536)
	s.put(sampleEnd+row, int(time.Now().Unix()))
	s.put(sampleVolume+row, volume)
	s.put(sampleOcc+row, int(occupancy*10+0.5))
	kmh := int(speed*10 + 0.5)
	if volume == 0 {
		kmh = missingCount
	}
	s.put(sampleSpeed+row, kmh)
	s.put(sampleState+row, 2)
}

// Station is a weather station's readings, in the units of ReadWeather.
type Station struct {
	WindSpeed, WindDirection, WindGust          float64
	Temperature, Dewpoint, Humidity             float64
	Pressure, Visibility, PrecipitationRate     float64
	SurfaceTemperature, FreezePoint, WaterDepth float64
	// Condition and Precipitation are the numbers NTCIP 1204 gives them
	// (pavementSensorSurfaceCondition, precipitationSensorPrecipSituation).
	Condition, Precipitation int
}

// SetWeather makes the device a weather station with one road sensor and
// these readings.
func (s *Server) SetWeather(w Station) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ten := func(f float64) int {
		if f < 0 {
			return int(f*10 - 0.5)
		}
		return int(f*10 + 0.5)
	}
	raining := 2
	if w.PrecipitationRate > 0 {
		raining = 1
	}
	for o, v := range map[string]int{
		essWind + ".4.1": ten(w.WindSpeed), essWind + ".5.1": int(w.WindDirection),
		essWind + ".6.1": ten(w.WindSpeed), essWind + ".7.1": int(w.WindDirection),
		essWind + ".8.1": ten(w.WindGust), essWind + ".9.1": int(w.WindDirection),
		essTemp + ".2.1.3.1": ten(w.Temperature), essTemp + ".4.0": ten(w.Dewpoint),
		essHumidity + ".7.1": int(w.Humidity + 0.5), essPressure + ".7.1": ten(w.Pressure),
		essVis + ".1.0": ten(w.Visibility), essPrecipRow + ".11.1": raining, essPrecipRow + ".14.1": w.Precipitation,
		essPrecipRow + ".12.1": int(w.PrecipitationRate/0.36 + 0.5),
		essStation + ".1.0":    0, essStation + ".2.0": 100,
		ess + ".2.1.1.0": 2, ess + ".2.9.1.0": 1, ess + ".2.9.3.0": 0,
		ess + ".2.4.7.0": 1, essTemp + ".1.0": 1, essPrecip + ".15.0": 1, essPrecip + ".13.0": 1, ess + ".2.16.1.0": 1,
		essPavement + ".8.1": ten(w.SurfaceTemperature), essPavement + ".13.1": ten(w.FreezePoint),
		essPavement + ".16.1": ten(w.WaterDepth), pavementNew + ".1": w.Condition,
	} {
		s.put(o, v)
	}
}

// Showing is the text the sign shows now, in MULTI, and whether its
// beacons flash.
func (s *Server) Showing() (string, bool) {
	row := fmt.Sprintf(".%d.1", memCurrent)
	multi, _ := s.Get(msgMulti + row).(string)
	return multi, s.Get(msgBeacon+row) == 1
}

// Listen starts answering on a UDP address.
func (s *Server) Listen(address string) error {
	a, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		return err
	}
	if s.conn, err = net.ListenUDP("udp", a); err != nil {
		return err
	}
	s.wg.Add(1)
	go s.serve()
	return nil
}

// Addr is the address it listens on.
func (s *Server) Addr() string { return s.conn.LocalAddr().String() }

// Close stops it.
func (s *Server) Close() {
	s.conn.Close()
	s.wg.Wait()
}

func (s *Server) serve() {
	defer s.wg.Done()
	buf := make([]byte, 65535)
	codec := &gosnmp.GoSNMP{Version: gosnmp.Version2c, MaxOids: gosnmp.MaxOids}
	for {
		n, from, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		req, err := codec.SnmpDecodePacket(slices.Clone(buf[:n]))
		if err != nil || req.Version == gosnmp.Version3 {
			continue
		}
		if res := s.answer(req); res != nil {
			if b, err := res.MarshalMsg(); err == nil {
				s.conn.WriteToUDP(b, from)
			}
		}
	}
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *Server) answer(req *gosnmp.SnmpPacket) *gosnmp.SnmpPacket {
	read := or(s.Community, "public")
	write := or(s.WriteCommunity, read)
	if req.Community != write && (req.Community != read || req.PDUType == gosnmp.SetRequest) {
		return nil // as real agents do
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	res := &gosnmp.SnmpPacket{Version: req.Version, Community: req.Community, PDUType: gosnmp.GetResponse,
		RequestID: req.RequestID}
	fail := func(i int, code gosnmp.SNMPError) *gosnmp.SnmpPacket {
		res.Error, res.ErrorIndex, res.Variables = code, uint8(i+1), req.Variables
		return res
	}
	for i, v := range req.Variables {
		oid := strings.TrimPrefix(v.Name, ".")
		switch req.PDUType {
		case gosnmp.GetNextRequest:
			next := s.next(oid)
			if next == "" {
				if req.Version == gosnmp.Version1 {
					return fail(i, gosnmp.NoSuchName)
				}
				res.Variables = append(res.Variables, gosnmp.SnmpPDU{Name: v.Name, Type: gosnmp.EndOfMibView})
				continue
			}
			oid = next
		case gosnmp.SetRequest:
			if code := s.write(oid, v.Value); code != gosnmp.NoError {
				if req.Version == gosnmp.Version1 && code == gosnmp.NotWritable {
					code = gosnmp.NoSuchName
				}
				return fail(i, code)
			}
			res.Variables = append(res.Variables, v)
			continue
		case gosnmp.GetRequest:
		default:
			return nil
		}
		x, ok := s.objects[oid]
		if !ok {
			if req.Version == gosnmp.Version1 {
				return fail(i, gosnmp.NoSuchName)
			}
			res.Variables = append(res.Variables, gosnmp.SnmpPDU{Name: v.Name, Type: gosnmp.NoSuchObject})
			continue
		}
		out := gosnmp.SnmpPDU{Name: "." + oid, Value: x, Type: gosnmp.Integer}
		if _, ok := x.([]byte); ok {
			out.Type = gosnmp.OctetString
		}
		res.Variables = append(res.Variables, out)
	}
	return res
}

func compareOIDs(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	return slices.CompareFunc(pa, pb, func(x, y string) int {
		nx, _ := strconv.Atoi(x)
		ny, _ := strconv.Atoi(y)
		return nx - ny
	})
}

func (s *Server) next(oid string) string {
	if s.order == nil {
		for o := range s.objects {
			s.order = append(s.order, o)
		}
		slices.SortFunc(s.order, compareOIDs)
	}
	i, found := slices.BinarySearchFunc(s.order, oid, compareOIDs)
	if found {
		i++
	}
	if i >= len(s.order) {
		return ""
	}
	return s.order[i]
}

// ---- the sign's behaviour ----

// expire blanks the sign when its message's time is up.
func (s *Server) expire() {
	if s.sign == nil || s.sign.until.IsZero() {
		return
	}
	left := s.sign.until.Sub(s.sign.now())
	if left <= 0 {
		s.blank(1)
		s.put(sourceMode, 14)
		return
	}
	s.put(timeLeft, int((left+time.Minute-1)/time.Minute))
}

// write carries out a set request: only a sign's messages can be written.
func (s *Server) write(oid string, v any) gosnmp.SNMPError {
	if s.sign == nil {
		return gosnmp.NotWritable
	}
	if b, ok := v.([]byte); oid == activate && ok && len(b) == 12 {
		return s.show(b)
	}
	rest, ok := strings.CutPrefix(oid, msgRow+".")
	if !ok {
		return gosnmp.NotWritable
	}
	var col, memory, n int
	if c, err := fmt.Sscanf(rest, "%d.%d.%d", &col, &memory, &n); c != 3 || err != nil ||
		memory != memChangeable || n < 1 || n > s.sign.slots {
		return gosnmp.NotWritable
	}
	row := fmt.Sprintf(".%d.%d", memory, n)
	state, _ := s.objects[msgStatus+row].(int)
	if col == 9 {
		want, _ := v.(int)
		switch {
		case want == rowModifyReq && state != rowValidating:
			s.put(msgStatus+row, rowModifying)
		case want == rowNotUsedReq:
			s.putRow(memory, n, "", "", 0, 0, 1, rowNotUsed)
		case want == rowValidateReq && state == rowModifying:
			s.validate(row)
		default:
			return gosnmp.GenErr
		}
		return gosnmp.NoError
	}
	if state != rowModifying {
		return gosnmp.GenErr
	}
	switch x := v.(type) {
	case []byte:
		if col != 3 && col != 4 {
			return gosnmp.BadValue
		}
		s.put(oid, slices.Clone(x))
	case int:
		if col < 6 || col > 8 {
			return gosnmp.BadValue
		}
		s.put(oid, x)
	default:
		return gosnmp.BadValue
	}
	return gosnmp.NoError
}

// The simulated sign has three lines of 18 characters.
const signLines, signColumns = 3, 18

func (s *Server) validate(row string) {
	multi, _ := s.objects[msgMulti+row].([]byte)
	problem, at := 2, 0
	for i := 0; i < len(multi); i++ {
		if multi[i] != '[' {
			continue
		}
		end := strings.IndexByte(string(multi[i:]), ']')
		if i+1 < len(multi) && multi[i+1] == '[' {
			i++
			continue
		}
		known := false
		if end > 0 {
			tag := strings.TrimPrefix(strings.ToLower(string(multi[i+1:i+end])), "/")
			for _, t := range []string{"nl", "np", "jl", "jp", "fl", "fo", "pt", "cf", "pb", "sc"} {
				known = known || strings.HasPrefix(tag, t)
			}
			i += end
		}
		if !known {
			problem, at = 3, max(i-max(end, 0), 0)
			break
		}
	}
	if problem == 2 {
		for _, page := range strings.Split(PlainText(string(multi)), "\n\n") {
			lines := strings.Split(page, "\n")
			for _, l := range lines {
				if len(l) > signColumns || len(lines) > signLines {
					problem = 5
				}
			}
		}
	}
	s.put(multiError, problem)
	s.put(multiErrorPos, at)
	if problem != 2 {
		s.put(validateError, 5)
		s.put(msgStatus+row, rowError)
		return
	}
	beacon, _ := s.objects[msgBeacon+row].(int)
	pixel, _ := s.objects[msgPixel+row].(int)
	s.put(validateError, 2)
	s.put(msgStatus+row, rowValid)
	s.put(msgCRC+row, int(messageCRC(multi, byte(beacon), byte(pixel))))
}

// show carries out a MessageActivationCode.
func (s *Server) show(code []byte) gosnmp.SNMPError {
	minutes, priority := int(binary.BigEndian.Uint16(code)), int(code[2])
	memory, n := int(code[3]), int(binary.BigEndian.Uint16(code[4:]))
	crc := int(binary.BigEndian.Uint16(code[6:]))
	refuse := func(why int) gosnmp.SNMPError {
		s.put(activateError, why)
		return gosnmp.GenErr
	}
	row := fmt.Sprintf(".%d.%d", memory, n)
	state, exists := s.objects[msgStatus+row].(int)
	current, _ := s.objects[fmt.Sprintf("%s.%d.1", msgPriority, memCurrent)].(int)
	switch {
	case s.objects[controlMode] == 2:
		return refuse(9)
	case memory != memChangeable && memory != memBlank:
		return refuse(5)
	case memory == memChangeable && !exists, memory == memBlank && (n < 1 || n > 255):
		return refuse(6)
	case memory == memChangeable && state != rowValid:
		return refuse(4)
	case memory == memChangeable && s.objects[msgCRC+row] != crc, memory == memBlank && crc != 0:
		return refuse(7)
	case priority < current:
		return refuse(3)
	}
	s.put(activateError, 2)
	s.put(sourceMode, 8)
	if memory == memBlank {
		s.blank(n)
	} else {
		get := func(col string) int { n, _ := s.objects[col+row].(int); return n }
		text, _ := s.objects[msgMulti+row].([]byte)
		who, _ := s.objects[msgOwner+row].([]byte)
		s.putRow(memCurrent, 1, string(text), string(who), get(msgBeacon), get(msgPixel), get(msgPriority), rowValid)
		s.put(tableSource, slices.Clone(code[3:8]))
	}
	s.put(timeLeft, minutes)
	s.sign.until = time.Time{}
	if minutes != forever {
		s.sign.until = s.sign.now().Add(time.Duration(minutes) * time.Minute)
	}
	return gosnmp.NoError
}
