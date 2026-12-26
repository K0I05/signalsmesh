package rsusim

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/K0I05/signalsmesh/internal/simagent"
)

const (
	rsu    = "1.3.6.1.4.1.1206.4.2.18"
	system = "1.3.6.1.2.1.1"
)

// What stands for a value that isn't known.
const (
	noLatitude  = 900000001
	noLongitude = 1800000001
	noElevation = 1000001
	noDeviation = 20001
	noError     = 200001
)

// number, text and moment are settings that do nothing but keep a value.
func (u *Unit) number(name string, first int) *int { return keep(u.ints, name, first) }

func keep[T any](m map[string]*T, name string, first T) *T {
	if m[name] == nil {
		m[name] = &first
	}
	return m[name]
}

// dateTime is SNMP's DateAndTime, in UTC and 8 octets.
func dateTime(t time.Time) []byte {
	t = t.UTC()
	b := binary.BigEndian.AppendUint16(nil, uint16(t.Year()))
	return append(b, byte(t.Month()), byte(t.Day()), byte(t.Hour()), byte(t.Minute()), byte(t.Second()), byte(t.Nanosecond()/1e8))
}

func fromDateTime(b []byte) (time.Time, bool) {
	t := time.Date(int(binary.BigEndian.Uint16(b)), time.Month(b[2]), int(b[3]), int(b[4]), int(b[5]), int(b[6]), int(b[7])*1e8, time.UTC)
	return t, slices.Equal(dateTime(t), b)
}

