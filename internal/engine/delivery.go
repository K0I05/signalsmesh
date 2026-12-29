package engine

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/feeds"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// A delivery report compares the data that devices should have sent with what
// came, and says how long each device worked and how long its data came in
// time. It is meant for contracts that set targets for these.

const (
	reportDelivery = "delivery"
	everyLabel     = "report_every" // on a device: how often it should send
	usualLate      = 15 * time.Minute
	deliveryAtOnce = 4 // devices read at the same time
	maxEvery       = 7 * 24 * time.Hour
	lateLabel      = "late_after"  // on a device: when its data is late
	maxUsual       = 6 * time.Hour // no public source is that slow
	enoughTimes    = 10            // messages of a new device that tell how often it sends
)

// Targets are the least percentages that a contract asks for; 0 is none.
type Targets struct {
	Delivery float64 `json:"delivery,omitempty"`
	Uptime   float64 `json:"uptime,omitempty"`
	Feed     float64 `json:"feed,omitempty"`
}

var spanText = regexp.MustCompile(`^\s*(\d{1,6}(?:\.\d{1,3})?)\s*([smhd])\s*$`)

// parseSpan reads a length of time such as 30s, 5m, 1h or 1d.
func parseSpan(s string) (time.Duration, bool) {
	m := spanText.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.ParseFloat(m[1], 64)
	d := time.Duration(n * float64(map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[m[2]]))
	return d, d >= time.Second && d <= maxEvery
}

// spanName writes a length of time the way parseSpan reads it.
func spanName(d time.Duration) string {
	for _, u := range []struct {
		d time.Duration
		s string
	}{{24 * time.Hour, "d"}, {time.Hour, "h"}, {time.Minute, "m"}} {
		if d >= u.d && d%u.d == 0 {
			return strconv.FormatInt(int64(d/u.d), 10) + u.s
		}
	}
	return strconv.FormatFloat(d.Seconds(), 'f', -1, 64) + "s"
}

func (s ReportSpec) validateDelivery() error {
	if s.Kind != reportDelivery {
		if s.Every != "" || s.DownAfter != "" || s.LateAfter != "" || s.Targets != nil {
			return errors.New("every, downAfter, lateAfter and targets are for reports of the kind delivery")
		}
		return nil
	}
	for _, x := range []struct{ name, text string }{{"every", s.Every}, {"downAfter", s.DownAfter}, {"lateAfter", s.LateAfter}} {
		if _, ok := parseSpan(x.text); x.text != "" && !ok {
			return fmt.Errorf("%s must be like 30s, 5m or 1h, from 1s to 7d", x.name)
		}
	}
	if slices.Contains(s.Streams, everyStream) && len(s.Streams) > 1 {
		return errors.New("streams are names, or only * for each stream that a device sends")
	}
	if d, _ := parseSpan(s.LateAfter); s.LateAfter != "" && d < time.Minute {
		return errors.New("lateAfter must be at least 1m: shorter delays are not recorded")
	}
	if t := s.Targets; t != nil {
		for _, v := range []float64{t.Delivery, t.Uptime, t.Feed} {
			if !(v >= 0 && v <= 100) {
				return errors.New("targets are percentages from 0 to 100")
			}
		}
	}
	return nil
}

// timeSpan is a stretch of time.
type timeSpan struct{ from, to time.Time }

