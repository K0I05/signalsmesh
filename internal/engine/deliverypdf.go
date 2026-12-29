package engine

import (
	"cmp"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/pdf"
)

// maxOutages is how many outages the PDF lists. The CSV has all.
const maxOutages = 200

const maxCauses = 20 // likewise; the log has all

// pdf has the totals, the delivery of every day, all devices and the outages.
func (d *delivery) pdf() []byte {
	const margin = 40.0
	const width = pdf.Width - 2*margin
	title := cmp.Or(d.spec.Title, d.name)
	doc := pdf.New(title)
	page := doc.AddPage()
	y := header(page, title, fmt.Sprintf("%s to %s (%s)", d.from.In(d.loc).Format("2 Jan 2006 15:04"), d.to.In(d.loc).Format("2 Jan 2006 15:04"), d.loc))
	dark := func() { page.Fill(31, 41, 51) }

	for _, f := range d.facts() {
		dark()
		page.Text(margin, y, 10, true, f[0])
		if strings.Contains(f[1], "below the target") {
			page.Fill(180, 40, 40)
		}
		page.Text(190, y, 10, false, f[1])
		y += 15
	}
	y += 12

	if len(d.days) > 1 {
		dark()
		page.Text(margin, y, 11, true, "Messages delivered by day, %")
		y += 10
		d.bars(page, margin, y, width, 110)
		y += 110 + 30
	}

	// Columns end at x when right, and start there otherwise.
	type column struct {
		title string
		x     float64
		right bool
	}
	rows := func(title string, cols []column, n int, cell func(i, c int) (s string, bad bool)) {
		if y > pdf.Height-90 {
			page, y = doc.AddPage(), 50
		}
		dark()
		page.Text(margin, y, 11, true, title)
		y += 17
		put := func(c int, s string, bold bool) {
			if col := cols[c]; col.right {
				page.TextRight(col.x, y, 8.5, bold, s)
			} else {
				end := margin + width
				if c+1 < len(cols) && !cols[c+1].right {
					end = cols[c+1].x - 6
				} else if c+1 < len(cols) {
					end = cols[c+1].x - 45
				}
				page.Text(col.x, y, 8.5, bold, pdf.Fit(s, 8.5, end-col.x, bold))
			}
		}
		head := func() {
			page.Fill(240, 244, 248)
			page.Rect(margin-4, y-12, width+8, 17, true)
			page.Fill(72, 101, 129)
			for c := range cols {
				put(c, cols[c].title, true)
			}
			y += 18
		}
		head()
		for i := range n {
			if y > pdf.Height-50 {
				page, y = doc.AddPage(), 50
				head()
			}
			for c := range cols {
				s, bad := cell(i, c)
				if dark(); bad {
					page.Fill(180, 40, 40)
				}
				put(c, s, bad)
			}
			y += 15
		}
		y += 14
	}

	type line struct {
		device deviceDelivery
		row    deliveryRow
	}
	var lines []line
	for _, x := range d.devices {
		for _, r := range x.rows {
			lines = append(lines, line{x, r})
		}
	}
	t := d.targets()
	end := margin + width
	rows("Devices", []column{{"Device", margin, false}, {"Stream", 165, false}, {"Every", 283, true}, {"Expected", 332, true}, {"Received", 380, true},
		{"Missing", 424, true}, {"Delivery", 468, true}, {"Feed", 511, true}, {"Uptime", end, true}}, len(lines), func(i, c int) (string, bool) {
		x, r := lines[i].device, lines[i].row
		if r.stream != rowMessages && (c == 0 || c == 2 || c > 6) {
			return "", false // the same as in the line above
		}
		switch c {
		case 0:
			return x.name, false
		case 1:
			return r.stream, false
		case 7:
			p := x.feed(d.to)
			return showPercent(p), below(p, t.Feed)
		case 8:
			p := x.uptime(d.to)
			return showPercent(p), below(p, t.Uptime)
		}
		if x.every == 0 {
			return "?", false
		}
		switch c {
		case 2:
			if x.source == "estimate" || x.source == "others" {
				return "~" + spanName(x.every), false
			}
			return spanName(x.every), false
		case 3:
			return strconv.Itoa(r.expected), false
		case 4:
			return strconv.Itoa(r.received), false
		case 5:
			return strconv.Itoa(r.missing()), false
		}
		return showPercent(r.percent()), below(r.percent(), t.Delivery)
	})

	if causes := d.causes(); len(causes) > 0 {
		causes = causes[:min(len(causes), maxCauses)]
		rows("Why messages are missing", []column{{"Reason", margin, false}, {"Messages", end, true}}, len(causes), func(i, c int) (string, bool) {
			return []string{causes[i].reason, thousands(causes[i].n)}[c], false
		})
	}

	out := d.outages()
	heading := "Outages"
	if len(out) > maxOutages {
		heading = fmt.Sprintf("Outages, the first %d of %d", maxOutages, len(out))
		out = out[:maxOutages]
	}
	if len(out) > 0 {
		stamp := func(t time.Time) string { return t.In(d.loc).Format("2 Jan 15:04") }
		rows(heading, []column{{"Device", margin, false}, {"Start", 190, false}, {"End", 265, false}, {"Duration", 340, false}, {"What", 420, false}}, len(out), func(i, c int) (string, bool) {
			o := out[i]
			return []string{o.device, stamp(o.from), stamp(o.to), lasting(o.to.Sub(o.from)), o.what}[c], false
		})
	}

	notes := append([]string{
		"Expected: one message for each interval of the period, and in it one reading of each stream. Received: those of them that came, late or not. More than expected is not counted.",
		"Uptime: the time without a longer silence of the device. Feed: the time in which data also arrived no more than " + spanName(d.lateAfter) + " late.",
	}, d.notes()...)
	page.Fill(98, 125, 152)
	for _, n := range notes {
		for _, l := range wrap(n, 8, width) {
			if y > pdf.Height-40 {
				page, y = doc.AddPage(), 50
				page.Fill(98, 125, 152)
			}
			page.Text(margin, y, 8, false, l)
			y += 11
		}
		y += 3
	}
	return doc.Bytes()
}

