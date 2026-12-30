// Package building knows when a building is open, which of its equipment runs
// although it is closed, and what its energy costs.
package building

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// Hours is a time of day at which a building is open, on some days.
type Hours struct {
	Days []int  `json:"days"` // 1 is Monday, 7 is Sunday
	From string `json:"from"` // 08:00
	To   string `json:"to"`   // 17:00, 24:00, or before From for the next morning
}

// Exception replaces the usual hours and holidays on some days.
type Exception struct {
	From string `json:"from"` // the first day, 2026-12-24
	To   string `json:"to"`   // the last one
	Open string `json:"open,omitempty"`
	Till string `json:"till,omitempty"` // without both it is closed
	Note string `json:"note,omitempty"`
}

// Span is a time from Start until just before End.
type Span struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// clock reads a time of day in minutes; 24:00 is the end of the day.
func clock(s string) (int, error) {
	if s == "24:00" {
		return 24 * 60, nil
	}
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a time of day, like 08:30", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

func weekday(t time.Time) int { return (int(t.Weekday())+6)%7 + 1 }

// Day is what holds on one day.
type Day struct {
	Day   string `json:"day"`
	Open  []Span `json:"open,omitempty"`
	Why   string `json:"why,omitempty"` // the holiday or the exception
	Usual bool   `json:"usual"`         // no holiday and no exception
}

// On returns the hours of the day that begins at midnight. Those that go on
// after midnight belong to the day on which they begin.
func (s Setup) On(midnight time.Time) Day {
	y, m, d := midnight.Date()
	date := midnight.Format(time.DateOnly)
	out := Day{Day: date, Usual: true}
	span := func(from, to string) {
		a, err1 := clock(from)
		b, err2 := clock(to)
		if err1 != nil || err2 != nil {
			return
		}
		if b <= a {
			b += 24 * 60
		}
		// As the clock on the wall shows it, also when it is changed that day.
		x := Span{time.Date(y, m, d, 0, a, 0, 0, midnight.Location()), time.Date(y, m, d, 0, b, 0, 0, midnight.Location())}
		if x.End.After(x.Start) {
			out.Open = append(out.Open, x)
		}
	}
	for _, x := range slices.Backward(s.Exceptions) { // the last one counts
		if date >= x.From && date <= x.To {
			out.Usual, out.Why = false, x.Note
			if x.Open != "" {
				span(x.Open, x.Till)
			}
			return out
		}
	}
	for _, h := range s.Holidays {
		if on, ok := HolidayOn(h, y); ok && on.Month() == m && on.Day() == d {
			out.Usual, out.Why = false, holidayName(h)
			return out
		}
	}
	for _, h := range s.Hours {
		if slices.Contains(h.Days, weekday(midnight)) {
			span(h.From, h.To)
		}
	}
	return out
}

// Open returns when the building is open between two times, in order and
// without overlaps. before and after make each span longer.
func (s Setup) Open(from, to time.Time, before, after time.Duration) []Span {
	zone := s.Zone()
	y, m, d := from.Add(-after).In(zone).Date()
	last := to.Add(before)
	var all []Span
	for i := -1; ; i++ { // yesterday's may go on until this morning
		midnight := time.Date(y, m, d+i, 0, 0, 0, 0, zone)
		if midnight.After(last) {
			break
		}
		for _, x := range s.On(midnight).Open {
			all = append(all, Span{x.Start.Add(-before), x.End.Add(after)})
		}
	}
	slices.SortFunc(all, func(a, b Span) int { return a.Start.Compare(b.Start) })
	var out []Span
	for _, x := range all {
		if n := len(out); n > 0 && !x.Start.After(out[n-1].End) {
			if x.End.After(out[n-1].End) {
				out[n-1].End = x.End
			}
			continue
		}
		out = append(out, x)
	}
	kept := out[:0]
	for _, x := range out {
		if x.Start.Before(from) {
			x.Start = from
		}
		if x.End.After(to) {
			x.End = to
		}
		if x.End.After(x.Start) {
			kept = append(kept, x)
		}
	}
	return kept
}

// Used is when equipment may run: while the building is open, and some time
// before and after.
func (s Setup) Used(from, to time.Time) []Span {
	return s.Open(from, to, time.Duration(s.Before)*time.Minute, time.Duration(s.After)*time.Minute)
}

// in reports whether a time is in one of some spans.
func in(spans []Span, t time.Time) bool {
	i, ok := slices.BinarySearchFunc(spans, t, func(x Span, t time.Time) int { return x.Start.Compare(t) })
	return ok || i > 0 && t.Before(spans[i-1].End)
}

// Now says whether the building is open, whether equipment may run, and when
// either changes next. Within two weeks nothing may change; then next is zero.
func (s Setup) Now(t time.Time) (open, used bool, next, change time.Time) {
	far := t.AddDate(0, 0, 14)
	soon := func(spans []Span) (bool, time.Time) {
		for _, x := range spans {
			if x.Start.After(t) {
				return false, x.Start
			}
			if x.End.After(t) {
				if x.End.Equal(far) {
					return true, time.Time{}
				}
				return true, x.End
			}
		}
		return false, time.Time{}
	}
	open, next = soon(s.Open(t, far, 0, 0))
	used, change = soon(s.Used(t, far))
	return open, used, next, change
}

// Holiday is a day on which many public buildings are closed.
type Holiday struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	on   func(year int) time.Time
}

