package engine

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// ReportSpec is what a scheduled report covers and when it is sent.
type ReportSpec struct {
	Kind       string            `json:"kind,omitempty"`     // empty for statistics, or wind: the log of the edge node's wind warnings, or delivery: data delivery and uptime
	DeviceID   string            `json:"deviceId,omitempty"` // one device, or
	Labels     map[string]string `json:"labels,omitempty"`   // every device in the workspace tree with these labels
	Streams    []string          `json:"streams,omitempty"`  // empty means all streams
	Period     string            `json:"period"`             // day, week or month: the span covered and how often it is sent
	At         string            `json:"at,omitempty"`       // local send time, HH:MM, default 07:00
	Weekday    *int              `json:"weekday,omitempty"`  // for weekly reports, 0 = Sunday ... 6 = Saturday; default Monday
	Timezone   string            `json:"timezone,omitempty"` // IANA zone, default UTC
	Recipients []string          `json:"recipients"`
	Title      string            `json:"title,omitempty"`  // email subject; default the report name
	Format     string            `json:"format,omitempty"` // attachment: csv (default), pdf, or both

	// For delivery reports. Lengths of time are like 30s, 5m or 1h.
	Every     string   `json:"every,omitempty"`     // how often a device should send, unless its label report_every says; default estimated
	DownAfter string   `json:"downAfter,omitempty"` // a longer silence is an outage; default three times every
	LateAfter string   `json:"lateAfter,omitempty"` // data that takes longer is not in time; default 15m
	Targets   *Targets `json:"targets,omitempty"`
}

// DecodeReportSpec parses and checks a report spec.
func DecodeReportSpec(raw json.RawMessage) (ReportSpec, error) {
	var s ReportSpec
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("invalid report spec: %w", err)
	}
	return s, s.Validate()
}

// Validate checks a spec.
func (s ReportSpec) Validate() error {
	if s.Kind != "" && s.Kind != reportWind && s.Kind != reportDelivery {
		return errors.New("kind is wind, delivery, or left out")
	}
	if err := s.validateDelivery(); err != nil {
		return err
	}
	if s.Kind == reportWind && len(s.Streams) > 0 {
		return errors.New("a wind report has its own streams")
	}
	switch s.Period {
	case "day", "week", "month":
	default:
		return errors.New("period must be day, week or month")
	}
	if _, _, err := s.clock(); err != nil {
		return err
	}
	if _, err := s.location(); err != nil {
		return err
	}
	if s.Weekday != nil && (*s.Weekday < 0 || *s.Weekday > 6) {
		return errors.New("weekday is 0 (Sunday) to 6 (Saturday)")
	}
	if len(s.Recipients) == 0 || len(s.Recipients) > 50 {
		return errors.New("recipients: 1 to 50 email addresses")
	}
	for _, r := range s.Recipients {
		if a, err := mail.ParseAddress(r); err != nil || a.Address != r {
			return fmt.Errorf("recipient %q is not a plain email address", r)
		}
	}
	if len(s.Streams) > 100 {
		return errors.New("at most 100 streams")
	}
	switch s.Format {
	case "", "csv", "pdf", "both":
	default:
		return errors.New("format is csv, pdf or both")
	}
	return nil
}

func (s ReportSpec) clock() (int, int, error) {
	at := s.At
	if at == "" {
		at = "07:00"
	}
	t, err := time.Parse("15:04", at)
	if err != nil {
		return 0, 0, errors.New("at must be HH:MM, like 07:00")
	}
	return t.Hour(), t.Minute(), nil
}

func (s ReportSpec) location() (*time.Location, error) {
	if s.Timezone == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return nil, fmt.Errorf("unknown timezone %q", s.Timezone)
	}
	return loc, nil
}

