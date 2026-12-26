package elmssim

import (
	"math"
	"math/bits"
	"time"
)

// Scheduled actions.
const (
	actionDim = iota + 1
	actionPhotocell
	actionOn
	actionOff
	actionNone
	actionAstronomical
	actionAdaptive
)

type action struct {
	what, kind, number, level int
	zone                      int
}

type planEvent struct{ hour, minute, action int }

// timetable is the clock and schedule of NTCIP 1201, with the actions of
// NTCIP 1213 and the astronomical clock.
type timetable struct {
	offset              time.Duration // the controller's clock, set by globalTime, against the real one
	zone                int           // seconds east of Greenwich
	daylightSaving      int           // 2 off, 3 United States
	entries             [16]struct{ month, day, date, plan int }
	plans               [8][12]planEvent
	actions             [32]action
	latitude, longitude float64
	sunrise, sunset     string // set by hand, "HH:MM:SS"
}

// init puts zone 1 on from dusk to dawn, dimmed at night.
func (t *timetable) init(now time.Time) {
	_, t.zone = now.Zone()
	t.daylightSaving = 2
	t.latitude, t.longitude = 45.4215, -75.6972
	t.actions[0] = action{what: actionOn, kind: kindZone, number: 1, zone: 1}
	t.actions[1] = action{what: actionDim, kind: kindZone, number: 1, zone: 1, level: 60}
	t.actions[2] = action{what: actionOff, kind: kindZone, number: 1, zone: 1}
	t.plans[0] = [12]planEvent{{17, 30, 1}, {23, 0, 2}, {5, 0, 1}, {7, 30, 3}}
	e := &t.entries[0]
	e.month, e.day, e.date, e.plan = 0x1ffe, 0xfe, -2, 1 // every day
}

func (t *timetable) local(now time.Time) time.Time {
	at := now.Add(t.offset).UTC()
	zone := t.zone
	if t.daylightSaving == 3 {
		std := at.Add(time.Duration(zone) * time.Second)
		// First Sunday of April to last Sunday of October at 2:00, as
		// NTCIP 1201 has it; the law has moved on since.
		begin := time.Date(std.Year(), 4, 1, 2, 0, 0, 0, time.UTC)
		begin = begin.AddDate(0, 0, (7-int(begin.Weekday()))%7)
		end := time.Date(std.Year(), 10, 31, 1, 0, 0, 0, time.UTC)
		end = end.AddDate(0, 0, -int(end.Weekday()))
		if !std.Before(begin) && std.Before(end) {
			zone += 3600
		}
	}
	return at.In(time.FixedZone("", zone))
}

// entry is the schedule entry for a local day, from 1, or 0. The most
// particular one wins: the fewest dates, then weekdays, then months.
func (t *timetable) entry(at time.Time) int {
	best, rank := 0, 0
	for i, e := range t.entries {
		if e.plan == 0 || e.month>>int(at.Month())&1 == 0 || e.day>>(int(at.Weekday())+1)&1 == 0 || uint32(e.date)>>at.Day()&1 == 0 {
			continue
		}
		r := bits.OnesCount32(uint32(e.date))*1000 + bits.OnesCount(uint(e.day))*50 + bits.OnesCount(uint(e.month))
		if best == 0 || r < rank {
			best, rank = i+1, r
		}
	}
	return best
}

// latest is the last event that has come whose action is wanted, at most a
// week back, and the number of that action, or 0.
func (t *timetable) latest(now time.Time, wanted func(action) bool) (time.Time, int) {
	at := t.local(now)
	minute := at.Hour()*60 + at.Minute()
	for back := range 8 {
		day := at.AddDate(0, 0, -back)
		if n := t.entry(day); n > 0 && t.entries[n-1].plan <= len(t.plans) {
			best, which := -1, 0
			for _, e := range t.plans[t.entries[n-1].plan-1] {
				if m := e.hour*60 + e.minute; e.action > 0 && m <= minute && m >= best && wanted(t.actions[e.action-1]) {
					best, which = m, e.action
				}
			}
			if which > 0 {
				return time.Date(day.Year(), day.Month(), day.Day(), 0, best, 0, 0, time.UTC), which
			}
		}
		minute = 24 * 60
	}
	return time.Time{}, 0
}

// sun is the sine of the height of the sun, near enough.
func (t *timetable) sun(now time.Time) float64 {
	at := t.local(now)
	hour := float64(at.Hour()) + float64(at.Minute())/60 + float64(at.Second())/3600
	tilt := -23.44 * math.Pi / 180 * math.Cos(2*math.Pi*float64(at.YearDay()+10)/365)
	lat := t.latitude * math.Pi / 180
	return math.Sin(lat)*math.Sin(tilt) + math.Cos(lat)*math.Cos(tilt)*math.Cos((hour-12)*math.Pi/12)
}

func (t *timetable) daylight(now time.Time) int {
	s := t.sun(now)
	if s < 0 { // dusk takes a while
		return int(400 * math.Exp(s*50))
	}
	return int(400 + 90000*s)
}

// rises gives today's sunrise and sunset in seconds from midnight.
func (t *timetable) rises(now time.Time) (up, down int) {
	at := t.local(now)
	tilt := -23.44 * math.Pi / 180 * math.Cos(2*math.Pi*float64(at.YearDay()+10)/365)
	x := -math.Tan(t.latitude*math.Pi/180) * math.Tan(tilt)
	half := math.Acos(max(-1, min(1, x))) * 12 / math.Pi * 3600
	up, down = int(43200-half), int(43200+half)
	if s, ok := seconds(t.sunrise); ok {
		up = s
	}
	if s, ok := seconds(t.sunset); ok {
		down = s
	}
	return up, min(down, 86399)
}

func seconds(s string) (int, bool) {
	at, err := time.Parse("15:04:05", s)
	return at.Hour()*3600 + at.Minute()*60 + at.Second(), err == nil
}

func (t *timetable) dark(now time.Time) bool {
	at := t.local(now)
	up, down := t.rises(now)
	s := at.Hour()*3600 + at.Minute()*60 + at.Second()
	return s < up || s >= down
}
