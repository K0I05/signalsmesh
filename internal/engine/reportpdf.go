package engine

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/pdf"
	"github.com/K0I05/signalsmesh/internal/store"
)

// maxCharts is how many device streams a PDF report draws.
const maxCharts = 12

// BuildReportPDF renders a report as a PDF: the summary, a table of every
// stream, and charts of up to 12 numeric streams over the period.
func (e *Engine) BuildReportPDF(ctx context.Context, r store.Report, spec ReportSpec, from, to time.Time) ([]byte, error) {
	if spec.Kind == reportWind {
		return e.buildWindPDF(ctx, r, spec, from, to)
	}
	if spec.Kind == reportDelivery {
		d, err := e.delivery(ctx, r, spec, from, to)
		if err != nil {
			return nil, err
		}
		return d.pdf(), nil
	}
	devs, err := e.sources(ctx, r.WorkspaceID, spec.DeviceID, spec.Labels)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	var ids []string
	for _, d := range devs {
		if d.Kind == model.KindDevice || d.Kind == model.KindAsset {
			names[d.ID] = d.Name
			ids = append(ids, d.ID)
		}
	}
	stats, err := e.db.StreamStats(ctx, ids, spec.Streams, from, to)
	if err != nil {
		return nil, err
	}
	loc, _ := spec.location()
	title := spec.Title
	if title == "" {
		title = r.Name
	}
	doc := pdf.New(title)
	const margin = 40.0
	page := doc.AddPage()
	y := header(page, title, fmt.Sprintf("%s to %s (%s)", from.In(loc).Format("2 Jan 2006 15:04"), to.In(loc).Format("2 Jan 2006 15:04"), loc))
	reporting := map[string]bool{}
	for _, st := range stats {
		reporting[st.ResourceID] = true
	}
	page.Fill(31, 41, 51)
	page.Text(margin, y, 10, false, fmt.Sprintf("%d devices, %d with data, %d streams summarized.", len(ids), len(reporting), len(stats)))
	y += 24

	// Table.
	cols := []struct {
		title string
		x     float64
		right bool
	}{{"Device", margin, false}, {"Stream", 190, false}, {"Count", 330, true}, {"Min", 385, true}, {"Avg", 440, true}, {"Max", 495, true}, {"Last", pdf.Width - margin, true}}
	tableHead := func() {
		page.Fill(240, 244, 248)
		page.Rect(margin-4, y-12, pdf.Width-2*margin+8, 17, true)
		page.Fill(72, 101, 129)
		for _, c := range cols {
			if c.right {
				page.TextRight(c.x, y, 8.5, true, c.title)
			} else {
				page.Text(c.x, y, 8.5, true, c.title)
			}
		}
		y += 18
	}
	tableHead()
	f := func(v *float64) string {
		if v == nil {
			return ""
		}
		return short(*v)
	}
	for i, st := range stats {
		if y > pdf.Height-50 {
			page = doc.AddPage()
			y = 50
			tableHead()
		}
		if i%2 == 1 {
			page.Fill(250, 251, 252)
			page.Rect(margin-4, y-11, pdf.Width-2*margin+8, 15, true)
		}
		last := f(st.Last)
		if st.Last == nil && st.LastText != nil {
			last = *st.LastText
		}
		page.Fill(31, 41, 51)
		page.Text(margin, y, 8.5, false, pdf.Fit(names[st.ResourceID], 8.5, 140, false))
		page.Text(190, y, 8.5, false, pdf.Fit(st.Stream, 8.5, 100, false))
		page.TextRight(330, y, 8.5, false, strconv.FormatInt(st.Count, 10))
		page.TextRight(385, y, 8.5, false, f(st.Min))
		page.TextRight(440, y, 8.5, false, f(st.Avg))
		page.TextRight(495, y, 8.5, false, f(st.Max))
		page.TextRight(pdf.Width-margin, y, 8.5, false, pdf.Fit(last, 8.5, 50, false))
		y += 15
	}
	if len(stats) == 0 {
		page.Fill(130, 154, 177)
		page.Text(margin, y, 9, false, "No data in this period.")
		y += 15
	}

	// Charts, two per row.
	every := map[string]time.Duration{"day": time.Hour, "week": 6 * time.Hour, "month": 24 * time.Hour}[spec.Period]
	if every == 0 {
		every = time.Hour
	}
	drawn := 0
	const chartW, chartH = 245.0, 120.0
	for _, st := range stats {
		if drawn >= maxCharts || st.Avg == nil {
			continue
		}
		buckets, err := e.db.Buckets(ctx, st.ResourceID, st.Stream, from, to, every, "avg")
		if err != nil {
			return nil, err
		}
		if len(buckets) < 2 {
			continue
		}
		col := drawn % 2
		if col == 0 {
			if drawn == 0 {
				y += 16
				if y > pdf.Height-chartH-80 {
					page = doc.AddPage()
					y = 50
				}
				page.Fill(31, 41, 51)
				page.Text(margin, y, 12, true, "Charts")
				y += 14
			} else {
				y += chartH + 44
			}
			if y > pdf.Height-chartH-50 {
				page = doc.AddPage()
				y = 50
			}
		}
		x := margin + float64(col)*(chartW+25)
		chart(page, x, y, chartW, chartH, names[st.ResourceID]+" · "+st.Stream, buckets, from, to, loc, spec.Period)
		drawn++
	}
	return doc.Bytes(), nil
}

