// Package dmssim is a simulated dynamic message sign that speaks NTCIP 1203
// over SNMP, version 1 (1997) or version 2 (02.35): its message table, MULTI
// markup, fonts, graphics, timeouts, schedule and faults, and a web page
// that shows its face. A version 1 sign has nothing of version 2.
//
// It shares no code with package ntcip, the client that reads signs, on
// purpose: a misreading of the standard in one shows up as a disagreement
// with the other.
package dmssim

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"sync"
	"time"
)

// Message memory types. Version 2 added the blank one.
const (
	memPermanent  = 2
	memChangeable = 3
	memVolatile   = 4
	memCurrent    = 5
	memSchedule   = 6
	memBlank      = 7
)

// dmsMessageStatus.
const (
	statusNotUsed     = 1
	statusModifying   = 2
	statusValidating  = 3
	statusValid       = 4
	statusError       = 5
	statusModifyReq   = 6
	statusValidateReq = 7
	statusNotUsedReq  = 8
)

// dmsControlMode.
const (
	modeLocal    = 2
	modeCentral  = 4
	modeOverride = 5
)

// dmsMsgSourceMode.
const (
	sourceLocal         = 2
	sourceCentral       = 8
	sourceSchedule      = 9
	sourcePowerRecovery = 10
	sourceReset         = 11
	sourceCommLoss      = 12
	sourcePowerLoss     = 13
	sourceEndDuration   = 14
)

// dmsActivateMsgError.
const (
	actNone        = 2
	actPriority    = 3
	actStatus      = 4
	actMemoryType  = 5
	actNumber      = 6
	actCRC         = 7
	actSyntax      = 8
	actLocalMode   = 9
	infinite       = 65535
	internalWeight = 255 // the priority messages the sign shows by itself come with
)

// Config is what kind of sign it is. The zero value of a field gives its
// default.
type Config struct {
	Name    string // default "sign-1"
	Version int    // of NTCIP 1203: 1 (the default) or 2
	// Kind is full (a full matrix, the default), line (three lines of
	// freely spaced characters) or char (three lines of 18 modules of 5 by
	// 7 pixels).
	Kind string
	// Width and Height in pixels, for a full matrix. Default 125 by 27.
	Width, Height int
	// Colors is amber (the default), ten (the numbered ones) or, in version
	// 2 only, shades (256 of amber) or full (red, green and blue).
	Colors     string
	Changeable int // messages it can store; default 50
	Volatile   int // default 10
	Memory     int // bytes for each of the two; default 32768
	NoBeacons  bool

	Community      string // default public
	WriteCommunity string // default Community
	V2c            bool   // also answer SNMP version 2c
	MaxPacket      int    // largest answer in bytes; default 1472

	ValidateTime time.Duration // how long checking a message takes; default 300ms
	BootTime     time.Duration // default 3s
	TestTime     time.Duration // pixel, lamp and fan tests; default 3s
	Zone         *time.Location
}

func (c *Config) fill() error {
	def := func(p *int, v int) {
		if *p == 0 {
			*p = v
		}
	}
	str := func(p *string, v string) {
		if *p == "" {
			*p = v
		}
	}
	dur := func(p *time.Duration, v time.Duration) {
		if *p == 0 {
			*p = v
		}
	}
	str(&c.Name, "sign-1")
	str(&c.Kind, "full")
	str(&c.Colors, "amber")
	def(&c.Version, 1)
	if c.Version != 1 && c.Version != 2 {
		return fmt.Errorf("the version must be 1 or 2")
	}
	if n := schemes[c.Colors]; n == 0 || c.Version == 1 && n != schemeAmber && n != schemeTen {
		return fmt.Errorf("the colors must be amber or ten, or in version 2 also shades or full, not %q", c.Colors)
	}
	switch c.Kind {
	case "full":
		def(&c.Width, 125)
		def(&c.Height, 27)
	case "line", "char":
		if c.Width != 0 || c.Height != 0 {
			return fmt.Errorf("the size can only be set for a full matrix")
		}
		c.Width, c.Height = 125, 21
		if c.Kind == "char" {
			c.Width = 90
		}
	default:
		return fmt.Errorf("the kind of sign must be full, line or char, not %q", c.Kind)
	}
	if c.Width < 16 || c.Width > 500 || c.Height < 7 || c.Height > 200 {
		return fmt.Errorf("a sign must be 16 to 500 pixels wide and 7 to 200 high")
	}
	def(&c.Changeable, 50)
	def(&c.Volatile, 10)
	def(&c.Memory, 32768)
	def(&c.MaxPacket, 1472)
	if c.Changeable < 1 || c.Changeable > 1000 || c.Volatile < 1 || c.Volatile > 1000 {
		return fmt.Errorf("a sign can store 1 to 1000 messages of each kind")
	}
	if c.MaxPacket < 484 || c.MaxPacket > 65000 {
		return fmt.Errorf("the largest packet must be 484 to 65000 bytes")
	}
	str(&c.Community, "public")
	str(&c.WriteCommunity, c.Community)
	dur(&c.ValidateTime, 300*time.Millisecond)
	dur(&c.BootTime, 3*time.Second)
	dur(&c.TestTime, 3*time.Second)
	if c.Zone == nil {
		c.Zone = time.Local
	}
	return nil
}

