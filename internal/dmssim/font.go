package dmssim

import (
	"strconv"
	"strings"
)

// glyph is one character of a font: a bitmap by rows, the first pixel in
// the highest bit, as characterBitmap holds it.
type glyph struct {
	width int
	bits  []byte
}

func (g glyph) at(x, y int) bool {
	i := y*g.width + x
	return i/8 < len(g.bits) && g.bits[i/8]>>(7-i%8)&1 == 1
}

func makeGlyph(width, height int, on func(x, y int) bool) glyph {
	g := glyph{width: width, bits: make([]byte, (width*height+7)/8)}
	for y := range height {
		for x := range width {
			if i := y*width + x; on(x, y) {
				g.bits[i/8] |= 0x80 >> (i % 8)
			}
		}
	}
	return g
}

// font is a row of the font table with its rows of the character table.
type font struct {
	number, height           int
	charSpacing, lineSpacing int
	name                     string
	chars                    map[int]glyph
	status                   int // fontStatus of version 2; 0 in version 1
}

// usable reports whether messages can use the font.
func (f *font) usable() bool {
	return f.status == 0 || f.status == tableReady || f.status == tablePermanent || f.status == tableUnmanaged
}

func (f *font) versionID() int {
	if f.height == 0 {
		return 0
	}
	// The standard's FontVersionByteStream. Version 1 leaves the encoding
	// open to argument; this follows the example in version 2.
	b := []byte{byte(f.number), byte(f.height), byte(f.charSpacing), byte(f.lineSpacing)}
	var chars []byte
	n := 0
	for c := 1; c <= maxFontChars; c++ {
		if g := f.chars[c]; g.width > 0 {
			n++
			chars = append(chars, byte(c>>8), byte(c), byte(g.width))
			chars = append(append(chars, octetLength(len(g.bits))...), g.bits...)
		}
	}
	b = append(append(b, 1, byte(n)), chars...)
	return int(crc16(b))
}

func octetLength(n int) []byte {
	switch {
	case n < 128:
		return []byte{byte(n)}
	case n < 256:
		return []byte{0x81, byte(n)}
	}
	return []byte{0x82, byte(n >> 8), byte(n)}
}

// crc16 is the ISO/IEC 3309 checksum as NTCIP 1203 reports it: the number
// whose high byte is the one sent first.
func crc16(b []byte) uint16 {
	r := uint16(0xffff)
	for _, c := range b {
		for i := range 8 {
			bit := (r ^ uint16(c)>>i) & 1
			r >>= 1
			if bit == 1 {
				r ^= 0x8408
			}
		}
	}
	r = ^r
	return r<<8 | r>>8
}

// maxFontChars is the highest character number a font can hold.
const maxFontChars = 255

// basic holds the printable ASCII characters, 5 pixels wide and 7 high:
// seven rows, the leftmost pixel worth 16.
var basic = map[rune]string{
	' ': "00 00 00 00 00 00 00", '!': "04 04 04 04 04 00 04", '"': "0A 0A 0A 00 00 00 00", '#': "0A 0A 1F 0A 1F 0A 0A",
	'$': "04 0F 14 0E 05 1E 04", '%': "18 19 02 04 08 13 03", '&': "0C 12 14 08 15 12 0D", '\'': "04 04 04 00 00 00 00",
	'(': "02 04 08 08 08 04 02", ')': "08 04 02 02 02 04 08", '*': "00 04 15 0E 15 04 00", '+': "00 04 04 1F 04 04 00",
	',': "00 00 00 00 0C 04 08", '-': "00 00 00 1F 00 00 00", '.': "00 00 00 00 00 0C 0C", '/': "00 01 02 04 08 10 00",
	'0': "0E 11 13 15 19 11 0E", '1': "04 0C 04 04 04 04 0E", '2': "0E 11 01 02 04 08 1F", '3': "1F 02 04 02 01 11 0E",
	'4': "02 06 0A 12 1F 02 02", '5': "1F 10 1E 01 01 11 0E", '6': "06 08 10 1E 11 11 0E", '7': "1F 01 02 04 08 08 08",
	'8': "0E 11 11 0E 11 11 0E", '9': "0E 11 11 0F 01 02 0C", ':': "00 0C 0C 00 0C 0C 00", ';': "00 0C 0C 00 0C 04 08",
	'<': "02 04 08 10 08 04 02", '=': "00 00 1F 00 1F 00 00", '>': "08 04 02 01 02 04 08", '?': "0E 11 01 02 04 00 04",
	'@': "0E 11 17 15 17 10 0F",
	'A': "0E 11 11 1F 11 11 11", 'B': "1E 11 11 1E 11 11 1E", 'C': "0E 11 10 10 10 11 0E", 'D': "1E 11 11 11 11 11 1E",
	'E': "1F 10 10 1E 10 10 1F", 'F': "1F 10 10 1E 10 10 10", 'G': "0E 11 10 17 11 11 0F", 'H': "11 11 11 1F 11 11 11",
	'I': "0E 04 04 04 04 04 0E", 'J': "07 02 02 02 02 12 0C", 'K': "11 12 14 18 14 12 11", 'L': "10 10 10 10 10 10 1F",
	'M': "11 1B 15 15 11 11 11", 'N': "11 11 19 15 13 11 11", 'O': "0E 11 11 11 11 11 0E", 'P': "1E 11 11 1E 10 10 10",
	'Q': "0E 11 11 11 15 12 0D", 'R': "1E 11 11 1E 14 12 11", 'S': "0F 10 10 0E 01 01 1E", 'T': "1F 04 04 04 04 04 04",
	'U': "11 11 11 11 11 11 0E", 'V': "11 11 11 11 11 0A 04", 'W': "11 11 11 15 15 1B 11", 'X': "11 11 0A 04 0A 11 11",
	'Y': "11 11 0A 04 04 04 04", 'Z': "1F 01 02 04 08 10 1F",
	'[': "0E 08 08 08 08 08 0E", '\\': "00 10 08 04 02 01 00", ']': "0E 02 02 02 02 02 0E", '^': "04 0A 11 00 00 00 00",
	'_': "00 00 00 00 00 00 1F", '`': "08 04 00 00 00 00 00",
	'a': "00 00 0E 01 0F 11 0F", 'b': "10 10 1E 11 11 11 1E", 'c': "00 00 0E 11 10 11 0E", 'd': "01 01 0F 11 11 11 0F",
	'e': "00 00 0E 11 1F 10 0E", 'f': "06 08 1C 08 08 08 08", 'g': "00 0F 11 11 0F 01 0E", 'h': "10 10 1E 11 11 11 11",
	'i': "04 00 0C 04 04 04 0E", 'j': "02 00 06 02 02 12 0C", 'k': "10 10 12 14 18 14 12", 'l': "0C 04 04 04 04 04 0E",
	'm': "00 00 1A 15 15 15 15", 'n': "00 00 1E 11 11 11 11", 'o': "00 00 0E 11 11 11 0E", 'p': "00 1E 11 11 1E 10 10",
	'q': "00 0F 11 11 0F 01 01", 'r': "00 00 16 19 10 10 10", 's': "00 00 0F 10 0E 01 1E", 't': "08 08 1C 08 08 08 06",
	'u': "00 00 11 11 11 11 0F", 'v': "00 00 11 11 11 0A 04", 'w': "00 00 11 11 15 15 0A", 'x': "00 00 11 0A 04 0A 11",
	'y': "00 11 11 11 0F 01 0E", 'z': "00 00 1F 02 04 08 1F",
	'{': "02 04 04 08 04 04 02", '|': "04 04 04 04 04 04 04", '}': "08 04 04 02 04 04 08", '~': "00 00 08 15 02 00 00",
	'¡': "04 00 04 04 04 04 04", '£': "06 09 08 1C 08 08 1F", '«': "00 05 0A 14 0A 05 00", '°': "0C 12 12 0C 00 00 00",
	'»': "00 14 0A 05 0A 14 00", '¿': "04 00 04 08 10 11 0E", 'Ø': "0D 12 15 15 15 09 16", 'ø': "00 01 0E 13 15 19 0E",
	'ß': "0C 12 12 14 12 11 16",
}

