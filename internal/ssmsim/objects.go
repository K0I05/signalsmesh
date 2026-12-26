package ssmsim

import (
	"fmt"
	"net"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/K0I05/signalsmesh/internal/snmpsim"
)

// What writing an object does.
const (
	setup   = iota // changes the configuration
	control        // is a word from the central system
	manual
)

var enumerations = map[string][]string{
	"intersectionCommStatus":        {"", "other", "notResponding", "responding", "noAttempt"},
	"intersectionUnitControlStatus": {"", "other", "systemControl", "systemStandby", "backupMode", "manual", "timebase", "interconnect", "interconnectBackup"},
	"manualOperationEnable":         {"", "notEnabled", "enabled"},
	"manualSpecFunctEnable":         {"", "notEnabled", "enabled"},
	"centralOperationEnable":        {"", "notEnabled", "enabled"},
	"centralSpecFunctEnable":        {"", "notEnabled", "enabled"},
	"timebaseOperationEnable":       {"", "notEnabled", "enabled", "enabledWithOverride"},
	"timebaseSpecFunctEnable":       {"", "notEnabled", "enabled", "enabledWithOverride"},
	"outputPatternInEffectMode":     modes,
	"outputSpecFunctInEffectMode":   modes,
	"ssmSystemSyncControlEnable":    {"", "notEnabled", "enabled"},
}

var modes = []string{"", "other", "timebaseRevert", "algorithm", "timebase", "central", "manual", "failed"}

type object = snmpsim.Object[*Master]

type builder struct{ objects []*object }

func (b *builder) add(name, oid string, kind gosnmp.Asn1BER, get func(*Master) any) *object {
	o := &object{Name: name, OID: snmpsim.ParseOID(devicesOID + oid), Kind: kind, Get: get}
	b.objects = append(b.objects, o)
	return o
}

func (b *builder) number(name, oid string, get func(*Master) int) *object {
	return b.add(name, oid, gosnmp.Integer, func(m *Master) any { return get(m) })
}

func (b *builder) constant(name, oid string, v int) {
	b.number(name, oid, func(*Master) int { return v })
}