func (u *Unit) build() {
	u.tree = nil
	t := &u.tree
	newer := u.cfg.Version == "1A"
	integer := func(oid, name string, get func() int) *simagent.Object { return t.Integer(rsu+oid, name, get) }
	setting := func(oid, name string, first, low, high int) {
		t.Variable(rsu+oid, name, u.number(name, first), low, high)
	}
	text := func(oid, name, first string, low, high int) {
		t.String(rsu+oid, name, keep(u.texts, name, first), low, high)
	}
	moment := func(oid, name string, p *time.Time, writable bool) {
		o := t.Octets(rsu+oid, name, func() []byte { return dateTime(*p) })
		if writable {
			o.Sized(8, 8, func(b []byte) { *p, _ = fromDateTime(b) }).Also(func(v any) gosnmp.SNMPError {
				if _, ok := fromDateTime(v.([]byte)); !ok {
					return gosnmp.BadValue
				}
				return gosnmp.NoError
			})
		}
	}

	t.Text(system+".1.0", "sysDescr", "SignalsMesh simulated roadside unit, NTCIP 1218 version "+u.cfg.Version)
	t.Add(system+".2.0", "sysObjectID", gosnmp.ObjectIdentifier, func() any { return "." + rsu })
	t.Add(system+".3.0", "sysUpTime", gosnmp.TimeTicks, func() any { return uint32(u.last.Sub(u.booted) / (10 * time.Millisecond)) })
	t.String(system+".4.0", "sysContact", keep(u.texts, "sysContact", ""), 0, 255)
	t.String(system+".5.0", "sysName", &u.cfg.Name, 0, 255)
	t.String(system+".6.0", "sysLocation", keep(u.texts, "sysLocation", ""), 0, 255)
	t.Constant(system+".7.0", "sysServices", 72)

	t.Constant(rsu+".1.1.0", "maxRsuRadios", len(u.radios))
	for i, r := range u.radios {
		at := func(col int, name string) (string, string) {
			return fmt.Sprintf("%s.1.2.1.%d.%d", rsu, col, i+1), fmt.Sprintf("%s.%d", name, i+1)
		}
		variable := func(col int, name string, p *int, low, high int) {
			oid, full := at(col, name)
			t.Variable(oid, full, p, low, high)
		}
		oid, name := at(2, "rsuRadioDesc")
		t.String(oid, name, &r.name, 0, 144)
		oid, name = at(3, "rsuRadioEnable")
		t.Integer(oid, name, func() int {
			if u.onAir(r) {
				return 1
			}
			return 0
		}).Ranged(0, 1, func(n int) { r.enabled = n }).Also(func(v any) gosnmp.SNMPError {
			if v.(int) == 1 && u.state() != operate {
				return gosnmp.GenErr // no radio is on in standby
			}
			return gosnmp.NoError
		})
		oid, name = at(4, "rsuRadioType")
		t.Constant(oid, name, r.kind)
		for j := range 2 {
			oid, name = at(5+j, fmt.Sprintf("rsuRadioMacAddress%d", j+1))
			t.Octets(oid, name, func() []byte { return []byte{0x02, 0x00, 0x5e, 0x10, byte(i), byte(j)} })
		}
		variable(7, "rsuRadioChanMode", &r.mode, 3, 5)
		variable(8, "rsuRadioCh1", &r.ch1, 0, 255)
		variable(9, "rsuRadioCh2", &r.ch2, 0, 255)
		variable(10, "rsuRadioTxPower1", &r.power1, -128, 127)
		variable(11, "rsuRadioTxPower2", &r.power2, -128, 127)
	}

	integer(".2.1.0", "rsuGnssStatus", func() int {
		if u.skyBlocked {
			return 0
		}
		return 11 + int(u.last.Unix()/300)%4
	})
	t.Constant(rsu+".2.2.0", "rsuGnssAugmentation", 3)

	u.stored(t, newer)
	t.Constant(rsu+".4.1.0", "maxRsuIFMs", 8)
	for i, p := range [][]byte{psidSPaT, psidRTCM} {
		n := strconv.Itoa(i + 1)
		e := rsu + ".4.2.1."
		t.Octets(e+"2."+n, "rsuIFMPsid."+n, func() []byte { return p })
		t.Constant(e+"3."+n, "rsuIFMTxChannel."+n, 183)
		setting(".4.2.1.4."+n, "rsuIFMEnable."+n, 1, 0, 1)
		t.Constant(e+"5."+n, "rsuIFMStatus."+n, 1)
		setting(".4.2.1.6."+n, "rsuIFMPriority."+n, 6, 0, 63)
		t.Octets(e+"7."+n, "rsuIFMOptions."+n, func() []byte { return []byte{0x40} })
	}
	t.Constant(rsu+".5.1.0", "maxRsuReceivedMsgs", 8)

	place := func(oid, name string, get func() int, missing int) {
		integer(oid, name, func() int {
			if u.skyBlocked {
				return missing
			}
			return get()
		})
	}
	setting(".6.1.0", "rsuGnssOutputPort", 5115, 1024, 65535)
	text(".6.2.0", "rsuGnssOutputAddress", "", 0, 64)
	text(".6.3.0", "rsuGnssOutputInterface", "eth0", 0, 100)
	setting(".6.4.0", "rsuGnssOutputInterval", 1, 0, 18000)
	t.Octets(rsu+".6.5.0", "rsuGnssOutputString", func() []byte { return []byte(u.nmea()) })
	place(".6.6.0", "rsuGnssLat", func() int { return u.here().lat }, noLatitude)
	place(".6.7.0", "rsuGnssLon", func() int { return u.here().lon }, noLongitude)
	place(".6.8.0", "rsuGnssElv", func() int { return u.here().elv }, noElevation)
	t.Variable(rsu+".6.9.0", "rsuGnssMaxDeviation", &u.maxDeviation, 0, 20000)
	place(".6.10.0", "rsuLocationDeviation", u.deviation, noDeviation)
	place(".6.11.0", "rsuGnssPositionError", func() int { return 14 }, noError)
	t.Constant(rsu+".7.1.0", "maxRsuInterfaceLogs", 4)

	u.security(t, newer)

	t.Constant(rsu+".11.1.0", "maxRsuMessageCountsByPsid", 16)
	for i, c := range u.counters {
		n := strconv.Itoa(i + 1)
		e := rsu + ".11.2.1."
		t.Octets(e+"2."+n, "rsuMessageCountsByPsidId."+n, func() []byte { return c.psid })
		t.Constant(e+"3."+n, "rsuMessageCountsByChannel."+n, 183)
		t.Constant(e+"4."+n, "rsuMessageCountsDirection."+n, c.direction)
		moment(".11.2.1.5."+n, "rsuMessageCountsByPsidTime."+n, &c.since, false)
		t.Counter(e+"6."+n, "rsuMessageCountsByPsidCounts."+n, func() uint32 { return uint32(uint64(c.count)) })
		t.Constant(e+"7."+n, "rsuMessageCountsByPsidRowStatus."+n, 1)
	}

	t.Counter(rsu+".12.1.0", "rsuTimeSincePowerOn", func() uint32 { return uint32(u.last.Sub(u.booted) / time.Second) })
	integer(".12.2.0", "rsuIntTemp", func() int { return u.temperature })
	integer(".12.3.0", "rsuIntTempLowThreshold", func() int { return *u.number("low", -34) })
	integer(".12.4.0", "rsuIntTempHighThreshold", func() int { return *u.number("high", 74) })
	t.Constant(rsu+".12.5.0", "maxRsuCommRange", 8)

	t.Text(rsu+".13.1.0", "rsuMibVersion", map[string]string{"1": "NTCIP 1218 v01.38", "1A": "NTCIP 1218 v01A.46"}[u.cfg.Version])
	t.Text(rsu+".13.2.0", "rsuFirmwareVersion", "smrsu 1.0")
	text(".13.3.0", "rsuLocationDesc", "Main St at 1st Ave, signal mast", 0, 140)
	text(".13.4.0", "rsuID", strings.ToUpper(u.cfg.Name), 0, 32)
	t.Variable(rsu+".13.5.0", "rsuLocationLat", &u.reference.lat, -900000000, noLatitude)
	t.Variable(rsu+".13.6.0", "rsuLocationLon", &u.reference.lon, -1800000000, noLongitude)
	t.Variable(rsu+".13.7.0", "rsuLocationElv", &u.reference.elv, -100000, noElevation)
	setting(".13.8.0", "rsuElevationOffset", 550, 0, 2001)
	t.Constant(rsu+".13.12.0", "rsuInstallStatus", 6)
	moment(".13.13.0", "rsuInstallTime", keep(u.times, "installed", u.booted), false)
	t.Text(rsu+".13.14.0", "rsuInstallStatusMessage", "")

	text(".14.1.0", "rsuNotifyIpAddress", "", 0, 64)
	setting(".14.2.0", "rsuNotifyPort", 162, 0, 65535)
	setting(".14.9.0", "rsuSysLogSeverity", 5, 0, 7)
	text(".14.10.0", "rsuSysConfigId", "default", 0, 128)
	setting(".14.11.0", "rsuSysRetries", 3, 0, 15)
	t.Constant(rsu+".14.12.0", "rsuSysRetryPeriod", 10)
	setting(".14.13.0", "rsuShortCommLossTime", 60, 0, 65535)
	setting(".14.14.0", "rsuLongCommLossTime", 1440, 0, 65535)
	setting(".14.17.0", "rsuLongCommLossReboot", 0, 0, 1)

	t.Constant(rsu+".15.1.0", "maxRsuAntennas", 1)
	t.Variable(rsu+".15.2.1.2.1", "rsuAntLat.1", &u.reference.lat, -900000000, noLatitude)
	t.Variable(rsu+".15.2.1.3.1", "rsuAntLong.1", &u.reference.lon, -1800000000, noLongitude)
	t.Variable(rsu+".15.2.1.4.1", "rsuAntElv.1", &u.reference.elv, -100000, noElevation)
	setting(".15.2.1.5.1", "rsuAntGain.1", 6, -128, 127)
	setting(".15.2.1.6.1", "rsuAntDirection.1", 361, 0, 361)

	u.status1(t, integer, setting, newer)

	t.Constant(rsu+".18.1.0", "maxRsuApps", 8)
	for i, name := range []string{"Signal timing and maps", "Traveler information", "Signal priority"} {
		n := strconv.Itoa(i + 1)
		t.Text(rsu+".18.2.1.2."+n, "rsuAppConfigName."+n, name)
		t.Constant(rsu+".18.2.1.3."+n, "rsuAppConfigStartup."+n, 2)
		integer(".18.2.1.4."+n, "rsuAppConfigState."+n, func() int {
			if u.state() == operate {
				return 0
			}
			return 1
		})
	}
	t.Constant(rsu+".19.1.0", "maxRsuServices", len(u.services))
	for i, s := range u.services {
		n := strconv.Itoa(i + 1)
		t.Text(rsu+".19.2.1.2."+n, "rsuServiceName."+n, s.name)
		integer(".19.2.1.3."+n, "rsuServiceStatus."+n, func() int { return s.status })
		t.Octets(rsu+".19.2.1.4."+n, "rsuServiceStatusDesc."+n, func() []byte { return []byte(s.desc) })
		moment(".19.2.1.5."+n, "rsuServiceStatusTime."+n, &s.since, false)
		if newer {
			t.Constant(rsu+".19.2.1.6."+n, "rsuServiceRowStatus."+n, 1)
		}
	}
	if newer {
		t.Variable(rsu+".19.3.0", "rsuNtpServiceEnable", &u.ntpEnable, 0, 1)
	}
	t.Constant(rsu+".20.1.0", "maxXmitMsgFwding", 4)
	t.Sort()
}

