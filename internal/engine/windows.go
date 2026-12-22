package engine

import (
	"errors"
	"fmt"
	"time"
)

// Calendars lists the calendar windows a flow can use. Weeks start on
// Monday.
var Calendars = []string{"day", "week", "month", "quarter", "year"}

// windows cuts time into a flow's windows: a fixed length counted in UTC,
// or calendar periods in a time zone.
type windows struct {
	length   time.Duration
	calendar string
	loc      *time.Location
}

func newWindows(a FlowAggregate) (windows, error) {
	w := windows{length: a.Window.D(), calendar: a.Calendar, loc: time.UTC}
	if a.Timezone != "" {
		loc, err := time.LoadLocation(a.Timezone)
		if err != nil {
			return w, fmt.Errorf("unknown time zone %q", a.Timezone)
		}
		w.loc = loc
	}
	return w, nil
}

// midnight is the first moment of a day, which is not 00:00 where the
// clock skips it for daylight saving time.
func (w windows) midnight(y int, m time.Month, d int) time.Time {
	day := time.Date(y, m, d, 12, 0, 0, 0, w.loc).Day()
	t := time.Date(y, m, d, 0, 0, 0, 0, w.loc)
	for t.Day() != day {
		t = t.Add(30 * time.Minute)
	}
	for e := t.Add(-30 * time.Minute); e.Day() == day; e = e.Add(-30 * time.Minute) {
		t = e
	}
	return t
}

// step returns the start of the window n windows after the one holding t.
func (w windows) step(t time.Time, n int) time.Time {
	if w.calendar == "" {
		return t.Truncate(w.length).Add(time.Duration(n) * w.length)
	}
	y, m, d := t.In(w.loc).Date()
	switch w.calendar {
	case "week":
		d += 7*n - (int(t.In(w.loc).Weekday())+6)%7
	case "month":
		m, d = m+time.Month(n), 1
	case "quarter":
		m, d = m-(m-1)%3+time.Month(3*n), 1
	case "year":
		y, m, d = y+n, 1, 1
	default:
		d += n
	}
	return w.midnight(y, m, d).UTC()
}

func (w windows) start(t time.Time) time.Time { return w.step(t, 0) }
func (w windows) next(t time.Time) time.Time  { return w.step(t, 1) }

// limit caps the windows computed in one run: n fixed windows, or calendar
// periods for about a month (at least one).
func (w windows) limit(start, end time.Time, n int) time.Time {
	if w.calendar == "" {
		if l := start.Add(time.Duration(n) * w.length); end.After(l) {
			return l
		}
		return end
	}
	t := w.next(start)
	for t.Before(end) && w.next(t).Sub(start) <= 32*24*time.Hour {
		t = w.next(t)
	}
	if t.After(end) {
		return end
	}
	return t
}

// partialEvery is how often the result of the window in progress is
// refreshed: often enough to follow, without reading a month of samples
// every few seconds.
func (w windows) partialEvery() time.Duration {
	length := w.length
	if w.calendar != "" {
		length = w.next(time.Unix(0, 0)).Sub(w.start(time.Unix(0, 0)))
	}
	return min(max(length/1440, 10*time.Second), 15*time.Minute)
}

// validateWindow checks the window settings of a flow.
func (s *FlowSpec) validateWindow() error {
	agg := &s.Aggregate
	if agg.Calendar == "" {
		if agg.Timezone != "" {
			return errors.New("aggregate.timezone is for calendar windows; fixed windows are counted in UTC")
		}
		if agg.Window.D() < 10*time.Second || agg.Window.D() > 7*24*time.Hour {
			return errors.New("window must be between 10s and 7 days")
		}
		if (24*time.Hour)%agg.Window.D() != 0 && agg.Window.D()%(24*time.Hour) != 0 {
			return errors.New("window must divide a day evenly (for example 1m, 15m, 1h) or be whole days")
		}
	} else {
		ok := false
		for _, c := range Calendars {
			ok = ok || c == agg.Calendar
		}
		if !ok {
			return errors.New("calendar must be day, week, month, quarter or year")
		}
		if agg.Window != 0 {
			return errors.New("set either window or calendar, not both")
		}
		if _, err := newWindows(*agg); err != nil {
			return err
		}
		if s.Detect != nil {
			return errors.New("anomaly detection needs a fixed window, not a calendar one")
		}
	}
	if agg.Partial && s.Detect != nil {
		return errors.New("anomaly detection compares complete windows; turn off partial results")
	}
	return nil
}