// row is a row of the message table.
type row struct {
	multi         []byte
	owner         string
	beacon, pixel int
	priority      int
	status        int
	crc           int
	validated     time.Time // when checking it is over
}

func (r *row) size() int {
	if r.status == statusNotUsed {
		return 0
	}
	return len(r.multi) + len(r.owner)
}

func (r *row) checksum() int {
	b := append([]byte{}, r.multi...)
	return int(crc16(append(b, byte(r.beacon), byte(r.pixel))))
}

type powerState struct {
	off      bool
	since    time.Time
	upAt     time.Time // when it answers again after a start
	reset    bool      // the start was a reset, not a power loss
	outage   time.Duration
	shutdown time.Time // a reset that begins once its request is answered
}

type pixelFault struct{ x, y, status int }

// port is an auxiliary port; one that is read is an input.
type port struct {
	kind, bits, value int
	description       string
	read              func(s *Sign) int
}

// fuelLevel is how full the tank of the standby generator is, in percent.
const fuelLevel = 80

type pixelRow struct {
	kind int
	pixelFault
}

// Sign is a simulated message sign.
type Sign struct {
	cfg Config

	mu     sync.Mutex
	now    func() time.Time
	skip   time.Duration // time skipped by hand
	fonts  []*font
	defs   defaults
	atShow defaults // defs when the message showing came up
	marks  markup
	things surroundings

	permanent, changeable, volatile []row
	blank                           []row // version 2 has 255 of them
	current, scheduled              row
	schedulePriority                int // instead of the scheduled message's own; 0 for none
	graphics                        []*graphic

	// The message showing.
	showing      *message
	shownAt      time.Time
	source       [5]byte // dmsMsgTableSource
	sourceMode   int
	requester    [4]byte
	lastCode     [12]byte  // dmsActivateMessage
	triedCode    [12]byte  // the last one tried: dmsActivateErrorMsgCode
	until        time.Time // zero for no end
	followsTable bool      // shows the scheduled message

	mode        int // dmsControlMode
	localSwitch bool

	validateError, activateError, syntax, syntaxPos int
	otherError                                      string

	shortRecovery, longRecovery, resetMessage, commLossMessage, powerLossMessage, endMessage [5]byte
	shortPowerLoss, commLossTime                                                             int
	pixelDuration, pixelFrequency, pixelTime                                                 int

	power    powerState
	lastTalk time.Time // the last request
	commLost bool

	light lighting
	plan  timetable

	faults        faults
	ports         []port
	failedPixels  []pixelFault
	pixelRows     []pixelRow
	pixelTestEnd  time.Time
	lampTestEnd   time.Time
	fanTestEnd    time.Time
	climateEnd    [fans]time.Time // tests of version 2
	humidity      int             // percent, in the housing
	fanBits       byte
	speedLimit    int
	lowFuel       int
	watchdog      int
	started       time.Time
	contact, site string

	silent bool // communications cut
	drop   int  // percent of requests lost
	delay  time.Duration

	fixed []*object // the objects that are always there
	tree  []*object
	stale bool // the tree must be built again
	log   []Exchange
	seq   int
}