// stored is the messages it repeats by itself. A row can be changed and
// taken away, but not made.
func (u *Unit) stored(t *simagent.Tree, newer bool) {
	t.Constant(rsu+".3.1.0", "maxRsuMsgRepeat", 100)
	for _, m := range u.messages {
		n := strconv.Itoa(m.index)
		e := rsu + ".3.2.1."
		t.Octets(e+"2."+n, "rsuMsgRepeatPsid."+n, func() []byte { return m.psid }).Sized(1, 4, func(b []byte) { m.psid = b })
		t.Variable(e+"3."+n, "rsuMsgRepeatTxChannel."+n, &m.channel, 0, 255)
		t.Variable(e+"4."+n, "rsuMsgRepeatTxInterval."+n, &m.interval, 1, 1<<31-1)
		for i, p := range []*time.Time{&m.start, &m.stop} {
			t.Octets(e+strconv.Itoa(5+i)+"."+n, []string{"rsuMsgRepeatDeliveryStart.", "rsuMsgRepeatDeliveryStop."}[i]+n, func() []byte { return dateTime(*p) }).
				Sized(8, 8, func(b []byte) { *p, _ = fromDateTime(b) })
		}
		t.Octets(e+"7."+n, "rsuMsgRepeatPayload."+n, func() []byte { return m.payload }).Sized(0, 2302, func(b []byte) { m.payload = b })
		t.Variable(e+"8."+n, "rsuMsgRepeatEnable."+n, &m.enable, 0, 1)
		t.Integer(e+"9."+n, "rsuMsgRepeatStatus."+n, func() int { return 1 }).Ranged(1, 6, func(n int) {
			if n == 6 {
				u.messages = slices.DeleteFunc(u.messages, func(x *message) bool { return x == m })
				u.build()
			}
		}).Also(func(v any) gosnmp.SNMPError {
			if n := v.(int); n != 1 && n != 6 {
				return gosnmp.BadValue // it is there already, and never half made
			}
			return gosnmp.NoError
		})
		t.Variable(e+"10."+n, "rsuMsgRepeatPriority."+n, &m.priority, 0, 63)
		t.Octets(e+"11."+n, "rsuMsgRepeatOptions."+n, func() []byte { return m.options }).Sized(1, 1, func(b []byte) { m.options = b })
		if newer {
			t.Octets(e+"12."+n, "rsuMsgRepeatPayload2."+n, func() []byte { return m.payload2 }).Sized(0, 4214, func(b []byte) { m.payload2 = b })
		}
	}
	t.Integer(rsu+".3.3.0", "rsuMsgRepeatDeleteAll", func() int { return 0 }).Ranged(0, 1, func(n int) {
		if n == 1 {
			u.messages = nil
			u.build()
		}
	})
}