// NextRun returns the first send time strictly after t.
func (s ReportSpec) NextRun(t time.Time) time.Time {
	loc, err := s.location()
	if err != nil {
		loc = time.UTC
	}
	h, m, _ := s.clock()
	lt := t.In(loc)
	switch s.Period {
	case "week":
		wd := time.Monday
		if s.Weekday != nil {
			wd = time.Weekday(*s.Weekday)
		}
		c := time.Date(lt.Year(), lt.Month(), lt.Day(), h, m, 0, 0, loc)
		for c.Weekday() != wd || !c.After(t) {
			c = time.Date(c.Year(), c.Month(), c.Day()+1, h, m, 0, 0, loc)
		}
		return c
	case "month":
		c := time.Date(lt.Year(), lt.Month(), 1, h, m, 0, 0, loc)
		if !c.After(t) {
			c = time.Date(lt.Year(), lt.Month()+1, 1, h, m, 0, 0, loc)
		}
		return c
	default:
		c := time.Date(lt.Year(), lt.Month(), lt.Day(), h, m, 0, 0, loc)
		if !c.After(t) {
			c = time.Date(lt.Year(), lt.Month(), lt.Day()+1, h, m, 0, 0, loc)
		}
		return c
	}
}

// Span returns the period a report sent at `at` covers: the whole previous day, week or month.
func (s ReportSpec) Span(at time.Time) (time.Time, time.Time) {
	loc, _ := s.location()
	if loc == nil {
		loc = time.UTC
	}
	lt := at.In(loc)
	end := time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, loc)
	switch s.Period {
	case "week":
		return end.AddDate(0, 0, -7), end
	case "month":
		end = time.Date(lt.Year(), lt.Month(), 1, 0, 0, 0, 0, loc)
		return end.AddDate(0, -1, 0), end
	default:
		return end.AddDate(0, 0, -1), end
	}
}

// Current returns the period up to now: today or this month so far, or for a
// weekly report, which covers any seven days, today and the six days before.
func (s ReportSpec) Current(now time.Time) (time.Time, time.Time) {
	from, to := s.Span(now)
	if s.Period == "week" {
		return from.AddDate(0, 0, 1), now
	}
	return to, now
}

// RunReports sends every report that is due.
func (e *Engine) RunReports(ctx context.Context) error { return e.runReports(ctx, 0, 1) }

func (e *Engine) runReports(ctx context.Context, part, parts int) error {
	now := e.Now()
	due, err := e.db.DueReports(ctx, now, part, parts, 50)
	if err != nil {
		return err
	}
	for _, r := range due {
		spec, err := DecodeReportSpec(r.Spec)
		if err != nil {
			_ = e.db.ReportRan(ctx, r.ID, now, now.Add(24*time.Hour), err.Error())
			continue
		}
		msg := ""
		if err := e.SendReport(ctx, r, spec, now); err != nil {
			msg = err.Error()
			slog.Warn("report failed", "report", r.ID, "err", err)
		}
		if err := e.db.ReportRan(ctx, r.ID, now, spec.NextRun(now), msg); err != nil {
			return err
		}
	}
	return nil
}

// SendReport builds a report for the period before `at` and emails it.
func (e *Engine) SendReport(ctx context.Context, r store.Report, spec ReportSpec, at time.Time) error {
	from, to := spec.Span(at)
	body, files, err := e.reportFiles(ctx, r, spec, from, to)
	if err != nil {
		return err
	}
	subject := spec.Title
	if subject == "" {
		subject = r.Name
	}
	subject += " — " + from.Format("2006-01-02")
	if spec.Period != "day" {
		subject += " to " + to.Add(-time.Second).Format("2006-01-02")
	}
	err = e.sendMail(r.WorkspaceID, Mail{To: spec.Recipients, Subject: subject, Text: body, Attachments: files})
	if err == nil {
		if err := e.db.CountNotification(ctx, r.WorkspaceID); err != nil {
			slog.Warn("notification metering failed", "err", err)
		}
	}
	return err
}