// wrap breaks text into lines.
func wrap(s string, size, width float64) []string {
	var out []string
	for _, w := range strings.Fields(s) {
		if n := len(out); n > 0 && pdf.TextWidth(out[n-1]+" "+w, size, false) <= width {
			out[n-1] += " " + w
		} else {
			out = append(out, w)
		}
	}
	return out
}

// bars draws the delivery of all devices for each day.
func (d *delivery) bars(p *pdf.Page, x, y, w, h float64) {
	left := x + 24
	w -= 24
	target := d.targets().Delivery
	for _, v := range []float64{0, 50, 100} {
		at := y + h - h*v/100
		p.Stroke(228, 231, 235)
		p.Line(left, at, left+w, at, 0.5)
		p.Fill(130, 154, 177)
		p.TextRight(left-4, at+2.5, 6.5, false, strconv.Itoa(int(v)))
	}
	step := w / float64(len(d.days))
	for i, day := range d.days {
		pc := d.day(i).percent()
		if !math.IsNaN(pc) {
			if p.Fill(38, 128, 194); below(pc, target) {
				p.Fill(200, 80, 60)
			}
			p.Rect(left+step*(float64(i)+0.15), y+h-h*pc/100, step*0.7, h*pc/100, true)
		}
		label := day.from.In(d.loc).Format("2")
		p.Fill(130, 154, 177)
		p.Text(left+step*(float64(i)+0.5)-pdf.TextWidth(label, 6.5, false)/2, y+h+10, 6.5, false, label)
	}
	if target > 0 {
		at := y + h - h*target/100
		p.Stroke(200, 50, 50)
		p.Line(left, at, left+w, at, 0.8)
	}
}
