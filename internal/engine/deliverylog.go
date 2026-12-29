package engine

import (
	"cmp"
	"context"
	"encoding/csv"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// The log of a delivery report has a line for each message that was due: it
// came, came late, lacked readings or is missing, and why. All that the
// report counts is counted from it, so the two can't differ.

const (
	mostFailures  = 2000 // failures of a device that the report lists; the log has all
	logTimeLayout = "2006-01-02 15:04:05"
)

// drift is how far from the middle of its interval a message may be, as a
// part of the interval. It leaves room for one that is sent as an interval
// begins, a little early or late.
const drift = 0.9

// slots is the messages that are due in a period, one for each interval.
type slots struct {
	from  time.Time
	every time.Duration
	got   []time.Time // when each was measured; zero: missing
	extra int
	// of tells for each of the times laid out which message it belongs to,
	// -1 for one from outside the period.
	of []int
}

func (s *slots) due(i int) time.Time { return s.from.Add(time.Duration(i) * s.every) }

// index is the interval that t is in.
func (s *slots) index(t time.Time) int {
	return int(math.Floor(float64(t.Sub(s.from)) / float64(s.every)))
}

// steps is how many messages after one the next is, by the time between them.
func (s *slots) steps(d time.Duration) int {
	return max(1, int(math.Round(float64(d)/float64(s.every))))
}

// layOut finds which of the messages that are due in [from, to) came. The
// times are in order. What comes more often than it should does not make up
// for gaps, and values close together, such as a message in two parts, are
// one. While the period is still running, what is not overdue is not missing.
func layOut(times []time.Time, every time.Duration, from, to time.Time, running bool) slots {
	s := slots{from: from, every: every, of: make([]int, len(times))}
	n := 0
	if from.Before(to) {
		n = int(math.Round(float64(to.Sub(from)) / float64(every)))
		if running {
			n = int(math.Ceil(float64(to.Sub(from)) / float64(every)))
		}
	}
	s.got = make([]time.Time, n)
	off := time.Duration(drift * float64(every))
	middle := func(i int) time.Time { return s.due(i).Add(every / 2) }
	at := -1 // the message before
	var last time.Time
	for i, t := range times {
		s.of[i] = -1
		if t.Before(from) || !t.Before(to) {
			continue
		}
		if at >= 0 && t.Sub(last) < every/2 {
			s.of[i] = at
			continue
		}
		next := s.index(t)
		if at >= 0 {
			next = at + s.steps(t.Sub(last))
		}
		for middle(next).Before(t.Add(-off)) {
			next++
		}
		if next >= n || middle(next).After(t.Add(off)) {
			s.of[i] = at
			s.extra++
			last = t
			continue
		}
		at, last = next, t
		s.got[at], s.of[i] = t, at
	}
	if running && n > 0 && s.got[n-1].IsZero() && to.Sub(later(last, s.due(n-1).Add(-every/2))) < every*3/2 {
		s.got = s.got[:n-1]
	}
	return s
}

func (s *slots) has(i int) bool { return i >= 0 && i < len(s.got) }

// deliveryLog is what became of each message of a device.
type deliveryLog struct {
	slots
	loc     *time.Location
	limit   time.Duration       // later than that is late
	arrived map[int64]time.Time // by when it was measured, for what was not at once there
	streams []string
	// By stream: which messages have a reading, which of them are bad, and
	// from which message on there should be one.
	came, bad []bits
	since     []int
	reasons   map[int]string
}

type bits []uint64

func newBits(n int) bits      { return make(bits, (n+63)/64) }
func (b bits) set(i int)      { b[i/64] |= 1 << (i % 64) }
func (b bits) unset(i int)    { b[i/64] &^= 1 << (i % 64) }
func (b bits) has(i int) bool { return b[i/64]&(1<<(i%64)) != 0 }
func (b bits) in(from, to int) (n int) {
	for i := from; i < to; i++ {
		if b.has(i) {
			n++
		}
	}
	return n
}

// deliveryLog makes the log of a device and fills in what x counts. times are
// those of all it sent, from before the period to after it.
func (e *Engine) deliveryLog(ctx context.Context, d *delivery, x *deviceDelivery, dev model.Resource, sent []string, times []time.Time, lateAt map[int64]time.Time, now time.Time) (*deliveryLog, error) {
	l := &deliveryLog{slots: layOut(times, x.every, x.from, x.to, !d.to.Before(now)), loc: d.loc, limit: x.lateAfter, arrived: lateAt, reasons: map[int]string{}}
	n := len(l.got)

	streams := d.spec.Streams
	if len(streams) == 0 || d.eachStream() {
		streams = sent // nil when that is not known: then all there are
	}
	place := map[string]int{}
	add := func(stream string) int {
		place[stream] = len(l.streams)
		l.streams = append(l.streams, stream)
		l.came, l.bad = append(l.came, newBits(n)), append(l.bad, newBits(n))
		return len(l.streams) - 1
	}
	for _, s := range streams {
		if _, twice := place[s]; !twice {
			add(s)
		}
	}
	at := make(map[int64]int, len(times))
	for i, t := range times {
		at[t.UnixMicro()] = l.of[i]
	}
	if err := e.db.EachReading(ctx, dev.ID, streams, x.from, d.to, func(stream string, ts time.Time, bad bool) {
		i, ok := at[ts.UnixMicro()]
		if !ok { // worked out by the server
			i = l.index(ts)
		}
		if !l.has(i) {
			return
		}
		s, ok := place[stream]
		if !ok {
			s = add(stream)
		}
		// Of several in one interval, a good one goes before a bad one.
		if had := l.came[s].has(i); !bad {
			l.bad[s].unset(i)
		} else if !had {
			l.bad[s].set(i)
		}
		l.came[s].set(i)
	}); err != nil {
		return nil, err
	}
	// A sensor that was added in the period counts from its first reading on,
	// but not one that is as old as the device's first message: then the
	// device was silent before, and that counts.
	began := max(0, slices.IndexFunc(l.got, func(t time.Time) bool { return !t.IsZero() }))
	first, err := e.db.FirstReadings(ctx, dev.ID, l.streams)
	if err != nil {
		return nil, err
	}
	for _, s := range l.streams {
		since := 0
		if t, ok := first[s]; ok && t.After(x.from) {
			if i, ok := at[t.UnixMicro()]; ok && i >= 0 {
				since = i
			} else {
				since = max(0, l.index(t))
			}
			if since <= began {
				since = 0
			}
		}
		l.since = append(l.since, min(since, n))
	}
	if err := e.reasons(ctx, dev.ID, l, x.from, d.to); err != nil {
		return nil, err
	}

	// Count it, for the whole period and by day.
	starts := make([]int, len(d.days)+1)
	for i, day := range d.days {
		starts[i] = min(n, max(0, int(math.Ceil(float64(day.from.Sub(l.from))/float64(l.every)))))
	}
	starts[len(d.days)] = n
	row := func(stream string, count func(from, to int) tally) deliveryRow {
		r := deliveryRow{stream: stream, tally: count(0, n)}
		for i := range d.days {
			r.days = append(r.days, count(starts[i], starts[i+1]))
		}
		return r
	}
	ofStream := func(s int) func(from, to int) tally {
		return func(from, to int) tally {
			from = max(from, l.since[s])
			return tally{expected: max(0, to-from), received: l.came[s].in(from, to)}
		}
	}
	messages := row(rowMessages, func(from, to int) (t tally) {
		t.expected = to - from
		for _, at := range l.got[from:to] {
			if !at.IsZero() {
				t.received++
			}
		}
		return t
	})
	messages.extra = l.extra
	readings := deliveryRow{stream: rowReadings, days: make([]tally, len(d.days))}
	var each []deliveryRow
	for s, stream := range l.streams {
		r := row(stream, ofStream(s))
		readings.add(r.tally)
		for i, t := range r.days {
			readings.days[i].add(t)
		}
		x.bad += l.bad[s].in(l.since[s], n)
		each = append(each, r)
	}
	x.causes = map[string]int{}
	for i, at := range l.got {
		if at.IsZero() {
			x.causes[l.entry(i).reason]++
		}
	}
	x.rows = []deliveryRow{messages, readings}
	if len(d.spec.Streams) > 0 {
		x.rows = append(x.rows, each...)
	}
	return l, nil
}

// reasons finds for which message each failure of the device was.
func (e *Engine) reasons(ctx context.Context, id string, l *deliveryLog, from, to time.Time) error {
	all, err := e.db.Failures(ctx, id, from, to)
	if err != nil {
		return err
	}
	next := 0 // the first message after the failure, of those that came
	before := -1
	for _, f := range all {
		for next < len(l.got) && (l.got[next].IsZero() || !l.got[next].After(f.TS)) {
			if !l.got[next].IsZero() {
				before = next
			}
			next++
		}
		i := l.index(f.TS)
		if before >= 0 {
			if d := f.TS.Sub(l.got[before]); d < l.every/2 {
				i = before
			} else {
				i = before + l.steps(d)
			}
		}
		if i = min(i, next); l.has(i) {
			l.reasons[i] = f.Reason
		}
	}
	return nil
}

const (
	statusReceived = "received"
	statusPart     = "incomplete"
	statusLate     = "late"
	statusMissing  = "missing"
)

// entry is what became of one message.
type entry struct {
	due, measured, arrived time.Time
	status, reason         string
	expected, received     int
	missing, bad           []string // streams
}

const notSent = "Not in what the device sent"

// andLate adds to a reason that the message came late as well.
func andLate(reason, late string) string {
	if reason == "" {
		return "C" + late[1:]
	}
	return reason + "; " + late
}

func (l *deliveryLog) entry(i int) entry {
	en := entry{due: l.due(i), measured: l.got[i], status: statusReceived}
	for s, stream := range l.streams {
		if i < l.since[s] {
			continue
		}
		en.expected++
		if !l.came[s].has(i) {
			en.missing = append(en.missing, stream)
			continue
		}
		en.received++
		if l.bad[s].has(i) {
			en.bad = append(en.bad, stream)
		}
	}
	if en.measured.IsZero() {
		en.status, en.reason = statusMissing, cmp.Or(l.reasons[i], "Nothing came from the device")
		return en
	}
	if len(en.missing) > 0 {
		en.status, en.reason = statusPart, cmp.Or(l.reasons[i], notSent)
	}
	if en.arrived = l.arrived[en.measured.UnixMicro()]; en.arrived.Sub(en.measured) > l.limit && !en.arrived.IsZero() {
		en.status = statusLate
		en.reason = andLate(en.reason, "came "+lasting(en.arrived.Sub(en.measured))+" late")
	}
	return en
}

// failure is messages in a row that failed in the same way.
type failure struct {
	timeSpan
	status, reason     string
	messages, readings int      // how many; readings are those that are missing
	streams            []string // that are missing
}

// failures sums up the log by what went wrong, at most so many of them.
func (l *deliveryLog) failures(most int) (out []failure, cut bool) {
	joins := false
	for i := range l.got {
		en := l.entry(i)
		if en.status == statusReceived {
			joins = false
			continue
		}
		reason := en.reason
		if en.status == statusLate {
			reason = andLate("", "came late") // each by another time
			if len(en.missing) > 0 {
				reason = andLate(cmp.Or(l.reasons[i], notSent), "came late")
			}
		}
		if n := len(out) - 1; joins && out[n].status == en.status && out[n].reason == reason && slices.Equal(out[n].streams, en.missing) {
			out[n].to = en.due.Add(l.every)
			out[n].messages++
			out[n].readings += len(en.missing)
			continue
		}
		if len(out) == most {
			return out, true
		}
		out = append(out, failure{timeSpan: timeSpan{en.due, en.due.Add(l.every)}, status: en.status, reason: reason, messages: 1, readings: len(en.missing), streams: en.missing})
		joins = true
	}
	return out, false
}

func (d *delivery) failuresCSV() ([]byte, error) {
	var rows [][]string
	stamp := func(t time.Time) string { return t.In(d.loc).Format(logTimeLayout) }
	for _, x := range d.devices {
		for _, f := range x.failures {
			rows = append(rows, []string{csvSafe(x.name), stamp(f.from), stamp(f.to), f.status, strconv.Itoa(f.messages), strconv.Itoa(f.readings), csvSafe(strings.Join(f.streams, " ")), csvSafe(f.reason)})
		}
		if x.cut {
			rows = append(rows, []string{csvSafe(x.name), "", "", "", "", "", "", "There are more. The full log has them all."})
		}
	}
	return table([]string{"device", "start", "end", "status", "messages", "missing_readings", "streams", "reason"}, rows)
}

// cause is a reason for missing messages, with how many it explains.
type cause struct {
	reason string
	n      int
}

// causes are the reasons, the most frequent first.
func (d *delivery) causes() []cause {
	n := map[string]int{}
	for _, x := range d.devices {
		for reason, messages := range x.causes {
			n[reason] += messages
		}
	}
	all := slices.SortedFunc(maps.Keys(n), func(a, b string) int { return cmp.Or(cmp.Compare(n[b], n[a]), cmp.Compare(a, b)) })
	out := make([]cause, len(all))
	for i, reason := range all {
		out[i] = cause{reason, n[reason]}
	}
	return out
}

// PreviewDelivery is what the screen shows of a delivery report: its text,
// the devices and what failed.
func (e *Engine) PreviewDelivery(ctx context.Context, r store.Report, spec ReportSpec, from, to time.Time) (text string, devices, failures []byte, err error) {
	d, err := e.delivery(ctx, r, spec, from, to)
	if err != nil {
		return "", nil, nil, err
	}
	if devices, err = d.csv(); err != nil {
		return "", nil, nil, err
	}
	failures, err = d.failuresCSV()
	return d.text(), devices, failures, err
}

// WriteDeliveryLog writes the log of all devices of a report as CSV: a line
// for each message that was due, or only for those that failed. Nothing is
// written when it returns an error before it starts.
func (e *Engine) WriteDeliveryLog(ctx context.Context, w io.Writer, r store.Report, spec ReportSpec, from, to time.Time, onlyFailures bool) error {
	d, err := e.delivery(ctx, r, spec, from, to) // tells how often each should send
	if err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"device", "due", "status", "measured", "arrived", "readings_expected", "readings_received", "missing_readings", "bad_readings", "reason"})
	stamp := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.In(d.loc).Format(logTimeLayout)
	}
	for _, x := range d.devices {
		if x.every == 0 {
			continue
		}
		dev, err := e.db.GetResource(ctx, x.id)
		if err != nil {
			return err
		}
		// One at a time, because a month of messages is a lot to hold.
		if x, err = e.deviceDelivery(ctx, d, dev, d.now, x.every, true); err != nil {
			return err
		}
		for i := range x.log.got {
			en := x.log.entry(i)
			if onlyFailures && en.status == statusReceived {
				continue
			}
			if err := cw.Write([]string{csvSafe(x.name), stamp(en.due), en.status, stamp(en.measured), stamp(en.arrived), strconv.Itoa(en.expected), strconv.Itoa(en.received),
				csvSafe(strings.Join(en.missing, " ")), csvSafe(strings.Join(en.bad, " ")), csvSafe(en.reason)}); err != nil {
				return err
			}
		}
		cw.Flush()
	}
	return cw.Error()
}
