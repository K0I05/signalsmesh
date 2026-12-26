package dmssim

import (
	"math/bits"
	"time"
)

// timetable is the clock and time-based schedule of NTCIP 1201, with the
// sign's table of actions.
type timetable struct {
	offset   time.Duration // the sign's clock, set by globalTime, against the real one
	zone     int           // seconds east of Greenwich, standard time
	daylight int           // globalDaylightSaving: 2 off, 3 United States
	entries  [16]struct{ month, day, date, plan int }
	plans    [8][8]planEvent
	actions  [16][5]byte
	source   [5]byte // the message scheduled now
}

type planEvent struct{ hour, minute, action int }

func (t *timetable) init(now time.Time) {
	_, t.zone = now.Zone()
	t.daylight = 2
}

func (t *timetable) utc(now time.Time) time.Time { return now.Add(t.offset).UTC() }

// local is the sign's local time.
func (t *timetable) local(now time.Time) time.Time {
	at := t.utc(now)
	zone := t.zone
	if t.daylight == 3 {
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

// entry is the schedule entry for a day, from 1, or 0. The most particular
// one wins: the fewest dates, then weekdays, then months.
func (t *timetable) entry(now time.Time) int {
	at := t.local(now)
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

// pick is the message code of the latest event of today's plan. Before the
// first one, and on days without a plan, there is none.
func (t *timetable) pick(now time.Time) [5]byte {
	n := t.entry(now)
	if n == 0 {
		return [5]byte{}
	}
	at := t.local(now)
	minute, latest, action := at.Hour()*60+at.Minute(), -1, 0
	if plan := t.entries[n-1].plan; plan <= len(t.plans) {
		for _, e := range t.plans[plan-1] {
			if m := e.hour*60 + e.minute; e.action > 0 && m <= minute && m >= latest {
				latest, action = m, e.action
			}
		}
	}
	if action == 0 {
		return [5]byte{}
	}
	return t.actions[action-1]
}
