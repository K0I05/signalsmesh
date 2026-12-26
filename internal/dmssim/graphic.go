package dmssim

import (
	"strconv"
	"strings"
)

// States of a font or graphic in version 2.
const (
	tableNotUsed      = 1
	tableModifying    = 2
	tableReady        = 4
	tableInUse        = 5
	tablePermanent    = 6
	tableModifyReq    = 7
	tableReadyReq     = 8
	tableNotUsedReq   = 9
	tableUnmanagedReq = 10
	tableUnmanaged    = 11
)

// graphic is a row of version 2's graphic table with its bitmap.
type graphic struct {
	number, height, width, kind int // the kind is a color scheme
	name                        string
	transparent                 int // 1 when one color lets through what is behind it
	through                     []byte
	status                      int
	bits                        []byte // only as far as it was written
}

const (
	maxGraphics  = 10
	graphicBlock = 256 // bytes
)

func newGraphic(number int) *graphic {
	return &graphic{number: number, height: 1, width: 1, kind: schemeAmber, through: []byte{0}, status: tableNotUsed}
}

// size is how many bytes the bitmap takes.
func (g *graphic) size() int {
	switch n := g.width * g.height; g.kind {
	case schemeAmber:
		return (n + 7) / 8
	case schemeFull:
		return n * 3
	default:
		return n
	}
}

func (g *graphic) at(i int) byte {
	if i < len(g.bits) {
		return g.bits[i]
	}
	return 0 // blocks that were never written
}

func (g *graphic) id() int {
	b := []byte{byte(g.number), byte(g.height >> 8), byte(g.height), byte(g.width >> 8), byte(g.width), byte(g.kind), byte(g.transparent)}
	through := [3]byte{}
	if copy(through[:], g.through); g.kind != schemeFull {
		through[1], through[2] = 0, 0
	}
	b = append(b, through[:]...)
	for i := range g.size() {
		b = append(b, g.at(i))
	}
	return int(crc16(b))
}

// pixel stands for a color, or for none, or for the page's background.
type pixel int32

const (
	pixelThrough    pixel = -1
	pixelBackground pixel = -2
)

// pixels works out the colors. Those of a one-bit graphic are the
// foreground color where it stands in the message, and the background.
func (g *graphic) pixels(m *markup, foreground rgb) []pixel {
	out := make([]pixel, g.width*g.height)
	for i := range out {
		var through bool
		switch g.kind {
		case schemeAmber:
			bit := g.at(i/8) >> (7 - i%8) & 1
			if out[i], through = pixelBackground, g.through[0] == bit; bit == 1 {
				out[i] = pixel(foreground)
			}
		case schemeFull:
			// Blue comes first in a bitmap, though red does elsewhere.
			b, gr, r := g.at(3*i), g.at(3*i+1), g.at(3*i+2)
			out[i] = pixel(mix(int(r), int(gr), int(b)))
			through = string(g.through) == string([]byte{r, gr, b})
		default:
			n := g.at(i)
			c, _ := m.numbered(int(n))
			out[i], through = pixel(c), g.through[0] == n
		}
		if through && g.transparent == 1 {
			out[i] = pixelThrough
		}
	}
	return out
}

// shape is a filled rectangle or, with pixels, a graphic.
type shape struct {
	box
	pos    int // of its tag
	fill   rgb
	pixels []pixel
	flash  *flashing
}

func (s *shape) draw(pix []rgb, across int, background rgb) {
	for y := range s.h {
		for x := range s.w {
			to := &pix[(s.y+y)*across+s.x+x]
			if s.pixels == nil {
				*to = s.fill
				continue
			}
			switch p := s.pixels[y*s.w+x]; p {
			case pixelThrough:
			case pixelBackground:
				*to = background
			default:
				*to = rgb(p)
			}
		}
	}
}

// graphic reads what follows [g: a number, perhaps the place of its top
// left corner, and perhaps its checksum.
func (m *markup) graphic(s string, pos int) (*graphic, int, int, *syntaxError) {
	bad := &syntaxError{synTagValue, pos}
	p := strings.Split(s, ",")
	n, ok := number(p[0], 0, 1, 255)
	x, y := 1, 1
	if len(p) > 1 {
		if len(p) == 2 || len(p) > 4 {
			return nil, 0, 0, bad
		}
		var okX, okY bool
		x, okX = number(p[1], 0, 1, m.width)
		y, okY = number(p[2], 0, 1, m.height)
		ok = ok && okX && okY && x > 0 && y > 0
	}
	if !ok {
		return nil, 0, 0, bad
	}
	for _, g := range m.graphics {
		if g.number != n || g.status != tableReady {
			continue
		}
		if len(p) == 4 {
			if id, err := strconv.ParseUint(p[3], 16, 16); err != nil || len(p[3]) != 4 {
				return nil, 0, 0, bad
			} else if int(id) != g.id() {
				return nil, 0, 0, &syntaxError{synGraphicID, pos}
			}
		}
		if x-1+g.width > m.width || y-1+g.height > m.height {
			return nil, 0, 0, bad // it must start where it fits
		}
		return g, x - 1, y - 1, nil
	}
	return nil, 0, 0, &syntaxError{synGraphic, pos}
}