// faults are what a person has broken on the simulated sign.
type faults struct {
	door, power, attached, photocell, controller bool
	fans                                         byte // a bit per fan
	cabinetTemp                                  int
}

// New makes a sign, switched on and dark.
func New(cfg Config) (*Sign, error) {
	if err := cfg.fill(); err != nil {
		return nil, err
	}
	s := &Sign{cfg: cfg, now: time.Now, mode: modeCentral, stale: true,
		validateError: 2, activateError: actNone, syntax: synNone,
		defs:   defaults{foreground: 9, flashOn: 5, flashOff: 5, font: 1, line: 3, page: 3, pageOn: 30, pageOff: 0},
		things: surroundings{temperature: 4}, humidity: 45,
		changeable: make([]row, cfg.Changeable), volatile: make([]row, cfg.Volatile),
		speedLimit: 100, site: "simulator",
		faults: faults{cabinetTemp: 21},
		ports: []port{
			{kind: 3, bits: 1, description: "Cabinet door", read: func(s *Sign) int {
				if s.faults.door {
					return 1
				}
				return 0
			}},
			{kind: 3, bits: 1, description: "Cabinet light"},
			{kind: 2, bits: 8, description: "Cabinet temperature, C", read: func(s *Sign) int { return max(s.faults.cabinetTemp, 0) }},
		},
	}
	switch cfg.Kind {
	case "char":
		s.fonts = []*font{builtinFont(1, "5x7", true, false, 1)}
	case "line":
		s.fonts = []*font{builtinFont(1, "Standard 7", false, false, 1), builtinFont(2, "Bold 7", false, true, 1), {number: 3}}
		for _, f := range s.fonts {
			f.lineSpacing = 0
		}
	default:
		s.fonts = []*font{builtinFont(1, "Standard 7", false, false, 1), builtinFont(2, "Bold 7", false, true, 1),
			builtinFont(3, "Large 14", false, false, 2), {number: 4}}
	}
	s.marks = markup{width: cfg.Width, height: cfg.Height, maxPages: 6, version: cfg.Version, scheme: schemes[cfg.Colors]}
	if cfg.Kind != "full" {
		s.marks.charHeight = 7
	}
	if cfg.Kind == "char" {
		s.marks.charWidth = 5
	}
	for i := range s.changeable {
		s.changeable[i] = emptyRow()
	}
	for i := range s.volatile {
		s.volatile[i] = emptyRow()
	}
	texts := []string{"", "[jl3][jp3]SIGN TEST"}
	if cfg.Version > 1 {
		s.initVersion2()
		texts = texts[1:]
	}
	for _, text := range texts {
		r := row{multi: []byte(text), owner: "factory", priority: 1, status: statusValid}
		r.crc = r.checksum()
		s.permanent = append(s.permanent, r)
	}
	// Version 1 has no blank message type, so the sign's own blank message
	// is the first permanent one.
	blank := s.blankCode()
	for _, c := range []*[5]byte{&s.shortRecovery, &s.longRecovery, &s.resetMessage, &s.commLossMessage, &s.powerLossMessage, &s.endMessage} {
		*c = blank
	}
	s.started = s.clock()
	s.lastTalk = s.started
	s.light.init()
	s.plan.init(s.started.In(cfg.Zone))
	s.updateSchedule()
	s.show(blank, infinite, internalWeight, netip.Addr{}, sourceReset)
	return s, nil
}

func emptyRow() row { return row{status: statusNotUsed, priority: 1} }

func (s *Sign) clock() time.Time { return s.now().Add(s.skip) }

func messageCode(memory, number, crc int) [5]byte {
	return [5]byte{byte(memory), byte(number >> 8), byte(number), byte(crc >> 8), byte(crc)}
}

func (s *Sign) blankCode() [5]byte {
	if s.cfg.Version > 1 {
		return messageCode(memBlank, 1, 0)
	}
	return messageCode(memPermanent, 1, s.permanent[0].crc)
}