// accented letters are drawn from the plain one, with its accent on top.
var accented = map[string]string{
	"0C": "ÀA ÈE ÌI ÒO ÙU àa èe ìi òo ùu", "06": "ÁA ÉE ÍI ÓO ÚU ÝY áa ée íi óo úu ýy",
	"0E": "ÂA ÊE ÎI ÔO ÛU âa êe îi ôo ûu", "0A": "ÄA ËE ÏI ÖO ÜU äa ëe ïi öo üu ÿy",
	"0D": "ÃA ÑN ÕO ãa ñn õo", "04": "ÅA åa", "": "ÇC çc",
}

func glyphRows() map[rune][7]int {
	out := map[rune][7]int{}
	for r, s := range basic {
		var rows [7]int
		for i, h := range strings.Fields(s) {
			n, _ := strconv.ParseInt(h, 16, 0)
			rows[i] = int(n)
		}
		out[r] = rows
	}
	for accent, letters := range accented {
		for _, pair := range strings.Fields(letters) {
			p := []rune(pair)
			b := out[p[1]]
			small := [5]int{b[2], b[3], b[4], b[5], b[6]}
			if p[1] < 'a' {
				small = [5]int{b[0], b[2], b[3], b[4], b[6]}
			}
			rows := [7]int{0, 0, small[0], small[1], small[2], small[3], small[4]}
			if accent == "" { // cedilla
				rows = [7]int{small[0], small[1], small[2], small[3], small[4], 0x04, 0x0C}
			} else {
				n, _ := strconv.ParseInt(accent, 16, 0)
				rows[0] = int(n)
			}
			out[p[0]] = rows
		}
	}
	return out
}

// builtinFont makes a font from the 5 by 7 characters. Fixed keeps every
// character 5 wide, for signs made of character modules; the others trim
// empty columns. Bold doubles the strokes and scale enlarges.
func builtinFont(number int, name string, fixed, bold bool, scale int) *font {
	f := &font{number: number, name: name, height: 7 * scale, charSpacing: scale, lineSpacing: 3 * scale, chars: map[int]glyph{}}
	if bold {
		f.charSpacing++
	}
	if fixed {
		f.charSpacing, f.lineSpacing = 0, 0
	}
	for r, rows := range glyphRows() {
		all := 0
		for _, row := range rows {
			all |= row
		}
		left, width := 0, 5
		if !fixed && all == 0 {
			width = 3
		} else if !fixed {
			for all&(16>>left) == 0 {
				left++
			}
			for width = 5; all&(16>>(width-1)) == 0; width-- {
			}
			width -= left
		}
		lit := func(x, y int) bool { return x >= 0 && x < width && rows[y]&(16>>(x+left)) != 0 }
		w := width
		if bold {
			w++
		}
		f.chars[int(r)] = makeGlyph(w*scale, 7*scale, func(x, y int) bool {
			x, y = x/scale, y/scale
			return lit(x, y) || bold && lit(x-1, y)
		})
	}
	return f
}

// Letters returns the characters the simulators draw with, 5 pixels wide
// and 7 high: seven rows each, the leftmost pixel worth 16.
func Letters() map[rune][7]int { return glyphRows() }