func total(spans []timeSpan) time.Duration {
	var d time.Duration
	for _, s := range spans {
		d += s.to.Sub(s.from)
	}
	return d
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// clamp cuts spans to [from, to) and leaves out what is empty.
func clamp(spans []timeSpan, from, to time.Time) []timeSpan {
	var out []timeSpan
	for _, s := range spans {
		if s = (timeSpan{later(s.from, from), earlier(s.to, to)}); s.from.Before(s.to) {
			out = append(out, s)
		}
	}
	return out
}

// silences returns the stretches without data between times, which are in
// order. A value stands for the time until the next one is due, so a silence
// starts then, and only counts when the values are more than limit apart.
// Nothing is known before from and after to: what is missing there counts.
func silences(times []time.Time, every, limit time.Duration, from, to time.Time) []timeSpan {
	if len(times) == 0 {
		return []timeSpan{{from, to}}
	}
	var out []timeSpan
	if times[0].After(from) {
		out = append(out, timeSpan{from, times[0]}) // the caller looked back far enough
	}
	last := times[0]
	for _, t := range append(slices.Clone(times[1:]), to) {
		if t.Sub(last) > limit {
			out = append(out, timeSpan{last.Add(every), t})
		}
		last = t
	}
	return out
}

// union joins spans that touch.
func union(spans []timeSpan) []timeSpan {
	slices.SortFunc(spans, func(a, b timeSpan) int { return a.from.Compare(b.from) })
	var out []timeSpan
	for _, s := range spans {
		if n := len(out); n > 0 && !s.from.After(out[n-1].to) {
			out[n-1].to = later(out[n-1].to, s.to)
		} else {
			out = append(out, s)
		}
	}
	return out
}

// without returns what of a is not in b. Both are in order without overlaps.
func without(a, b []timeSpan) []timeSpan {
	var out []timeSpan
	for _, s := range a {
		for _, c := range b {
			if !c.to.After(s.from) || !c.from.Before(s.to) {
				continue
			}
			if c.from.After(s.from) {
				out = append(out, timeSpan{s.from, c.from})
			}
			s.from = c.to
			if !s.from.Before(s.to) {
				break
			}
		}
		if s.from.Before(s.to) {
			out = append(out, s)
		}
	}
	return out
}

// everyStream in place of streams means each one that a device sends itself.
const everyStream = "*"

// tally is what should have come and what came. extra is what came besides
// that, so received and missing always add up to expected.
type tally struct{ expected, received, extra int }

func (t tally) missing() int { return t.expected - t.received }

func (t *tally) add(o tally) {
	t.expected += o.expected
	t.received += o.received
	t.extra += o.extra
}

func (t tally) percent() float64 { return percent(float64(t.received), float64(t.expected)) }

// percent is NaN when there is nothing to compare with.
func percent(part, whole float64) float64 {
	if whole <= 0 {
		return math.NaN()
	}
	return 100 * part / whole
}

// showPercent never rounds up, so that 97.996 does not look like 98.
func showPercent(p float64) string {
	if math.IsNaN(p) {
		return ""
	}
	return strconv.FormatFloat(math.Floor(p*100+1e-6)/100, 'f', 2, 64)
}

// deliveryRow is a stream of a device, or all it sent.
type deliveryRow struct {
	stream string // or messages, or readings for all streams together
	tally
	days []tally
}

const (
	rowMessages = "messages"
	rowReadings = "readings"
)

// deviceDelivery is how one device did.
type deviceDelivery struct {
	id, name  string
	every     time.Duration // 0: not known, because it sent next to nothing
	source    string        // where that comes from: label, report, estimate, or others, which it is taken to be like
	starting  bool          // added within a day, with too few messages to tell how often it sends
	to        time.Time     // what was measured later may still be on its way
	lateAfter time.Duration
	public    bool           // read from a public source
	from      time.Time      // later than the period's for a new device
	rows      []deliveryRow  // messages, readings, and streams if the report names some
	bad       int            // of the readings that came, those marked bad
	failures  []failure      // what did not come as it should
	cut       bool           // there are more
	causes    map[string]int // reasons for missing messages, with how many
	late      int
	down      []timeSpan // the device sent nothing
	feedDown  []timeSpan // nothing came in time, for whatever reason
	log       *deliveryLog
}

func (d deviceDelivery) counted(to time.Time) time.Duration {
	if d.starting {
		return 0
	}
	return max(0, to.Sub(d.from))
}

func (d deviceDelivery) uptime(to time.Time) float64 {
	all := d.counted(to)
	return percent(float64(all-total(d.down)), float64(all))
}

func (d deviceDelivery) feed(to time.Time) float64 {
	all := d.counted(to)
	return percent(float64(all-total(d.feedDown)), float64(all))
}

// delivery is the whole report.
type delivery struct {
	name      string
	spec      ReportSpec
	loc       *time.Location
	from, to  time.Time // to is now while the period is not over
	now       time.Time
	devices   []deviceDelivery
	days      []timeSpan
	allDown   []timeSpan // nothing came from any device
	lateSince time.Time  // before that, delays were not recorded
	lateAfter time.Duration
}

func (e *Engine) delivery(ctx context.Context, r store.Report, spec ReportSpec, from, to time.Time) (*delivery, error) {
	now := e.Now()
	loc, err := spec.location()
	if err != nil {
		return nil, err
	}
	d := &delivery{name: r.Name, spec: spec, loc: loc, from: from, to: earlier(to, now), now: now, lateAfter: usualLate}
	if late, ok := parseSpan(spec.LateAfter); ok {
		d.lateAfter = late
	}
	if d.lateSince, err = e.db.LateSince(ctx); err != nil {
		return nil, err
	}
	for a := from.In(loc); a.Before(d.to); {
		b := time.Date(a.Year(), a.Month(), a.Day()+1, 0, 0, 0, 0, loc)
		d.days = append(d.days, timeSpan{a, earlier(b, d.to)})
		a = b
	}
	all, err := e.sources(ctx, r.WorkspaceID, spec.DeviceID, spec.Labels)
	if err != nil {
		return nil, err
	}
	devs := slices.DeleteFunc(all, func(x model.Resource) bool { return x.Kind != model.KindDevice })
	d.devices = make([]deviceDelivery, len(devs))
	if err := each(len(devs), func(i int) (err error) {
		d.devices[i], err = e.deviceDelivery(ctx, d, devs[i], now, 0, false)
		return err
	}); err != nil {
		return nil, err
	}
	// One that sent next to nothing would otherwise be left out of the total,
	// so it is taken to be like the others. Not if it has only just started:
	// it may well send less often than they do.
	if every := usual(d.devices); every > 0 {
		if err := each(len(devs), func(i int) (err error) {
			if x := d.devices[i]; x.every == 0 && !x.starting {
				d.devices[i], err = e.deviceDelivery(ctx, d, devs[i], now, every, false)
			}
			return err
		}); err != nil {
			return nil, err
		}
	}
	d.allDown = allDown(d.devices, d.to)
	return d, nil
}

// each runs fn for 0 to n-1, some at the same time.
func each(n int, fn func(i int) error) error {
	errs := make([]error, n)
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(n, deliveryAtOnce) {
		wg.Go(func() {
			for i := range next {
				errs[i] = fn(i)
			}
		})
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
	return errors.Join(errs...)
}

// usual is the middle one of how often the devices send, 0 if that is not
// known of any.
func usual(devices []deviceDelivery) time.Duration {
	var all []time.Duration
	for _, x := range devices {
		if x.every > 0 {
			all = append(all, x.every)
		}
	}
	if len(all) == 0 {
		return 0
	}
	slices.Sort(all)
	return all[len(all)/2]
}

// typical is the middle of the distances between times, in whole seconds.
func typical(times []time.Time) time.Duration {
	if len(times) < 3 {
		return 0
	}
	steps := make([]time.Duration, 0, len(times)-1)
	for i, t := range times[1:] {
		steps = append(steps, t.Sub(times[i]))
	}
	slices.Sort(steps)
	return max(time.Second, steps[len(steps)/2].Round(time.Second))
}

// usualDelay is the middle of how long the data of a device took to arrive.
func usualDelay(times []time.Time, arrived map[int64]time.Time) time.Duration {
	if len(times) == 0 {
		return 0
	}
	all := make([]time.Duration, 0, len(times))
	for _, t := range times {
		d := time.Duration(0)
		if at, late := arrived[t.UnixMicro()]; late {
			d = at.Sub(t)
		}
		all = append(all, d)
	}
	slices.Sort(all)
	return min(all[len(all)/2], maxUsual)
}

// deviceDelivery works out how one device did. others is how often others send,
// for one of which nothing tells; 0 for not known. The log is kept if asked for.
func (e *Engine) deviceDelivery(ctx context.Context, d *delivery, dev model.Resource, now time.Time, others time.Duration, keepLog bool) (deviceDelivery, error) {
	x := deviceDelivery{id: dev.ID, name: dev.Name, from: d.from}
	sent, err := e.db.SentStreams(ctx, dev.ID)
	if err != nil {
		return x, err
	}
	look := time.Duration(0) // how often a public station is read
	if feed, err := e.db.Feed(ctx, dev.ID); err == nil {
		x.public = true
		if source := feeds.Get(feed.Source); source != nil {
			look = time.Duration(source.Every) * time.Second
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return x, err
	}
	known := 0 // times that the estimate is made from
	if every, ok := parseSpan(dev.Labels[everyLabel]); ok {
		x.every, x.source = every, "label"
	} else if every, ok := parseSpan(d.spec.Every); ok {
		x.every, x.source = every, "report"
	} else if others > 0 {
		x.every, x.source = others, "others"
	} else {
		streams := sent
		if len(d.spec.Streams) > 0 && !d.eachStream() {
			streams = d.spec.Streams
		}
		busiest, err := e.db.BusiestStream(ctx, dev.ID, streams, d.from, d.to)
		if err != nil {
			return x, err
		}
		if busiest != "" {
			times, err := e.db.SampleTimes(ctx, dev.ID, []string{busiest}, d.from, d.to)
			if err != nil {
				return x, err
			}
			x.every, x.source, known = typical(times), "estimate", len(times)
		}
		if x.every == 0 { // too little in the period, but maybe before
			times, err := e.db.LastTimes(ctx, dev.ID, streams, d.to, 50)
			if err != nil {
				return x, err
			}
			x.every, x.source, known = typical(times), "estimate", len(times)
		}
		// The first few of a new device can be anything.
		x.starting = known > 0 && known < enoughTimes && d.to.Sub(dev.CreatedAt) < 24*time.Hour
		if x.every == 0 || x.starting {
			x.every, x.source = 0, ""
		} else if look > x.every {
			x.every = look // what comes between two looks is never seen
		}
	}
	every := cmp.Or(x.every, time.Hour) // only to tell when it was silent
	limit := 3 * every
	if down, ok := parseSpan(d.spec.DownAfter); ok {
		limit = max(down, every*3/2) // or it would be down between any two values
	}

	// Look a little beyond the period, to see whether the first and the last
	// silence are longer than they seem.
	until := earlier(d.to.Add(limit), later(now, d.to))
	times, err := e.db.SampleTimes(ctx, dev.ID, sent, d.from.Add(-limit), until)
	if err != nil {
		return x, err
	}
	lateAt, err := e.db.LateSamples(ctx, dev.ID, d.from.Add(-limit), until)
	if err != nil {
		return x, err
	}
	// A new device counts from its first data on.
	if dev.CreatedAt.After(d.from) {
		if x.from = earlier(dev.CreatedAt, d.to); len(times) > 0 {
			x.from = later(d.from, times[0])
		}
	}

	// Public stations are published some time after they measure, and read
	// some time after that. That is as it should be; what takes longer than
	// it usually does is late.
	x.lateAfter = d.lateAfter
	usual := time.Duration(0)
	if after, ok := parseSpan(dev.Labels[lateLabel]); ok && after >= time.Minute {
		x.lateAfter = after
	} else if x.public {
		usual = usualDelay(times, lateAt)
		x.lateAfter += usual
	}
	// Nor is what is still on its way missing.
	x.to = d.to
	if usual > 0 && !d.to.Before(now) {
		x.to = later(d.to.Add(-usual), x.from)
		if n := len(times); n > 0 {
			x.to = earlier(d.to, later(x.to, times[n-1].Add(time.Microsecond)))
		}
		until = x.to
	}

	x.down = clamp(silences(times, every, limit, x.from, until), x.from, d.to)
	inTime := make([]time.Time, 0, len(times))
	for _, t := range times {
		at, late := lateAt[t.UnixMicro()]
		switch {
		case !late:
			inTime = append(inTime, t)
		case at.Sub(t) <= x.lateAfter:
			inTime = append(inTime, later(t, at.Add(-usual)))
		case !t.Before(x.from) && t.Before(d.to):
			x.late++
		}
	}
	slices.SortFunc(inTime, time.Time.Compare)
	x.feedDown = union(append(clamp(silences(inTime, every, limit, x.from, until), x.from, d.to), x.down...))

	if x.starting {
		x.down, x.feedDown, x.late = nil, nil, 0
	}
	if x.every == 0 {
		x.rows = append(x.rows, deliveryRow{stream: rowMessages, days: make([]tally, len(d.days))}, deliveryRow{stream: rowReadings, days: make([]tally, len(d.days))})
		return x, nil
	}
	l, err := e.deliveryLog(ctx, d, &x, dev, sent, times, lateAt, now)
	if err != nil {
		return x, err
	}
	x.failures, x.cut = l.failures(mostFailures)
	if keepLog {
		x.log = l
	}
	return x, nil
}

// allDown returns when nothing came in time from any of the devices.
func allDown(devices []deviceDelivery, to time.Time) []timeSpan {
	devices = slices.DeleteFunc(slices.Clone(devices), func(x deviceDelivery) bool { return x.starting })
	if len(devices) == 0 {
		return nil
	}
	first := to
	for _, x := range devices {
		first = earlier(first, x.from)
	}
	// Up is what is left when nothing else is: take away from the whole time
	// what each device was up.
	quiet := []timeSpan{{first, to}}
	for _, x := range devices {
		quiet = without(quiet, without([]timeSpan{{x.from, to}}, x.feedDown))
	}
	return clamp(quiet, first, to)
}

// outage is a line of the list of outages.
type outage struct {
	device string
	timeSpan
	what string
}

const (
	whatSilent = "No data from the device"
	whatLate   = "Data came late"
)

func (d *delivery) outages() []outage {
	var out []outage
	for _, x := range d.devices {
		for _, s := range x.down {
			out = append(out, outage{x.name, s, whatSilent})
		}
		for _, s := range without(x.feedDown, x.down) {
			out = append(out, outage{x.name, s, whatLate})
		}
	}
	slices.SortStableFunc(out, func(a, b outage) int { return a.from.Compare(b.from) })
	return out
}

// sum adds up all devices.
func (d *delivery) sum() (messages, readings tally, bad int, uptime, feed float64) {
	var counted, up, fed float64
	for _, x := range d.devices {
		messages.add(x.rows[0].tally)
		readings.add(x.rows[1].tally)
		bad += x.bad
		all := x.counted(d.to)
		counted += float64(all)
		up += float64(all - total(x.down))
		fed += float64(all - total(x.feedDown))
	}
	return messages, readings, bad, percent(up, counted), percent(fed, counted)
}

func (d *delivery) eachStream() bool { return slices.Contains(d.spec.Streams, everyStream) }

func (d *delivery) targets() Targets {
	if d.spec.Targets == nil {
		return Targets{}
	}
	return *d.spec.Targets
}

// below tells whether a percentage misses its target.
func below(p, target float64) bool { return target > 0 && p < target }

// misses names the targets that a device misses.
func (d *delivery) misses(x deviceDelivery) []string {
	t := d.targets()
	var out []string
	if slices.ContainsFunc(x.rows, func(r deliveryRow) bool { return below(r.percent(), t.Delivery) }) {
		out = append(out, "delivery")
	}
	if below(x.uptime(d.to), t.Uptime) {
		out = append(out, "uptime")
	}
	if below(x.feed(d.to), t.Feed) {
		out = append(out, "feed")
	}
	return out
}

// facts are the lines that sum up the report, as pairs of a name and a value.
func (d *delivery) facts() [][2]string {
	messages, readings, bad, uptime, feed := d.sum()
	t := d.targets()
	show := func(p, target float64) string {
		if math.IsNaN(p) {
			return "not known"
		}
		s := showPercent(p) + " %"
		if below(p, target) {
			s += fmt.Sprintf(", below the target of %s %%", short(target))
		} else if target > 0 {
			s += fmt.Sprintf(", target of %s %% met", short(target))
		}
		return s
	}
	count := func(t tally) string {
		return fmt.Sprintf("%s expected, %s received, %s missing", thousands(t.expected), thousands(t.received), thousands(t.missing()))
	}
	came := count(readings)
	if bad > 0 {
		came += fmt.Sprintf(" (%s of the received marked bad)", thousands(bad))
	}
	out := [][2]string{
		{"Messages delivered", show(messages.percent(), t.Delivery)},
		{"Messages", count(messages)},
		{"Readings delivered", show(readings.percent(), t.Delivery)},
		{"Sensor readings", came},
		{"Data feed in time", show(feed, t.Feed)},
		{"Device uptime", show(uptime, t.Uptime)},
	}
	if len(d.devices) > 1 {
		out = append(out, [2]string{"Feed down for all devices", lasting(total(d.allDown))})
	}
	missed := 0
	for _, x := range d.devices {
		if len(d.misses(x)) > 0 {
			missed++
		}
	}
	devices := strconv.Itoa(len(d.devices))
	if d.spec.Targets != nil {
		devices += fmt.Sprintf(", %d below a target", missed)
	}
	return append(out, [2]string{"Devices", devices})
}

// notes says what limits the figures.
func (d *delivery) notes() []string {
	var out []string
	estimated, unknown := 0, 0
	for _, x := range d.devices {
		switch x.source {
		case "":
			unknown++
		case "estimate", "others":
			estimated++
		}
	}
	if estimated > 0 {
		out = append(out, fmt.Sprintf("How often %s should send is not set, so it was estimated from the data, or from other devices for one without data. Set it in the report, or with the label %s.", devicesWord(estimated), everyLabel))
	}
	if unknown > 0 {
		out = append(out, fmt.Sprintf("Expected data is not known for %s, which sent next to nothing yet. Set how often it should send, in the report or with the label %s.", devicesWord(unknown), everyLabel))
	}
	if public := slices.IndexFunc(d.devices, func(x deviceDelivery) bool { return x.public }); public >= 0 {
		out = append(out, "Public stations are published with a delay. For them, late is what took longer than it usually does.")
	}
	if d.lateSince.After(d.from) {
		out = append(out, "Late data has only been recorded since "+d.lateSince.In(d.loc).Format(windTimeLayout)+". Before that, all data counts as in time.")
	}
	if len(d.devices) == 0 {
		out = append(out, "No device has these labels.")
	}
	return out
}

func devicesWord(n int) string {
	if n == 1 {
		return "1 device"
	}
	return strconv.Itoa(n) + " devices"
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func (d *delivery) local(t time.Time) string { return t.In(d.loc).Format(windTimeLayout) }

// text is the email.
func (d *delivery) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\nPeriod: %s to %s (%s)\n", d.name, d.local(d.from), d.local(d.to), d.loc)
	for _, f := range d.facts() {
		fmt.Fprintf(&b, "%s: %s\n", f[0], f[1])
	}
	if causes := d.causes(); len(causes) > 0 {
		b.WriteString("\nWhy messages are missing:\n")
		for i, c := range causes {
			if i == 10 {
				fmt.Fprintf(&b, "- and %d more reasons\n", len(causes)-i)
				break
			}
			fmt.Fprintf(&b, "- %s: %s\n", c.reason, thousands(c.n))
		}
	}
	const most = 20
	n := 0
	for _, x := range d.devices {
		m := d.misses(x)
		if len(m) == 0 {
			continue
		}
		if n++; n == 1 {
			b.WriteString("\nBelow a target:\n")
		}
		if n <= most {
			fmt.Fprintf(&b, "- %s: %s\n", x.name, strings.Join(m, ", "))
		}
	}
	if n > most {
		fmt.Fprintf(&b, "- and %d more\n", n-most)
	}
	out := d.outages()
	slices.SortStableFunc(out, func(a, b outage) int { return cmp.Compare(b.to.Sub(b.from), a.to.Sub(a.from)) })
	if len(out) > 0 {
		fmt.Fprintf(&b, "\nOutages: %d. The longest:\n", len(out))
	}
	for i, o := range out {
		if i == 10 {
			break
		}
		fmt.Fprintf(&b, "- %s: %s to %s, %s. %s\n", o.device, d.local(o.from), d.local(o.to), lasting(o.to.Sub(o.from)), o.what)
	}
	for _, n := range d.notes() {
		b.WriteString("\n" + n + "\n")
	}
	return b.String()
}

func table(head []string, rows [][]string) ([]byte, error) {
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	_ = cw.Write(head)
	_ = cw.WriteAll(rows)
	cw.Flush()
	return buf.Bytes(), cw.Error()
}

func minutes(d time.Duration) string {
	return strconv.FormatInt(int64(d.Round(time.Minute)/time.Minute), 10)
}

// csv has a line for each device, or for each of its streams.
func (d *delivery) csv() ([]byte, error) {
	var rows [][]string
	for _, x := range d.devices {
		longest := time.Duration(0)
		for _, s := range x.down {
			longest = max(longest, s.to.Sub(s.from))
		}
		every := ""
		if x.every > 0 {
			every = spanName(x.every)
		}
		for _, r := range x.rows {
			points := []string{"", "", "", "", ""}
			if x.every > 0 {
				points = []string{strconv.Itoa(r.expected), strconv.Itoa(r.received), strconv.Itoa(r.missing()), showPercent(r.percent()), strconv.Itoa(r.extra)}
			}
			row := append([]string{csvSafe(x.name), r.stream, every, x.source}, points...)
			rows = append(rows, append(row, strconv.Itoa(x.late), showPercent(x.feed(d.to)), showPercent(x.uptime(d.to)),
				strconv.Itoa(len(x.down)), minutes(total(x.down)), minutes(longest), d.local(x.from), strings.Join(d.misses(x), " ")))
		}
	}
	return table([]string{"device", "stream", "every", "every_from", "expected", "received", "missing", "delivery_percent", "extra", "late",
		"feed_percent", "uptime_percent", "outages", "down_minutes", "longest_down_minutes", "counted_from", "below_target"}, rows)
}

func (d *delivery) outagesCSV() ([]byte, error) {
	var rows [][]string
	for _, o := range d.outages() {
		rows = append(rows, []string{csvSafe(o.device), d.local(o.from), d.local(o.to), minutes(o.to.Sub(o.from)), o.what})
	}
	return table([]string{"device", "start", "end", "minutes", "what"}, rows)
}

// day adds up the messages of all devices for one day.
func (d *delivery) day(i int) tally {
	var t tally
	for _, x := range d.devices {
		t.add(x.rows[0].days[i])
	}
	return t
}

func (d *delivery) daysCSV() ([]byte, error) {
	var rows [][]string
	for i, day := range d.days {
		date := day.from.In(d.loc).Format("2006-01-02")
		for _, x := range d.devices {
			for _, r := range x.rows {
				if t := r.days[i]; t.expected > 0 {
					rows = append(rows, []string{date, csvSafe(x.name), r.stream, strconv.Itoa(t.expected), strconv.Itoa(t.received), strconv.Itoa(t.missing()), showPercent(t.percent())})
				}
			}
		}
	}
	return table([]string{"day", "device", "stream", "expected", "received", "missing", "delivery_percent"}, rows)
}

// files are the attachments of the email.
func (d *delivery) files(name string) ([]Attachment, error) {
	var out []Attachment
	if d.spec.Format != "pdf" {
		for _, f := range []struct {
			end  string
			make func() ([]byte, error)
		}{{"", d.csv}, {"-outages", d.outagesCSV}, {"-failures", d.failuresCSV}, {"-days", d.daysCSV}} {
			b, err := f.make()
			if err != nil {
				return nil, err
			}
			out = append(out, Attachment{Name: name + f.end + ".csv", ContentType: "text/csv; charset=utf-8", Data: b})
		}
	}
	if d.spec.Format == "pdf" || d.spec.Format == "both" {
		out = append(out, Attachment{Name: name + ".pdf", ContentType: "application/pdf", Data: d.pdf()})
	}
	return out, nil
}