func (s *Sign) blankRow() row {
	if s.cfg.Version > 1 {
		return s.blank[0]
	}
	return s.permanent[0]
}

// rows is the part of the message table with a memory type.
func (s *Sign) rows(memory int) []row {
	switch memory {
	case memPermanent:
		return s.permanent
	case memChangeable:
		return s.changeable
	case memVolatile:
		return s.volatile
	case memBlank:
		return s.blank
	}
	return nil
}

func (s *Sign) find(memory, number int) *row {
	switch {
	case memory == memCurrent && number == 1:
		return &s.current
	case memory == memSchedule && number == 1:
		return &s.scheduled
	}
	if t := s.rows(memory); number >= 1 && number <= len(t) {
		return &t[number-1]
	}
	return nil
}

func (s *Sign) freeMemory(memory int) int {
	n := s.cfg.Memory
	for _, r := range s.rows(memory) {
		n -= r.size()
	}
	return n
}

func (s *Sign) markup() *markup {
	s.marks.fonts, s.marks.graphics, s.marks.defaults = s.fonts, s.graphics, s.defs
	s.marks.around = s.things
	s.marks.around.now = s.plan.local(s.clock())
	return &s.marks
}

func (s *Sign) setSyntax(e *syntaxError) {
	s.syntax, s.syntaxPos, s.otherError = synNone, 0, ""
	if e != nil {
		s.syntax, s.syntaxPos = e.code, e.pos
	}
}

// validate finishes checking a message.
func (s *Sign) validate(r *row) {
	s.validateError = 2
	r.status = statusError
	r.crc = r.checksum()
	if r.beacon == 1 && s.cfg.NoBeacons {
		s.validateError = 3
		return
	}
	_, err := s.markup().parse(r.multi)
	s.setSyntax(err)
	if err != nil {
		s.validateError = 5
		return
	}
	r.status = statusValid
}

// refusal says why a message can't be shown, or actNone. Remote is for a
// request over the network.
func (s *Sign) refusal(code [5]byte, priority int, remote bool) (int, *message, *syntaxError) {
	memory, number := int(code[0]), int(binary.BigEndian.Uint16(code[1:]))
	if memory < memPermanent || memory > memSchedule && s.rows(memory) == nil || memory == memCurrent {
		return actMemoryType, nil, nil
	}
	r := s.find(memory, number)
	switch {
	case r == nil:
		return actNumber, nil, nil
	case r.status != statusValid:
		return actStatus, nil, nil
	case r.crc != int(binary.BigEndian.Uint16(code[3:])):
		return actCRC, nil, nil
	case remote && s.mode == modeLocal:
		return actLocalMode, nil, nil
	case priority < s.current.priority:
		return actPriority, nil, nil
	}
	// Fonts and defaults may have changed since it was checked.
	m, err := s.markup().parse(r.multi)
	if err != nil {
		return actSyntax, nil, err
	}
	return actNone, m, nil
}

// show puts a message on the sign and returns a dmsActivateMsgError.
func (s *Sign) show(code [5]byte, minutes, priority int, from netip.Addr, mode int) int {
	address := [4]byte{127, 0, 0, 1}
	if from.IsValid() {
		address = from.As4()
	}
	s.triedCode = activationCode(minutes, priority, code, address)
	why, m, bad := s.refusal(code, priority, false)
	s.activateError = why
	if why == actNone || why == actSyntax {
		s.setSyntax(bad)
	}
	if why != actNone {
		return why
	}
	memory, number := int(code[0]), int(binary.BigEndian.Uint16(code[1:]))
	r := *s.find(memory, number)
	s.source = code
	s.followsTable = memory == memSchedule
	if s.followsTable {
		s.source = s.plan.source
		mode = sourceSchedule
	}
	s.display(r, m, mode)
	if s.requester = [4]byte{}; from.IsValid() {
		s.requester = address
	}
	s.setMinutes(minutes)
	s.lastCode = s.triedCode
	return actNone
}

func activationCode(minutes, priority int, code [5]byte, from [4]byte) (c [12]byte) {
	binary.BigEndian.PutUint16(c[:], uint16(minutes))
	c[2] = byte(priority)
	copy(c[3:], code[:])
	copy(c[8:], from[:])
	return c
}