func fixed(m time.Month, d int) func(int) time.Time {
	return func(y int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }
}

// nth is the nth such weekday of a month; -1 is the last.
func nth(n int, w time.Weekday, m time.Month) func(int) time.Time {
	return func(y int) time.Time {
		if n < 0 {
			t := time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC)
			return t.AddDate(0, 0, -(int(t.Weekday())-int(w)+7)%7)
		}
		t := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
		return t.AddDate(0, 0, (int(w)-int(t.Weekday())+7)%7+7*(n-1))
	}
}

func easter(days int) func(int) time.Time {
	return func(y int) time.Time {
		// The usual way for the Gregorian calendar.
		a, b, c := y%19, y/100, y%100
		h := (19*a + b - b/4 - (b-(b+8)/25+1)/3 + 15) % 30
		l := (32 + 2*(b%4) + 2*(c/4) - h - c%4) % 7
		m := (a + 11*h + 22*l) / 451
		n := h + l - 7*m + 114
		return time.Date(y, time.Month(n/31), n%31+1+days, 0, 0, 0, 0, time.UTC)
	}
}

// Holidays are those that a building can keep.
var Holidays = []Holiday{
	{"new-year", "New Year's Day", fixed(time.January, 1)},
	{"january-2", "January 2", fixed(time.January, 2)},
	{"mlk", "Martin Luther King Jr. Day", nth(3, time.Monday, time.January)},
	{"february", "Heritage Day, Family Day or Presidents' Day", nth(3, time.Monday, time.February)},
	{"good-friday", "Good Friday", easter(-2)},
	{"easter-monday", "Easter Monday", easter(1)},
	{"victoria", "Victoria Day or Patriots' Day", func(y int) time.Time {
		t := time.Date(y, time.May, 24, 0, 0, 0, 0, time.UTC) // the Monday before May 25
		return t.AddDate(0, 0, -(int(t.Weekday())-1+7)%7)
	}},
	{"memorial", "Memorial Day", nth(-1, time.Monday, time.May)},
	{"juneteenth", "Juneteenth", fixed(time.June, 19)},
	{"saint-jean", "Fête nationale du Québec", fixed(time.June, 24)},
	{"canada", "Canada Day", fixed(time.July, 1)},
	{"independence", "Independence Day", fixed(time.July, 4)},
	{"august", "First Monday in August (Natal Day, New Brunswick Day)", nth(1, time.Monday, time.August)},
	{"labour", "Labour Day", nth(1, time.Monday, time.September)},
	{"reconciliation", "National Day for Truth and Reconciliation", fixed(time.September, 30)},
	{"thanksgiving", "Thanksgiving (Canada)", nth(2, time.Monday, time.October)},
	{"columbus", "Columbus Day", nth(2, time.Monday, time.October)},
	{"remembrance", "Remembrance Day or Veterans Day", fixed(time.November, 11)},
	{"thanksgiving-us", "Thanksgiving (United States)", nth(4, time.Thursday, time.November)},
	{"christmas", "Christmas Day", fixed(time.December, 25)},
	{"boxing", "Boxing Day", fixed(time.December, 26)},
}

func holiday(id string) (Holiday, bool) {
	i := slices.IndexFunc(Holidays, func(h Holiday) bool { return h.ID == id })
	if i < 0 {
		return Holiday{}, false
	}
	return Holidays[i], true
}

func holidayName(id string) string {
	h, _ := holiday(id)
	return h.Name
}

// HolidayOn is the date of a holiday in a year. One that falls on a weekend
// is not moved; an exception can do that.
func HolidayOn(id string, year int) (time.Time, bool) {
	h, ok := holiday(id)
	if !ok {
		return time.Time{}, false
	}
	return h.on(year), true
}

// Coming returns the days from one on, for some days, that are not usual.
func (s Setup) Coming(from time.Time, days int) []Day {
	y, m, d := from.In(s.Zone()).Date()
	out := []Day{}
	for i := range days {
		if x := s.On(time.Date(y, m, d+i, 0, 0, 0, 0, s.Zone())); !x.Usual {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b Day) int { return cmp.Compare(a.Day, b.Day) })
	return out
}
