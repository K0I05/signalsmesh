package engine

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/pdf"
	"github.com/K0I05/signalsmesh/internal/quality"
	"github.com/K0I05/signalsmesh/internal/store"
)

// A wind report is the log of the edge node's wind warnings (windWarnings in
// smedge): their events, the times without all of the stations, and what was
// measured and shown in every period.

const (
	reportWind     = "wind"
	windCSVNote    = "\nThe attached CSV files have every period, and the events.\n"
	windStations   = 8
	windTimeLayout = "2006-01-02 15:04"
	windStation    = "station%d."
)

// windRow is one period of a wind warning.
type windRow struct {
	ts     time.Time
	values map[string]any
}

func (r windRow) num(stream string) (float64, bool) {
	v, ok := r.values[stream].(float64)
	return v, ok
}
func (r windRow) on(stream string) bool { v, _ := r.num(stream); return v != 0 }
func (r windRow) text(stream string) string {
	switch v := r.values[stream].(type) {
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case string:
		return v
	}
	return ""
}

// windSpan is a stretch of time: an event, or something that was wrong.
type windSpan struct {
	from, to time.Time
	what     string // of a fault
	max      string // of an event, with the next
	stations string
	result   string
}

func (s windSpan) minutes() int { return int(s.to.Sub(s.from).Round(time.Minute) / time.Minute) }

// windLog is what one wind warning did in the time of the report.
type windLog struct {
	name     string
	stations []string
	rows     []windRow
	events   []windSpan // by start
	faults   []windSpan
	every    time.Duration
}