func (s *Sign) display(r row, m *message, mode int) {
	s.current, s.showing, s.shownAt, s.sourceMode = r, m, s.clock(), mode
	s.atShow = s.defs
	s.stale = true // the table of fields
}

func (s *Sign) setMinutes(n int) {
	s.until = time.Time{}
	if n != infinite {
		s.until = s.clock().Add(time.Duration(n) * time.Minute)
	}
}

// minutesLeft is dmsMessageTimeRemaining.
func (s *Sign) minutesLeft() int {
	if s.until.IsZero() {
		return infinite
	}
	left := s.until.Sub(s.clock())
	return max(int((left+time.Minute-1)/time.Minute), 0)
}

// showOwn shows a message the sign is set up to show by itself, such as at
// the end of another. The code 5, 1, 0 stands for the message that was
// showing.
func (s *Sign) showOwn(code [5]byte, mode int) {
	if code[0] == memCurrent {
		s.sourceMode = mode
		s.shownAt = s.clock()
		return
	}
	if s.show(code, infinite, internalWeight, netip.Addr{}, mode) == actNone {
		return
	}
	// Leave the reason in dmsActivateMsgError, and go dark.
	why, syntax, pos, tried := s.activateError, s.syntax, s.syntaxPos, s.triedCode
	s.show(s.blankCode(), infinite, internalWeight, netip.Addr{}, mode)
	s.activateError, s.syntax, s.syntaxPos, s.triedCode = why, syntax, pos, tried
}

// online reports whether the controller runs.
func (s *Sign) online() bool { return !s.power.off && s.power.upAt.IsZero() }

// advance does what has come due since the last call.
func (s *Sign) advance() {
	now := s.clock()
	p := &s.power
	if p.off {
		return
	}
	if !p.shutdown.IsZero() && !now.Before(p.shutdown) {
		p.shutdown, p.upAt, p.reset = time.Time{}, now.Add(s.cfg.BootTime), true
	}
	if !p.upAt.IsZero() {
		if now.Before(p.upAt) {
			return
		}
		s.boot()
	}
	for _, memory := range []int{memChangeable, memVolatile} {
		t := s.rows(memory)
		for i := range t {
			if t[i].status == statusValidating && !now.Before(t[i].validated) {
				s.validate(&t[i])
			}
		}
	}
	if !s.pixelTestEnd.IsZero() && !now.Before(s.pixelTestEnd) {
		s.pixelTestEnd = time.Time{}
		for _, f := range s.failedPixels {
			s.pixelRows = append(s.pixelRows, pixelRow{kind: 2, pixelFault: f})
		}
		s.stale = true
	}
	if !s.lampTestEnd.IsZero() && !now.Before(s.lampTestEnd) {
		s.lampTestEnd = time.Time{}
	}
	if !s.fanTestEnd.IsZero() && !now.Before(s.fanTestEnd) {
		s.fanTestEnd, s.fanBits = time.Time{}, s.faults.fans
	}
	for i := range s.climateEnd {
		if end := &s.climateEnd[i]; !end.IsZero() && !now.Before(*end) {
			*end = time.Time{}
			s.fanBits = s.fanBits&^(1<<i) | s.faults.fans&(1<<i)
		}
	}
	s.light.update(s.faults.photocell)
	s.updateSchedule()
	if s.commLossTime > 0 && s.mode != modeLocal && !s.commLost && now.Sub(s.lastTalk) > time.Duration(s.commLossTime)*time.Minute {
		s.commLost = true
		s.showOwn(s.commLossMessage, sourceCommLoss)
	}
	if !s.until.IsZero() && !now.Before(s.until) {
		s.until = time.Time{}
		s.showOwn(s.endMessage, sourceEndDuration)
	}
}

