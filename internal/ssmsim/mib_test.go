package ssmsim

import (
	"strings"
	"testing"

	"github.com/K0I05/signalsmesh/internal/snmpsim"
)

// The objects of NTCIP 1210 version 1 (the MIB of 01.52) in the nodes that
// the master has: name, place under its node, and whether it can be
// written. Those without .0 at the end are columns of tables.
var mib = []struct {
	name, oid string
	write     bool
}{
	{"maxSections", "1.1.0", false},
	{"sectionNumber", "1.2.1.1", false},
	{"sectionAddress", "1.2.1.2", true},
	{"sectionDescription", "1.2.1.3", true},
	{"maxIntersections", "2.1.0", false},
	{"intersectionNumber", "2.2.1.1", false},
	{"intersectionAddress", "2.2.1.2", true},
	{"intersectionSection", "2.2.1.3", true},
	{"intersectionDescription", "2.2.1.4", true},
	{"intersectionCoordPatternStatus", "9.1.1.1", false},
	{"intersectionShortAlarmStatus", "9.1.1.2", false},
	{"intersectionUnitAlarmStatus1", "9.1.1.3", false},
	{"intersectionUnitAlarmStatus2", "9.1.1.4", false},
	{"intersectionUnitControlStatus", "9.1.1.5", false},
	{"intersectionCurrentEventLogSize", "9.1.1.6", false},
	{"intersectionCoorSyncStatus", "9.1.1.7", false},
	{"intersectionSFOutputStatus", "9.1.1.8", false},
	{"intersetionGlobalSetIDParameter", "9.1.1.9", false},
	{"intersectionDynamicObjectConfigID", "9.1.1.10", false},
	{"intersectionCommStatus", "9.1.1.11", false},
	{"manualOperationEnable", "10.1.1.1", true},
	{"manualOperation", "10.1.1.2", true},
	{"manualSpecFunctEnable", "10.1.1.3", true},
	{"manualSpecFunct", "10.1.1.4", true},
	{"centralOperationEnable", "10.1.1.5", true},
	{"centralOperation", "10.1.1.6", true},
	{"centralSpecFunctEnable", "10.1.1.7", true},
	{"centralSpecFunct", "10.1.1.8", true},
	{"timebaseOperationEnable", "10.1.1.9", false},
	{"timebaseOperation", "10.1.1.10", false},
	{"timebaseSpecFunctEnable", "10.1.1.11", false},
	{"timebaseSpecFunct", "10.1.1.12", false},
	{"algorithmOperation", "10.1.1.13", false},
	{"algorithmSpecFunct", "10.1.1.14", false},
	{"outputPatternInEffect", "10.1.1.15", false},
	{"outputSpecFunctInEffect", "10.1.1.16", false},
	{"outputPatternInEffectMode", "10.1.1.17", false},
	{"outputSpecFunctInEffectMode", "10.1.1.18", false},
	{"ssmSystemSyncControlEnable", "10.1.1.19", true},
	{"ssmSystemSyncControl", "10.1.1.20", false},
	{"minIntersectionsActive", "10.1.1.21", true},
	{"intersectionFailTime", "10.1.1.22", true},
	{"numIntersectionsFailed", "10.1.1.23", false},
	{"systemReSyncControl", "11.1.0", true},
	{"maxSsmPatterns", "11.2.0", false},
	{"patternNumber", "11.3.1.1", false},
	{"cycleLength", "11.3.1.2", true},
	{"maxTimebaseSsmActions", "12.1.0", false},
	{"maxTimebaseSsmActionTasks", "12.2.0", false},
	{"timebaseSsmActionNumber", "12.3.1.1", false},
	{"timebaseSsmActionTaskNum", "12.3.1.2", false},
	{"timebaseSsmActionTaskSection", "12.3.1.3", true},
	{"timebaseSsmActionPatternEnable", "12.3.1.4", true},
	{"timebaseSsmActionPattern", "12.3.1.5", true},
	{"timebaseSsmActionSpecFuncEnable", "12.3.1.6", true},
	{"timebaseSsmActionSpecFunc", "12.3.1.7", true},
	{"algorithmSupport", "24.1.0", false},
	{"ssmUnitBackupTime", "24.2.0", true},
}

func TestObjectsMatchMIB(t *testing.T) {
	found := map[string]bool{}
	for _, o := range tree(8).All() {
		name, _, _ := strings.Cut(o.Name, ".")
		oid, ours := strings.CutPrefix(snmpsim.FormatOID(o.OID), "."+devicesOID+"10.")
		if !ours {
			continue
		}
		known := false
		for _, m := range mib {
			if m.name != name {
				continue
			}
			known, found[name] = true, true
			if oid != m.oid && !strings.HasPrefix(oid, m.oid+".") || (o.Check != nil) != m.write {
				t.Errorf("%s is at %s, writable %t; the MIB has %s, %t", o.Name, oid, o.Check != nil, m.oid, m.write)
			}
		}
		if !known {
			t.Errorf("%s is not in the MIB", o.Name)
		}
	}
	for _, m := range mib {
		if !found[m.name] {
			t.Errorf("%s (%s) is missing", m.name, m.oid)
		}
	}
}
