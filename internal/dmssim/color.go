package dmssim

import "strings"

// rgb is the color of a pixel, 0xRRGGBB; 0 is dark.
type rgb uint32

// The color schemes of version 2 (dmsColorScheme). A version 1 sign is
// either amber or has the ten colors.
const (
	schemeAmber  = 1 // monochrome1bit
	schemeShades = 2 // monochrome8bit
	schemeTen    = 3 // colorClassic
	schemeFull   = 4 // color24bit
)

var schemes = map[string]int{"amber": schemeAmber, "shades": schemeShades, "ten": schemeTen, "full": schemeFull}

// tenColors are the numbered ones: black, red, yellow, green, cyan, blue,
// magenta, white, orange and amber.
var tenColors = [10]rgb{0, 0xff2d23, 0xffe132, 0x32e15a, 0x3ce1f0, 0x3c6eff, 0xf046e1, 0xffffff, 0xff821e, amber}

const amber rgb = 0xffb028

func (c rgb) parts() (r, g, b int) { return int(c >> 16), int(c >> 8 & 255), int(c & 255) }

func mix(r, g, b int) rgb { return rgb(r<<16 | g<<8 | b) }

// shade is a color at a level from 0 to 255.
func (c rgb) shade(level int) rgb {
	r, g, b := c.parts()
	return mix(r*level/255, g*level/255, b*level/255)
}

// numbered is the color that a single number stands for on this sign.
func (m *markup) numbered(n int) (rgb, bool) {
	switch {
	case n < 0:
		return 0, false
	case m.scheme == schemeShades:
		return amber.shade(min(n, 255)), n <= 255
	case m.scheme == schemeAmber && m.version > 1:
		return amber.shade(min(n, 1) * 255), n <= 1
	case m.scheme == schemeAmber:
		return tenColors[min(n, 9)], n == 0 || n == 9
	}
	return tenColors[min(n, 9)], n <= 9
}

// byDefault is the color of one of the defaults, which hold a number, or
// the color itself on a sign with full color.
func (m *markup) byDefault(n int) rgb {
	if m.scheme == schemeFull {
		return rgb(n)
	}
	c, _ := m.numbered(n)
	return c
}

// color reads a color in a tag: nothing for the default, a number, or red,
// green and blue on signs with full color.
func (m *markup) color(s string, def int) (rgb, bool) {
	if s == "" {
		return m.byDefault(def), true
	}
	p := strings.Split(s, ",")
	if len(p) == 3 && m.scheme == schemeFull {
		var n [3]int
		for i := range p {
			var ok bool
			if n[i], ok = number(p[i], -1, 0, 255); !ok || n[i] < 0 {
				return 0, false
			}
		}
		return mix(n[0], n[1], n[2]), true
	}
	if n, ok := number(p[0], -1, 0, 255); ok && len(p) == 1 {
		return m.numbered(n)
	}
	return 0, false
}

// box reads the place of a rectangle in a tag: x and y from 1, width and
// height, where 0 reaches to the edge of the sign.
func (m *markup) box(p []string) (box, bool) {
	if len(p) != 4 {
		return box{}, false
	}
	var n [4]int
	for i := range p {
		var ok bool
		if n[i], ok = number(p[i], -1, 0, 65535); !ok || n[i] < 0 {
			return box{}, false
		}
	}
	b := box{n[0] - 1, n[1] - 1, n[2], n[3]}
	if b.w == 0 {
		b.w = m.width - b.x
	}
	if b.h == 0 {
		b.h = m.height - b.y
	}
	return b, b.x >= 0 && b.y >= 0 && b.w > 0 && b.h > 0 && b.x+b.w <= m.width && b.y+b.h <= m.height
}