func (u *Unit) security(t *simagent.Tree, newer bool) {
	s := rsu + ".8"
	t.Variable(s+".1.0", "rsuSecCredReq", u.number("rsuSecCredReq", 168), 0, 8736)
	t.Integer(s+".2.0", "rsuSecEnrollCertStatus", func() int {
		if u.last.Before(u.enrolled) {
			return 4
		}
		return 3
	})
	t.Constant(s+".3.0", "rsuSecEnrollCertValidRegion", 124) // Canada
	t.Text(s+".4.0", "rsuSecEnrollCertUrl", "https://scms.example/ec")
	t.Text(s+".5.0", "rsuSecEnrollCertId", "simulated")
	t.Octets(s+".6.0", "rsuSecEnrollCertExpiration", func() []byte { return dateTime(u.enrolled) })
	t.Constant(s+".7.0", "rsuSecuritySource", 2)
	t.Text(s+".8.0", "rsuSecAppCertUrl", "https://scms.example/ac")
	t.Constant(s+".9.0", "maxRsuSecAppCerts", 16)
	for i, c := range u.certs {
		n := strconv.Itoa(i + 1)
		e := s + ".10.1."
		t.Octets(e+"2."+n, "rsuSecAppCertPsid."+n, func() []byte { return append(make([]byte, 4-len(c.psid)), c.psid...) })
		t.Integer(e+"3."+n, "rsuSecAppCertState."+n, func() int {
			switch left := c.expires.Sub(u.last); {
			case left <= 0:
				return 3
			case left < time.Duration(u.pending)*time.Hour:
				return 5
			}
			return 2
		})
		t.Integer(e+"4."+n, "rsuSecAppCertExpiration."+n, func() int { return hours(c.expires.Sub(u.last)) })
		t.Variable(e+"5."+n, "rsuSecAppCertReq."+n, &c.request, 0, 65535)
	}
	if newer {
		t.Variable(s+".17.0", "rsuSecAppCertExpirationPending", &u.pending, 0, 255)
		t.Constant(s+".18.0", "rsuSecEnrollCertValidLat", noLatitude)
		t.Constant(s+".19.0", "rsuSecEnrollCertValidLong", noLongitude)
		t.Constant(s+".20.0", "rsuSecEnrollCertValidRadius", 0)
	}
}