func header(p *pdf.Page, title, period string) float64 {
	p.Fill(16, 42, 67)
	p.Rect(0, 0, pdf.Width, 70, true)
	p.Fill(255, 255, 255)
	p.Text(40, 34, 18, true, pdf.Fit(title, 18, pdf.Width-80, true))
	p.Fill(217, 226, 236)
	p.Text(40, 54, 10, false, period)
	return 98
}

// chart draws a line chart of bucket averages with the min-max range shaded.
func chart(p *pdf.Page, x, y, w, h float64, title string, bs []store.Bucket, from, to time.Time, loc *time.Location, period string) {
	p.Fill(31, 41, 51)
	p.Text(x, y, 9, true, pdf.Fit(title, 9, w, true))
	top := y + 8
	plotX, plotW, plotH := x+34, w-34, h-22
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, b := range bs {
		lo, hi = math.Min(lo, b.Min), math.Max(hi, b.Max)
	}
	if hi == lo {
		hi, lo = hi+1, lo-1
	}
	pad := (hi - lo) * 0.05
	hi, lo = hi+pad, lo-pad
	span := to.Sub(from).Seconds()
	px := func(t time.Time) float64 { return plotX + plotW*t.Sub(from).Seconds()/span }
	py := func(v float64) float64 { return top + plotH - plotH*(v-lo)/(hi-lo) }

	p.Stroke(228, 231, 235)
	for i := 0; i <= 4; i++ {
		v := lo + (hi-lo)*float64(i)/4
		gy := py(v)
		p.Line(plotX, gy, plotX+plotW, gy, 0.5)
		p.Fill(130, 154, 177)
		p.TextRight(plotX-4, gy+2.5, 6.5, false, short(v))
	}
	// Range band, then the average line.
	band := make([]float64, 0, 4*len(bs))
	for _, b := range bs {
		band = append(band, px(b.TS), py(b.Max))
	}
	for i := len(bs) - 1; i >= 0; i-- {
		band = append(band, px(bs[i].TS), py(bs[i].Min))
	}
	p.Fill(214, 238, 252)
	p.Polygon(band...)
	line := make([]float64, 0, 2*len(bs))
	for _, b := range bs {
		line = append(line, px(b.TS), py(b.Value))
	}
	p.Stroke(38, 128, 194)
	p.Polyline(1.4, line...)
	// Time labels at the start, middle and end.
	layout := "15:04"
	if period != "day" {
		layout = "2 Jan"
	}
	p.Fill(130, 154, 177)
	for i, t := range []time.Time{from, from.Add(to.Sub(from) / 2), to} {
		label := t.In(loc).Format(layout)
		lx := px(t)
		switch i {
		case 0:
			p.Text(lx, top+plotH+10, 6.5, false, label)
		case 1:
			p.Text(lx-pdf.TextWidth(label, 6.5, false)/2, top+plotH+10, 6.5, false, label)
		default:
			p.TextRight(lx, top+plotH+10, 6.5, false, label)
		}
	}
	p.Stroke(188, 204, 220)
	p.Line(plotX, top+plotH, plotX+plotW, top+plotH, 0.7)
}

// short formats a number for a table cell or axis label.
func short(v float64) string {
	a := math.Abs(v)
	switch {
	case a == 0:
		return "0"
	case a >= 1e6 || a < 0.001:
		return strconv.FormatFloat(v, 'g', 4, 64)
	case a >= 100:
		return trimZeros(strconv.FormatFloat(v, 'f', 1, 64))
	default:
		return trimZeros(strconv.FormatFloat(v, 'f', 3, 64))
	}
}

func trimZeros(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}