// writable lets an object be written if ok approves of the value.
func writable(o *object, tag int, ok func(int) bool, set func(*Master, int)) {
	o.Tag = tag
	o.Check = func(_ *Master, v any) gosnmp.SNMPError {
		if !ok(v.(int)) {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
	o.Set = func(m *Master, v any) { set(m, v.(int)) }
}

func within(low, high int) func(int) bool { return func(v int) bool { return v >= low && v <= high } }

func (b *builder) text(name, oid string, at func(*Master) *[]byte) {
	o := b.add(name, oid, gosnmp.OctetString, func(m *Master) any { return append([]byte{}, *at(m)...) })
	o.Check = func(_ *Master, v any) gosnmp.SNMPError {
		if len(v.([]byte)) > 64 {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
	o.Set = func(m *Master, v any) { *at(m) = v.([]byte) }
}

func (b *builder) address(name, oid string, at func(*Master) *string) {
	o := b.add(name, oid, gosnmp.IPAddress, func(m *Master) any { return *at(m) })
	o.Check = func(_ *Master, v any) gosnmp.SNMPError {
		if net.ParseIP(v.(string)).To4() == nil {
			return gosnmp.BadValue
		}
		return gosnmp.NoError
	}
	o.Set = func(m *Master, v any) { *at(m) = v.(string) }
}

func (b *builder) toggle(name, oid string, tag int, at func(*Master) *bool) {
	writable(b.number(name, oid, func(m *Master) int {
		if *at(m) {
			return 2
		}
		return 1
	}), tag, within(1, 2), func(m *Master, v int) { *at(m) = v == 2 })
}

func (b *builder) field(name, oid string, tag int, ok func(int) bool, at func(*Master) *int) {
	writable(b.number(name, oid, func(m *Master) int { return *at(m) }), tag, ok, func(m *Master, v int) { *at(m) = v })
}

// tree builds the objects of a master with room for some intersections.
func tree(intersections int) *snmpsim.Tree[*Master] {
	b := &builder{}
	b.number("globalSetIDParameter.0", "6.1.1.0", func(m *Master) int { return m.setID })
	b.add("globalTime.0", "6.3.1.0", gosnmp.Counter32, func(m *Master) any { return uint32(m.now().Unix()) })

	b.constant("maxSections.0", "10.1.1.0", maxSections)
	b.constant("maxIntersections.0", "10.2.1.0", intersections)
	for n := 1; n <= maxSections; n++ {
		b.section(n)
	}
	for n := 1; n <= intersections; n++ {
		b.intersection(n)
	}

	writable(b.number("systemReSyncControl.0", "10.11.1.0", func(m *Master) int { return m.reSync }), setup,
		func(v int) bool { return v >= 0 && v < 1440 || v == syncAtActionStart }, func(m *Master, v int) { m.reSync = v })
	b.constant("maxSsmPatterns.0", "10.11.2.0", maxPatterns)

	b.constant("maxTimebaseSsmActions.0", "10.12.1.0", maxActions)
	b.constant("maxTimebaseSsmActionTasks.0", "10.12.2.0", maxSections)
	for a := 1; a <= maxActions; a++ {
		for t := 1; t <= maxSections; t++ {
			at := func(m *Master) *task { return &m.actions[a][t] }
			col := func(name string, n int) (string, string) {
				return fmt.Sprintf("%s.%d.%d", name, a, t), fmt.Sprintf("10.12.3.1.%d.%d.%d", n, a, t)
			}
			name, oid := col("timebaseSsmActionNumber", 1)
			b.constant(name, oid, a)
			name, oid = col("timebaseSsmActionTaskNum", 2)
			b.constant(name, oid, t)
			name, oid = col("timebaseSsmActionTaskSection", 3)
			b.field(name, oid, setup, within(0, 1<<maxSections-1), func(m *Master) *int { return &at(m).sections })
			name, oid = col("timebaseSsmActionPatternEnable", 4)
			b.field(name, oid, setup, within(1, 3), func(m *Master) *int { return &at(m).on[0] })
			name, oid = col("timebaseSsmActionPattern", 5)
			b.field(name, oid, setup, validPattern, func(m *Master) *int { return &at(m).value[0] })
			name, oid = col("timebaseSsmActionSpecFuncEnable", 6)
			b.field(name, oid, setup, within(1, 3), func(m *Master) *int { return &at(m).on[1] })
			name, oid = col("timebaseSsmActionSpecFunc", 7)
			b.field(name, oid, setup, within(0, 255), func(m *Master) *int { return &at(m).value[1] })
		}
	}
	b.constant("algorithmSupport.0", "10.24.1.0", 0)
	b.field("ssmUnitBackupTime.0", "10.24.2.0", setup, within(0, 65535), func(m *Master) *int { return &m.backupTime })
	return snmpsim.NewTree(b.objects)
}

func (b *builder) section(n int) {
	at := func(m *Master) *section { return &m.sections[n] }
	row := func(name string) string { return fmt.Sprintf("%s.%d", name, n) }
	b.constant(row("sectionNumber"), fmt.Sprintf("10.1.2.1.1.%d", n), n)
	b.address(row("sectionAddress"), fmt.Sprintf("10.1.2.1.2.%d", n), func(m *Master) *string { return &at(m).address })
	b.text(row("sectionDescription"), fmt.Sprintf("10.1.2.1.3.%d", n), func(m *Master) *[]byte { return &at(m).description })

	oid := func(column int) string { return fmt.Sprintf("10.10.1.1.%d.%d", column, n) }
	for i, name := range []string{"Operation", "SpecFunct"} {
		value := validPattern
		if i == 1 {
			value = within(0, 255)
		}
		b.toggle(row("manual"+name+"Enable"), oid(1+2*i), manual, func(m *Master) *bool { return &at(m).manualOn[i] })
		b.field(row("manual"+name), oid(2+2*i), manual, value, func(m *Master) *int { return &at(m).manual[i] })
		b.toggle(row("central"+name+"Enable"), oid(5+2*i), control, func(m *Master) *bool { return &at(m).centralOn[i] })
		b.field(row("central"+name), oid(6+2*i), control, value, func(m *Master) *int { return &at(m).central[i] })
		b.number(row("timebase"+name+"Enable"), oid(9+2*i), func(m *Master) int { return at(m).timebaseOn[i] })
		b.number(row("timebase"+name), oid(10+2*i), func(m *Master) int { return at(m).timebase[i] })
		b.constant(row("algorithm"+name), oid(13+i), 0)
		out := []string{"outputPatternInEffect", "outputSpecFunctInEffect"}[i]
		b.number(row(out), oid(15+i), func(m *Master) int { return at(m).output[i] })
		b.number(row(out+"Mode"), oid(17+i), func(m *Master) int { return at(m).mode[i] })
	}
	b.toggle(row("ssmSystemSyncControlEnable"), oid(19), setup, func(m *Master) *bool { return &at(m).syncOn })
	b.number(row("ssmSystemSyncControl"), oid(20), func(m *Master) int { return m.position(n) })
	b.field(row("minIntersectionsActive"), oid(21), setup, within(1, 255), func(m *Master) *int { return &at(m).minActive })
	b.field(row("intersectionFailTime"), oid(22), setup, within(0, 65535), func(m *Master) *int { return &at(m).failTime })
	b.number(row("numIntersectionsFailed"), oid(23), func(m *Master) int { return m.failed(n) })

	for p := 1; p <= maxPatterns; p++ {
		b.constant(fmt.Sprintf("patternNumber.%d.%d", n, p), fmt.Sprintf("10.11.3.1.1.%d.%d", n, p), p)
		b.field(fmt.Sprintf("cycleLength.%d.%d", n, p), fmt.Sprintf("10.11.3.1.2.%d.%d", n, p), setup,
			func(v int) bool { return v == 0 || v >= 30 && v <= 255 }, func(m *Master) *int { return &m.cycles[n][p] })
	}
}

func (b *builder) intersection(n int) {
	at := func(m *Master) *intersection { return m.intersections[n] }
	row := func(name string) string { return fmt.Sprintf("%s.%d", name, n) }
	b.constant(row("intersectionNumber"), fmt.Sprintf("10.2.2.1.1.%d", n), n)
	b.address(row("intersectionAddress"), fmt.Sprintf("10.2.2.1.2.%d", n), func(m *Master) *string { return &at(m).address })
	b.field(row("intersectionSection"), fmt.Sprintf("10.2.2.1.3.%d", n), setup, within(0, maxSections), func(m *Master) *int { return &at(m).section })
	b.text(row("intersectionDescription"), fmt.Sprintf("10.2.2.1.4.%d", n), func(m *Master) *[]byte { return &at(m).description })
	for i, k := range statusColumns {
		b.number(row(k.name), fmt.Sprintf("10.9.1.1.%d.%d", k.column, n), func(m *Master) int { return at(m).status[i] })
	}
	// The simulated controllers have no event log or dynamic objects, and
	// their special functions aren't asked for.
	for column, name := range map[int]string{6: "intersectionCurrentEventLogSize", 8: "intersectionSFOutputStatus", 10: "intersectionDynamicObjectConfigID"} {
		b.constant(row(name), fmt.Sprintf("10.9.1.1.%d.%d", column, n), 0)
	}
	b.number(row("intersectionCommStatus"), fmt.Sprintf("10.9.1.1.11.%d", n), func(m *Master) int { return at(m).comm })
}

// commit carries out the writes of one request.
func (m *Master) commit(changes []snmpsim.Change[*Master], _ string) (int, gosnmp.SNMPError) {
	for _, k := range changes {
		k.Object.Set(m, k.Value)
		switch k.Object.Tag {
		case setup:
			m.setID = m.setID%65535 + 1
		case control:
			m.contact = m.cfg.Now()
		}
	}
	m.decide()
	return 0, gosnmp.NoError
}

// State is what the master's page shows.
type State struct {
	Clock         string              `json:"clock"`
	Communicating bool                `json:"communicating"`
	Backup        int                 `json:"backup"` // seconds until the central system's word lapses; -1 without one
	Sections      []SectionState      `json:"sections"`
	Intersections []IntersectionState `json:"intersections"`
}

type SectionState struct {
	Section int    `json:"section"`
	Name    string `json:"name"`
	Pattern int    `json:"pattern"`
	Mode    string `json:"mode"`
	Manual  int    `json:"manual"`
	Failed  int    `json:"failed"`
}

type IntersectionState struct {
	Intersection  int    `json:"intersection"`
	Section       int    `json:"section"`
	Name          string `json:"name"`
	Pattern       int    `json:"pattern"`
	Control       string `json:"control"`
	Communication string `json:"communication"`
}

// State returns how things are now.
func (m *Master) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.decide()
	s := State{Clock: m.now().Format("Mon 2006-01-02 15:04:05"), Communicating: !m.silent, Backup: -1}
	if !m.contact.IsZero() && m.backupTime > 0 {
		s.Backup = m.backupTime - int(m.cfg.Now().Sub(m.contact)/time.Second)
	}
	for n := 1; n <= maxSections; n++ {
		x := &m.sections[n]
		k := SectionState{Section: n, Name: string(x.description), Pattern: x.output[0], Mode: modes[x.mode[0]], Failed: m.failed(n)}
		if x.manualOn[0] {
			k.Manual = x.manual[0]
		}
		s.Sections = append(s.Sections, k)
	}
	for n, x := range m.intersections {
		if n > 0 && x.link != nil {
			s.Intersections = append(s.Intersections, IntersectionState{n, x.section, string(x.description), x.status[0],
				enumerations["intersectionUnitControlStatus"][min(8, max(0, x.status[4]))], enumerations["intersectionCommStatus"][x.comm]})
		}
	}
	return s
}