// reportFiles builds a report: the text of the email and what is attached.
func (e *Engine) reportFiles(ctx context.Context, r store.Report, spec ReportSpec, from, to time.Time) (string, []Attachment, error) {
	if spec.Kind == reportDelivery {
		d, err := e.delivery(ctx, r, spec, from, to)
		if err != nil {
			return "", nil, err
		}
		files, err := d.files(fileName(r.Name, from))
		return d.text(), files, err
	}
	body, attachment, err := e.BuildReport(ctx, r, spec, from, to)
	if err != nil {
		return "", nil, err
	}
	var files []Attachment
	if spec.Kind == reportWind && spec.Format != "pdf" {
		events, err := e.windEventsCSV(ctx, r, spec, from, to)
		if err != nil {
			return "", nil, err
		}
		files = append(files, Attachment{Name: fileName(r.Name, from) + "-events.csv", ContentType: "text/csv; charset=utf-8", Data: events})
	}
	if spec.Format != "pdf" {
		files = append(files, Attachment{Name: fileName(r.Name, from) + ".csv", ContentType: "text/csv; charset=utf-8", Data: attachment})
	}
	if spec.Format == "pdf" || spec.Format == "both" {
		doc, err := e.BuildReportPDF(ctx, r, spec, from, to)
		if err != nil {
			return "", nil, err
		}
		files = append(files, Attachment{Name: fileName(r.Name, from) + ".pdf", ContentType: "application/pdf", Data: doc})
		if spec.Format == "pdf" {
			body = strings.Replace(body, windCSVNote, "", 1)
			body = strings.Replace(body, "The attached CSV has", "The attached PDF has a chart per stream and", 1)
		}
	}
	return body, files, nil
}

func fileName(name string, from time.Time) string {
	var b strings.Builder
	for _, c := range strings.ToLower(name) {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteRune(c)
		} else {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-") + "-" + from.Format("2006-01-02")
}

// BuildReport returns the email text and a CSV with count, min, average,
// max and last value of each stream of each device in [from, to).
func (e *Engine) BuildReport(ctx context.Context, r store.Report, spec ReportSpec, from, to time.Time) (string, []byte, error) {
	if spec.Kind == reportWind {
		return e.buildWindReport(ctx, r, spec, from, to)
	}
	if spec.Kind == reportDelivery {
		d, err := e.delivery(ctx, r, spec, from, to)
		if err != nil {
			return "", nil, err
		}
		csv, err := d.csv()
		return d.text(), csv, err
	}
	devs, err := e.sources(ctx, r.WorkspaceID, spec.DeviceID, spec.Labels)
	if err != nil {
		return "", nil, err
	}
	names := map[string]string{}
	ids := make([]string, 0, len(devs))
	for _, d := range devs {
		if d.Kind == model.KindDevice || d.Kind == model.KindAsset {
			names[d.ID] = d.Name
			ids = append(ids, d.ID)
		}
	}
	var streams []string
	if len(spec.Streams) > 0 {
		streams = spec.Streams
	}
	stats, err := e.db.StreamStats(ctx, ids, streams, from, to)
	if err != nil {
		return "", nil, err
	}
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	_ = cw.Write([]string{"device", "stream", "count", "min", "avg", "max", "last"})
	f := func(v *float64) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', -1, 64)
	}
	reporting := map[string]bool{}
	for _, st := range stats {
		last := f(st.Last)
		if st.Last == nil && st.LastText != nil {
			last = *st.LastText
		}
		_ = cw.Write([]string{csvSafe(names[st.ResourceID]), csvSafe(st.Stream), strconv.FormatInt(st.Count, 10), f(st.Min), f(st.Avg), f(st.Max), csvSafe(last)})
		reporting[st.ResourceID] = true
	}
	cw.Flush()
	loc, _ := spec.location()
	var text strings.Builder
	fmt.Fprintf(&text, "%s\n\nPeriod: %s to %s (%s)\nDevices: %d, with data: %d\nStreams summarized: %d\n",
		r.Name, from.In(loc).Format("2006-01-02 15:04"), to.In(loc).Format("2006-01-02 15:04"), loc,
		len(ids), len(reporting), len(stats))
	var silent []string
	for _, id := range ids {
		if !reporting[id] {
			silent = append(silent, names[id])
		}
	}
	if len(silent) > 0 {
		if len(silent) > 20 {
			silent = append(silent[:20], fmt.Sprintf("and %d more", len(silent)-20))
		}
		fmt.Fprintf(&text, "\nNo data from: %s\n", strings.Join(silent, ", "))
	}
	text.WriteString("\nThe attached CSV has count, min, average, max and last value per stream.\n")
	return text.String(), buf.Bytes(), cw.Error()
}

// csvSafe stops spreadsheet apps from running values as formulas.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		if _, err := strconv.ParseFloat(s, 64); err != nil {
			return "'" + s
		}
	}
	return s
}