// boot starts the controller after a reset or a loss of power.
func (s *Sign) boot() {
	p := &s.power
	p.upAt = time.Time{}
	now := s.clock()
	s.lastTalk, s.commLost, s.started = now, false, now
	for i := range s.changeable {
		if r := &s.changeable[i]; r.status == statusValidating {
			r.status = statusModifying
		}
	}
	code, mode := s.resetMessage, sourceReset
	if !p.reset {
		for i := range s.volatile {
			s.volatile[i] = emptyRow()
		}
		code, mode = s.longRecovery, sourcePowerRecovery
		if p.outage < time.Duration(s.shortPowerLoss)*time.Second {
			code = s.shortRecovery
		}
	}
	p.reset = false
	s.pixelTestEnd, s.lampTestEnd, s.fanTestEnd, s.climateEnd = time.Time{}, time.Time{}, time.Time{}, [fans]time.Time{}
	if code[0] != memCurrent {
		s.until = time.Time{}
	}
	s.showOwn(code, mode)
}

func (s *Sign) setPower(on bool) {
	p := &s.power
	if on == !p.off {
		return
	}
	now := s.clock()
	if !on {
		*p = powerState{off: true, since: now}
		return
	}
	*p = powerState{outage: now.Sub(p.since), upAt: now.Add(s.cfg.BootTime)}
}

// updateSchedule finds the message the timetable calls for now.
func (s *Sign) updateSchedule() {
	code := s.plan.pick(s.clock())
	r := s.blankRow()
	source := s.blankCode()
	if code[0] != 0 {
		if x := s.find(int(code[0]), int(binary.BigEndian.Uint16(code[1:]))); x != nil && x.status == statusValid && code[0] != memSchedule && code[0] != memCurrent {
			crc := int(binary.BigEndian.Uint16(code[3:]))
			if crc == 0 || crc == x.crc {
				r = *x
				source = messageCode(int(code[0]), int(binary.BigEndian.Uint16(code[1:])), x.crc)
			}
		}
	}
	if s.schedulePriority > 0 {
		r.priority = s.schedulePriority
	}
	same := source == s.plan.source
	s.plan.source, s.scheduled = source, r
	if s.followsTable && !same {
		m, err := s.markup().parse(r.multi)
		if err != nil {
			s.activateError = actSyntax
			s.setSyntax(err)
			m, _ = s.markup().parse(nil)
			r, s.plan.source = s.blankRow(), s.blankCode()
		}
		s.source = s.plan.source
		s.display(r, m, sourceSchedule)
	}
}

// Bits of shortErrorStatus. Version 2 added the last two.
const (
	errPower       = 1 << 2
	errAttached    = 1 << 3
	errPixel       = 1 << 5
	errPhotocell   = 1 << 6
	errMessage     = 1 << 7
	errController  = 1 << 8
	errTemperature = 1 << 9
	errFan         = 1 << 10
	errCritical    = 1 << 11
	errDoor        = 1 << 13
)

func (s *Sign) shortError() int {
	n := 0
	for _, e := range []struct {
		on  bool
		bit int
	}{
		{s.faults.power || fuelLevel < s.lowFuel, errPower}, {s.faults.attached || s.things.speedSensor == 2, errAttached},
		{len(s.pixelRows) > 0, errPixel}, {s.faults.photocell, errPhotocell},
		{s.activateError != actNone, errMessage}, {s.faults.controller, errController},
		{s.faults.cabinetTemp > warmCabinet || s.cfg.Version > 1 && s.beyond(coldCabinet, warmCabinet) != 0, errTemperature}, {s.fanBits != 0, errFan},
		{s.critical(), errCritical}, {s.cfg.Version > 1 && s.faults.door, errDoor},
	} {
		if e.on {
			n |= e.bit
		}
	}
	return n
}

// picture is what the face of the sign looks like: a color per pixel.
func (s *Sign) picture() []rgb {
	if !s.online() || s.critical() {
		return make([]rgb, s.cfg.Width*s.cfg.Height)
	}
	m := s.markup()
	now := s.clock()
	pix := m.draw(s.showing, now.Sub(s.shownAt))
	if !s.pixelTestEnd.IsZero() {
		for i := range pix {
			pix[i] = m.byDefault(s.defs.foreground)
		}
	}
	for _, f := range s.failedPixels {
		i := (f.y-1)*s.cfg.Width + f.x - 1
		if pix[i] = 0; f.status&1 != 0 {
			pix[i] = amber
		}
	}
	return pix
}
