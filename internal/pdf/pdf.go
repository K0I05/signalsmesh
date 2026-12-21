// Package pdf writes simple PDF documents: text in the standard Helvetica
// fonts, lines, rectangles and polylines on A4 pages. It is enough for
// reports with tables and charts and needs no fonts or other files.
package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strconv"
	"strings"
)

// A4 page size in points.
const (
	Width  = 595.0
	Height = 842.0
)

// Doc is a document being built.
type Doc struct {
	Title string
	pages []*Page
}

// Page is one page. Coordinates have the origin at the top left, in points.
type Page struct {
	buf bytes.Buffer
}

// New starts an empty document.
func New(title string) *Doc { return &Doc{Title: title} }

// AddPage appends a page and returns it.
func (d *Doc) AddPage() *Page {
	p := &Page{}
	d.pages = append(d.pages, p)
	return p
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', 2, 64) }

// Fill sets the fill color (0-255 per channel) used by text and filled shapes.
func (p *Page) Fill(r, g, b int) {
	fmt.Fprintf(&p.buf, "%s %s %s rg\n", num(float64(r)/255), num(float64(g)/255), num(float64(b)/255))
}

// Stroke sets the line color.
func (p *Page) Stroke(r, g, b int) {
	fmt.Fprintf(&p.buf, "%s %s %s RG\n", num(float64(r)/255), num(float64(g)/255), num(float64(b)/255))
}

// Text writes s with its baseline at (x, y).
func (p *Page) Text(x, y, size float64, bold bool, s string) {
	font := "F1"
	if bold {
		font = "F2"
	}
	fmt.Fprintf(&p.buf, "BT /%s %s Tf %s %s Td (%s) Tj ET\n", font, num(size), num(x), num(Height-y), escape(s))
}

// TextRight writes s ending at x.
func (p *Page) TextRight(x, y, size float64, bold bool, s string) {
	p.Text(x-TextWidth(s, size, bold), y, size, bold, s)
}

// Line draws a line of width w.
func (p *Page) Line(x1, y1, x2, y2, w float64) {
	fmt.Fprintf(&p.buf, "%s w %s %s m %s %s l S\n", num(w), num(x1), num(Height-y1), num(x2), num(Height-y2))
}

// Rect draws a rectangle with its top left at (x, y), filled or outlined.
func (p *Page) Rect(x, y, w, h float64, fill bool) {
	op := "S"
	if fill {
		op = "f"
	}
	fmt.Fprintf(&p.buf, "%s %s %s %s re %s\n", num(x), num(Height-y-h), num(w), num(h), op)
}

// Polyline draws connected segments through the points (x0, y0, x1, y1, ...).
func (p *Page) Polyline(w float64, pts ...float64) {
	if len(pts) < 4 {
		return
	}
	fmt.Fprintf(&p.buf, "%s w 1 j %s %s m", num(w), num(pts[0]), num(Height-pts[1]))
	for i := 2; i+1 < len(pts); i += 2 {
		fmt.Fprintf(&p.buf, " %s %s l", num(pts[i]), num(Height-pts[i+1]))
	}
	p.buf.WriteString(" S\n")
}

// Polygon fills the shape through the points.
func (p *Page) Polygon(pts ...float64) {
	if len(pts) < 6 {
		return
	}
	fmt.Fprintf(&p.buf, "%s %s m", num(pts[0]), num(Height-pts[1]))
	for i := 2; i+1 < len(pts); i += 2 {
		fmt.Fprintf(&p.buf, " %s %s l", num(pts[i]), num(Height-pts[i+1]))
	}
	p.buf.WriteString(" h f\n")
}

// escape turns s into a PDF string in WinAnsiEncoding.
func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		c := winAnsi(r)
		switch c {
		case '(', ')', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			if c < 32 || c > 126 {
				fmt.Fprintf(&b, "\\%03o", c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}

var winExtra = map[rune]byte{'€': 0x80, '‚': 0x82, '„': 0x84, '…': 0x85, '‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94,
	'•': 0x95, '–': 0x96, '—': 0x97, '™': 0x99}

func winAnsi(r rune) byte {
	switch {
	case r == '\t' || r == '\n' || r == '\r':
		return ' '
	case r < 128 && r >= 32:
		return byte(r)
	case r >= 0xA0 && r <= 0xFF:
		return byte(r)
	}
	if c, ok := winExtra[r]; ok {
		return c
	}
	return '?'
}

// Bytes renders the document.
func (d *Doc) Bytes() []byte {
	var out bytes.Buffer
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	if len(d.pages) == 0 {
		d.AddPage()
	}
	// Objects: 1 catalog, 2 pages, 3-4 fonts, 5 info, then a page and its
	// content per page.
	kids := make([]string, len(d.pages))
	for i := range d.pages {
		kids[i] = fmt.Sprintf("%d 0 R", 6+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(d.pages)))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	obj(fmt.Sprintf("<< /Title (%s) /Producer (SignalsMesh) >>", escape(d.Title)))
	for i, p := range d.pages {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %s %s] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>",
			num(Width), num(Height), 7+2*i))
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		_, _ = zw.Write(p.buf.Bytes())
		_ = zw.Close()
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n", len(offsets), z.Len())
		out.Write(z.Bytes())
		out.WriteString("\nendstream\nendobj\n")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return out.Bytes()
}

// TextWidth estimates the width of s in points, from Helvetica's metrics.
func TextWidth(s string, size float64, bold bool) float64 {
	w := 0
	for _, r := range s {
		c := winAnsi(r)
		if c >= 32 && c < 127 {
			if bold {
				w += boldWidths[c-32]
			} else {
				w += widths[c-32]
			}
		} else {
			w += 556
		}
	}
	return float64(w) * size / 1000
}

// Fit shortens s with an ellipsis so it is at most maxW wide.
func Fit(s string, size, maxW float64, bold bool) string {
	if TextWidth(s, size, bold) <= maxW {
		return s
	}
	rs := []rune(s)
	for len(rs) > 0 && TextWidth(string(rs)+"…", size, bold) > maxW {
		rs = rs[:len(rs)-1]
	}
	return string(rs) + "…"
}

// Character widths (1/1000 em) of Helvetica and Helvetica-Bold for
// characters 32 to 126.
var widths = [95]int{
	278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,
}

var boldWidths = [95]int{
	278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
	975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
	333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
	611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584,
}