func (e *Engine) windLogs(ctx context.Context, r store.Report, spec ReportSpec, from, to time.Time) ([]windLog, error) {
	devs, err := e.sources(ctx, r.WorkspaceID, spec.DeviceID, spec.Labels)
	if err != nil {
		return nil, err
	}
	var out []windLog
	for _, d := range devs {
		if d.Kind != model.KindDevice {
			continue
		}
		l, err := e.windLog(ctx, d, from, to)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

func (e *Engine) windLog(ctx context.Context, d model.Resource, from, to time.Time) (windLog, error) {
	l := windLog{name: d.Name}
	at := map[int64]*windRow{}
	read := func(stream string) (bool, error) {
		pts, err := e.db.Points(ctx, d.ID, stream, from, to, store.MaxRawPoints)
		for _, p := range pts {
			if p.Mark != nil && *p.Mark == quality.Bad {
				continue
			}
			k := p.TS.UnixMicro()
			if at[k] == nil {
				at[k] = &windRow{ts: p.TS, values: map[string]any{}}
			}
			at[k].values[stream] = p.Value
		}
		return len(pts) > 0, err
	}
	for _, stream := range []string{"wind_state", "gust", "governing_station", "threshold", "high_wind", "degraded", "system_error", "display", "beacons_on",
		"event.start", "event.minutes", "event.max_gust", "event.stations", "event.result"} {
		if _, err := read(stream); err != nil {
			return l, err
		}
	}
	for n := 1; n <= windStations; n++ {
		s := fmt.Sprintf(windStation, n)
		found, err := read(s + "name")
		if err != nil {
			return l, err
		}
		if !found {
			break
		}
		for _, stream := range []string{"gust", "direction", "valid", "enabled", "reason"} {
			if _, err := read(s + stream); err != nil {
				return l, err
			}
		}
		l.stations = append(l.stations, "")
	}
	// Other rows are commands and such, not periods.
	for _, r := range at {
		if _, ok := r.values["wind_state"]; ok {
			l.rows = append(l.rows, *r)
		}
	}
	slices.SortFunc(l.rows, func(a, b windRow) int { return a.ts.Compare(b.ts) })
	if len(l.rows) == 0 {
		return l, nil
	}
	last := l.rows[len(l.rows)-1]
	var steps []time.Duration
	for i, r := range l.rows[1:] {
		steps = append(steps, r.ts.Sub(l.rows[i].ts))
	}
	if l.every = 5 * time.Minute; len(steps) > 0 {
		slices.Sort(steps)
		l.every = steps[len(steps)/2]
	}
	for i := range l.stations {
		for _, r := range l.rows { // the last name it had
			if s := r.text(fmt.Sprintf(windStation, i+1) + "name"); s != "" {
				l.stations[i] = s
			}
		}
	}

	for _, r := range l.rows {
		start, err := time.Parse(time.RFC3339, r.text("event.start"))
		if err != nil {
			continue
		}
		minutes, _ := r.num("event.minutes")
		l.events = append(l.events, windSpan{from: start, to: start.Add(time.Duration(minutes * float64(time.Minute))), max: r.text("event.max_gust"),
			stations: r.text("event.stations"), result: r.text("event.result")})
	}
	if last.on("high_wind") {
		// Not over yet: what is known of it is in the periods.
		s := windSpan{from: last.ts, to: earlier(last.ts.Add(l.every), to), result: "still going on at the end"}
		top := 0.0
		var by []string
		for i := len(l.rows) - 1; i >= 0 && l.rows[i].on("high_wind"); i-- {
			r := l.rows[i]
			if s.from = r.ts; r.text("event.start") != "" {
				break // another one ended and this began in the same period
			}
		}
		for _, r := range l.rows {
			g, ok := r.num("gust")
			if limit, _ := r.num("threshold"); r.ts.Before(s.from) || !ok {
				continue
			} else if top = max(top, g); g >= limit {
				if n := r.text("governing_station"); !slices.Contains(by, n) {
					by = append(by, n)
				}
			}
		}
		s.max, s.stations = strconv.FormatFloat(top, 'f', -1, 64), strings.Join(by, ", ")
		l.events = append(l.events, s)
	}

	// What was wrong, in stretches of periods with the same trouble.
	key := ""
	for i, r := range l.rows {
		if i > 0 {
			if gap := r.ts.Sub(l.rows[i-1].ts); gap > 2*l.every {
				from := l.rows[i-1].ts.Add(l.every)
				l.faults = append(l.faults, windSpan{from: from, to: r.ts, what: "Nothing recorded: the edge node did not run"})
				key = ""
			}
		}
		now, what := l.trouble(r)
		if now != "" && now == key {
			l.faults[len(l.faults)-1].to = earlier(r.ts.Add(l.every), to)
		} else if now != "" {
			l.faults = append(l.faults, windSpan{from: r.ts, to: earlier(r.ts.Add(l.every), to), what: what})
		}
		key = now
	}
	return l, nil
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// trouble says what is wrong in a period. key is the same as long as the same
// stations are missing, though their reasons may differ.
func (l *windLog) trouble(r windRow) (key, what string) {
	if !r.on("degraded") && !r.on("system_error") {
		return "", ""
	}
	var names, reasons []string
	for i := range l.stations {
		s := fmt.Sprintf(windStation, i+1)
		name := r.text(s + "name") // the settings may have changed since
		if r.on(s+"enabled") && !r.on(s+"valid") {
			names, reasons = append(names, name), append(reasons, name+": "+r.text(s+"reason"))
		}
	}
	kind := "One station less"
	if r.on("system_error") {
		kind = "No valid station"
	} else if len(names) > 1 {
		kind = fmt.Sprintf("%d stations less", len(names))
	}
	return kind + strings.Join(names, ","), kind + ". " + strings.Join(reasons, "; ")
}

// totals sums up a log for people.
func (l *windLog) totals() string {
	if len(l.rows) == 0 {
		return "no periods recorded"
	}
	flashing, degraded, failed, top, topAt := 0, 0, 0, -1.0, windRow{}
	for _, r := range l.rows {
		if r.on("beacons_on") {
			flashing++
		}
		if r.on("degraded") {
			degraded++
		}
		if r.on("system_error") {
			failed++
		}
		if g, ok := r.num("gust"); ok && g > top {
			top, topAt = g, r
		}
	}
	span := func(n int) string { return lasting(time.Duration(n) * l.every) }
	s := fmt.Sprintf("%d high wind events, beacons on for %s, %s with fewer stations, %s without any", len(l.events), span(flashing), span(degraded), span(failed))
	if top >= 0 {
		s += fmt.Sprintf(", highest gust %.0f km/h (%s)", top, topAt.text("governing_station"))
	}
	return s
}

func lasting(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	if m < 60 {
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}

// buildWindReport returns the email text and a CSV with every period.
func (e *Engine) buildWindReport(ctx context.Context, r store.Report, spec ReportSpec, from, to time.Time) (string, []byte, error) {
	logs, err := e.windLogs(ctx, r, spec, from, to)
	if err != nil {
		return "", nil, err
	}
	loc, _ := spec.location()
	local := func(t time.Time) string { return t.In(loc).Format(windTimeLayout) }
	most := 0
	for _, l := range logs {
		most = max(most, len(l.stations))
	}
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	head := []string{"device", "time", "state", "event", "gust_kmh", "governing_station", "signs_show", "beacons_on"}
	for n := 1; n <= most; n++ {
		s := fmt.Sprintf("station%d_", n)
		head = append(head, s+"name", s+"gust_kmh", s+"direction", s+"valid", s+"reason")
	}
	_ = cw.Write(head)
	yes := func(on bool) string {
		if on {
			return "yes"
		}
		return "no"
	}
	var text strings.Builder
	fmt.Fprintf(&text, "%s\n\nPeriod: %s to %s (%s)\n", r.Name, local(from), local(to), loc)
	for _, l := range logs {
		for _, p := range l.rows {
			row := []string{csvSafe(l.name), local(p.ts), p.text("wind_state"), yes(p.on("high_wind")), p.text("gust"), csvSafe(p.text("governing_station")),
				csvSafe(strings.TrimSpace(p.text("display"))), yes(p.on("beacons_on"))}
			for n := range most {
				s := fmt.Sprintf(windStation, n+1)
				if n >= len(l.stations) {
					row = append(row, "", "", "", "", "")
					continue
				}
				row = append(row, csvSafe(p.text(s+"name")), p.text(s+"gust"), p.text(s+"direction"), yes(p.on(s+"valid")), csvSafe(p.text(s+"reason")))
			}
			_ = cw.Write(row)
		}
		fmt.Fprintf(&text, "\n%s: %s.\n", l.name, l.totals())
		for _, s := range l.events {
			fmt.Fprintf(&text, "- %s to %s, %s: up to %s km/h (%s), %s\n", local(s.from), local(s.to), lasting(s.to.Sub(s.from)), s.max, s.stations, s.result)
		}
		if len(l.faults) > 0 {
			text.WriteString("Faults:\n")
		}
		for _, s := range l.faults {
			fmt.Fprintf(&text, "- %s to %s, %s: %s\n", local(s.from), local(s.to), lasting(s.to.Sub(s.from)), s.what)
		}
	}
	if len(logs) == 0 {
		text.WriteString("\nNo wind warning has these labels.\n")
	}
	text.WriteString(windCSVNote)
	cw.Flush()
	return text.String(), buf.Bytes(), cw.Error()
}

// windEventsCSV lists the events and the faults.
func (e *Engine) windEventsCSV(ctx context.Context, r store.Report, spec ReportSpec, from, to time.Time) ([]byte, error) {
	logs, err := e.windLogs(ctx, r, spec, from, to)
	if err != nil {
		return nil, err
	}
	loc, _ := spec.location()
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	_ = cw.Write([]string{"device", "kind", "start", "end", "minutes", "max_gust_kmh", "stations", "result"})
	for _, l := range logs {
		for _, s := range l.events {
			_ = cw.Write([]string{csvSafe(l.name), "high wind", s.from.In(loc).Format(windTimeLayout), s.to.In(loc).Format(windTimeLayout), strconv.Itoa(s.minutes()), s.max, csvSafe(s.stations), csvSafe(s.result)})
		}
		for _, s := range l.faults {
			_ = cw.Write([]string{csvSafe(l.name), "fault", s.from.In(loc).Format(windTimeLayout), s.to.In(loc).Format(windTimeLayout), strconv.Itoa(s.minutes()), "", "", csvSafe(s.what)})
		}
	}
	cw.Flush()
	return buf.Bytes(), cw.Error()
}

// windColors tell the stations apart in the charts.
var windColors = [windStations][3]int{{38, 128, 194}, {186, 85, 14}, {16, 122, 87}, {128, 72, 176}, {90, 100, 110}, {170, 40, 90}, {60, 60, 160}, {110, 110, 20}}

// buildWindPDF has the events, the faults, and the gusts of every station with
// the events shaded.
func (e *Engine) buildWindPDF(ctx context.Context, r store.Report, spec ReportSpec, from, to time.Time) ([]byte, error) {
	logs, err := e.windLogs(ctx, r, spec, from, to)
	if err != nil {
		return nil, err
	}
	loc, _ := spec.location()
	title := spec.Title
	if title == "" {
		title = r.Name
	}
	const margin, chartH = 40.0, 130.0
	const width = pdf.Width - 2*margin
	doc := pdf.New(title)
	page := doc.AddPage()
	y := header(page, title, fmt.Sprintf("%s to %s (%s)", from.In(loc).Format("2 Jan 2006 15:04"), to.In(loc).Format("2 Jan 2006 15:04"), loc))
	room := func(h float64) {
		if y+h > pdf.Height-40 {
			page, y = doc.AddPage(), 50
		}
	}
	table := func(title, none string, xs []float64, heads []string, rows [][]string) {
		room(50)
		page.Fill(31, 41, 51)
		page.Text(margin, y, 11, true, title)
		y += 17
		if len(rows) == 0 {
			page.Fill(98, 125, 152)
			page.Text(margin, y, 9, false, none)
			y += 22
			return
		}
		cells := func(row []string, bold bool) {
			for i, s := range row {
				end := margin + width
				if i+1 < len(xs) {
					end = xs[i+1] - 6
				}
				page.Text(xs[i], y, 8.5, bold, pdf.Fit(s, 8.5, end-xs[i], bold))
			}
		}
		top := func() {
			page.Fill(240, 244, 248)
			page.Rect(margin-4, y-12, width+8, 17, true)
			page.Fill(72, 101, 129)
			cells(heads, true)
			y += 18
		}
		top()
		for _, row := range rows {
			if y > pdf.Height-50 {
				page, y = doc.AddPage(), 50
				top()
			}
			page.Fill(31, 41, 51)
			cells(row, false)
			y += 15
		}
		y += 10
	}
	stamp := func(t time.Time) string { return t.In(loc).Format("2 Jan 15:04") }
	for _, l := range logs {
		room(80)
		page.Fill(31, 41, 51)
		page.Text(margin, y, 13, true, pdf.Fit(l.name, 13, width, true))
		y += 16
		for _, s := range strings.Split(l.totals(), ", ") {
			page.Text(margin, y, 9, false, strings.ToUpper(s[:1])+s[1:])
			y += 13
		}
		y += 10
		var events, faults [][]string
		for _, s := range l.events {
			events = append(events, []string{stamp(s.from), stamp(s.to), lasting(s.to.Sub(s.from)), s.max + " km/h", s.stations, s.result})
		}
		for _, s := range l.faults {
			faults = append(faults, []string{stamp(s.from), stamp(s.to), lasting(s.to.Sub(s.from)), s.what})
		}
		table("High wind events", "None in this period.", []float64{margin, 110, 180, 245, 305, 420}, []string{"Start", "End", "Duration", "Highest gust", "Stations over the limit", "End of the event"}, events)
		table("Faults", "None in this period.", []float64{margin, 110, 180, 245}, []string{"Start", "End", "Duration", "What"}, faults)
		if len(l.rows) == 0 {
			continue
		}
		room(chartH + 60)
		page.Fill(31, 41, 51)
		page.Text(margin, y, 11, true, "Gusts of the stations, km/h")
		y += 14
		x := margin
		for i, name := range l.stations {
			c := windColors[i%windStations]
			page.Fill(c[0], c[1], c[2])
			page.Rect(x, y-6, 12, 3, true)
			page.Fill(72, 101, 129)
			label := pdf.Fit(name, 8, 90, false)
			page.Text(x+16, y-2, 8, false, label)
			x += 16 + pdf.TextWidth(label, 8, false) + 14
		}
		page.Fill(253, 228, 200)
		page.Rect(x, y-9, 12, 8, true)
		page.Fill(72, 101, 129)
		page.Text(x+16, y-2, 8, false, "high wind event")
		x += 16 + pdf.TextWidth("high wind event", 8, false) + 14
		page.Stroke(200, 50, 50)
		page.Line(x, y-5, x+12, y-5, 0.8)
		page.Text(x+16, y-2, 8, false, "limit")
		y += 8
		// A month in one chart would hide the events: one for each week.
		for a := from; a.Before(to); a = a.In(loc).AddDate(0, 0, 7) {
			b := earlier(a.In(loc).AddDate(0, 0, 7), to)
			room(chartH + 24)
			l.chart(page, margin, y, width, chartH, a, b, loc)
			y += chartH + 24
		}
	}
	if len(logs) == 0 {
		page.Fill(98, 125, 152)
		page.Text(margin, y, 9, false, "No wind warning has these labels.")
	}
	return doc.Bytes(), nil
}

// chart draws the gusts of [from, to).
func (l *windLog) chart(p *pdf.Page, x, y, w, h float64, from, to time.Time, loc *time.Location) {
	left, plotW, plotH := x+24, w-24, h-14
	limit, top := 0.0, 0.0
	for _, r := range l.rows { // the same scale in every chart
		if v, ok := r.num("threshold"); ok {
			limit = v
		}
		for i := range l.stations {
			if v, ok := r.num(fmt.Sprintf(windStation, i+1) + "gust"); ok && v <= 350 {
				top = max(top, v)
			}
		}
	}
	top = max(top, limit) * 1.1
	step := 20.0
	for top/step > 6 {
		step *= 2
	}
	px := func(t time.Time) float64 { return left + plotW*t.Sub(from).Seconds()/to.Sub(from).Seconds() }
	py := func(v float64) float64 { return y + plotH - plotH*v/top }
	p.Fill(253, 228, 200)
	for _, s := range l.events {
		a, b := s.from, earlier(s.to, to)
		if a.Before(from) {
			a = from
		}
		if a.Before(b) {
			p.Rect(px(a), y, max(0.8, px(b)-px(a)), plotH, true)
		}
	}
	for v := 0.0; v <= top; v += step {
		p.Stroke(228, 231, 235)
		p.Line(left, py(v), left+plotW, py(v), 0.5)
		p.Fill(98, 125, 152)
		p.TextRight(left-4, py(v)+2.5, 6.5, false, short(v))
	}
	if limit > 0 {
		p.Stroke(200, 50, 50)
		p.Line(left, py(limit), left+plotW, py(limit), 0.8)
	}
	for i := range l.stations {
		s := fmt.Sprintf(windStation, i+1)
		c := windColors[i%windStations]
		p.Stroke(c[0], c[1], c[2])
		var line []float64
		var before time.Time
		flush := func() {
			if len(line) == 2 {
				line = append(line, line[0]+0.8, line[1])
			}
			if len(line) > 0 {
				p.Polyline(0.9, line...)
			}
			line = nil
		}
		for _, r := range l.rows {
			if r.ts.Before(from) || !r.ts.Before(to) {
				continue
			}
			v, ok := r.num(s + "gust")
			if !ok || !r.on(s+"valid") || r.ts.Sub(before) > 2*l.every {
				flush() // a gap is a gap
			}
			if ok && r.on(s+"valid") {
				line, before = append(line, px(r.ts), py(v)), r.ts
			}
		}
		flush()
	}
	p.Fill(98, 125, 152)
	if to.Sub(from) > 36*time.Hour {
		for t := from; t.Before(to); t = t.In(loc).AddDate(0, 0, 1) {
			p.Text(px(t), y+plotH+10, 6.5, false, t.In(loc).Format("2 Jan"))
		}
	} else {
		for t := from; t.Before(to); t = t.Add(3 * time.Hour) {
			p.Text(px(t), y+plotH+10, 6.5, false, t.In(loc).Format("15:04"))
		}
	}
	p.Stroke(188, 204, 220)
	p.Line(left, y+plotH, left+plotW, y+plotH, 0.7)
}