// hours is how the standard gives what a certificate has left.
func hours(left time.Duration) int {
	if left <= 0 {
		return 255
	}
	return min(int(left/time.Hour), 254)
}

func (u *Unit) status1(t *simagent.Tree, integer func(string, string, func() int) *simagent.Object, setting func(string, string, int, int, int), newer bool) {
	integer(".16.1.0", "rsuChanStatus", func() int {
		if u.sends() {
			return 2
		}
		return 3
	})
	integer(".16.2.0", "rsuMode", func() int { return u.mode }).Ranged(standby, operate, func(n int) { u.mode = n })
	integer(".16.3.0", "rsuModeStatus", u.state)
	integer(".16.4.0", "rsuReboot", func() int { return 0 }).Ranged(0, 1, func(n int) {
		if n == 1 {
			u.reboot()
		}
	})
	integer(".16.5.0", "rsuClockSource", u.clock)
	t.Constant(rsu+".16.6.0", "rsuClockSourceStatus", 2)
	setting(".16.7.0", "rsuClockSourceTimeout", 60, 0, 3600)
	setting(".16.8.0", "rsuClockSourceFailedQuery", 3, 0, 15)
	setting(".16.9.0", "rsuClockDeviationTolerance", 100, 0, 65535)
	integer(".16.10.0", "rsuStatus", u.status)
	if newer {
		integer(".16.11.0", "rsuPc5Status", func() int {
			switch {
			case u.skyBlocked:
				return 3
			case !u.onAir(u.radios[0]):
				return 1
			}
			return 2
		})
		setting(".16.12.0", "rsuRebootSetting", 2, 2, 3)
	}
}

// refuse turns down all writes in fault mode but those for new software.
func (u *Unit) refuse(name string) gosnmp.SNMPError {
	if u.fault && name != "rsuReboot" {
		return gosnmp.GenErr
	}
	return gosnmp.NoError
}

// nmea is the position as a receiver writes it, or empty without one.
func (u *Unit) nmea() string {
	if u.skyBlocked {
		return ""
	}
	h := u.here()
	angle := func(n, digits int, letters string) string {
		c := letters[0]
		if n < 0 {
			n, c = -n, letters[1]
		}
		return fmt.Sprintf("%0*d%07.4f,%c", digits, n/1e7, float64(n%1e7)/1e7*60, c)
	}
	s := fmt.Sprintf("GPGGA,%s,%s,%s,2,11,0.9,%.1f,M,-34.0,M,,", u.last.UTC().Format("150405.00"), angle(h.lat, 2, "NS"), angle(h.lon, 3, "EW"), float64(h.elv)/100)
	sum := byte(0)
	for _, c := range []byte(s) {
		sum ^= c
	}
	return fmt.Sprintf("$%s*%02X", s, sum)
}

var enumerations = func() map[string][]string {
	status := []string{"", "other", "okay", "warning", "critical", "unknown"}
	return map[string][]string{"rsuMode": {"", "other", "standby", "operate"}, "rsuModeStatus": {"", "other", "standby", "operate", "fault"},
		"rsuStatus": status, "rsuServiceStatus": status, "rsuClockSource": {"", "other", "crystal", "gnss", "ntp"},
		"rsuPc5Status": {"", "other", "ok", "suspended", "error"}, "rsuRadioEnable": {"off", "on"}, "rsuRadioType": {"", "other", "dsrc", "pC5"},
		"rsuRadioChanMode":   {"", "other", "unknown", "cont", "alt", "immediate"},
		"rsuSecAppCertState": {"", "other", "valid", "notValid", "future", "expirationPending", "unknown"},
		"rsuMsgRepeatStatus": {"", "active", "notInService", "notReady", "createAndGo", "createAndWait", "destroy"},
		"rsuMsgRepeatEnable": {"off", "on"}, "rsuMessageCountsDirection": {"", "inbound", "outbound", "bothDir"},
		"rsuSecEnrollCertStatus": {"", "other", "unknown", "notEnrolled", "enrolled"}}
}()
