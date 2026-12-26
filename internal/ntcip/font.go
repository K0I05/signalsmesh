package ntcip

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Font is a font to store on a sign, which messages then use with
// [fo<number>] in MULTI markup.
type Font struct {
	Number int    `json:"number"` // 1 to 255; one with that number is replaced
	Name   string `json:"name"`   // default the one in the file
	// BDF is a bitmap font in the Glyph Bitmap Distribution Format. Its
	// printable Latin-1 characters are used.
	BDF string `json:"bdf"`
	// CharSpacing and LineSpacing are the pixels between characters and
	// lines. They default to the space the font has around each character,
	// and to two fifths of its height.
	CharSpacing *int `json:"charSpacing"`
	LineSpacing *int `json:"lineSpacing"`
	Delete      bool `json:"delete"` // take it off the sign instead
}

// ParseFont reads a Font from JSON.
func ParseFont(b []byte) (Font, error) {
	var f Font
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return f, errors.New(`a font is like {"number": 5, "bdf": "STARTFONT 2.1..."}, or {"number": 5, "delete": true}`)
	}
	_, err := f.check()
	return f, err
}

func (f *Font) check() (*glyphs, error) {
	if f.Number < 1 || f.Number > 255 {
		return nil, errors.New("the font needs a number from 1 to 255")
	}
	if f.Delete {
		return nil, nil
	}
	g, err := parseBDF(f.BDF)
	if err != nil {
		return nil, err
	}
	if f.Name != "" {
		g.name = f.Name
	}
	if _, err := fileName(g.name); err != nil {
		return nil, err
	}
	for _, s := range []struct {
		from *int
		to   *int
	}{{f.CharSpacing, &g.charSpacing}, {f.LineSpacing, &g.lineSpacing}} {
		if s.from != nil {
			if *s.to = *s.from; *s.to < 0 || *s.to > 255 {
				return nil, errors.New("spacings are 0 to 255 pixels")
			}
		}
	}
	return g, nil
}

// glyphs is a font in the form signs store.
type glyphs struct {
	name                             string
	height, charSpacing, lineSpacing int
	chars                            []glyph // by code
}

// glyph is a character: its rows one after another, the leftmost pixel
// first, in the highest bit.
type glyph struct {
	code, width int
	bits        []byte
}

// id is the checksum that the sign should work out (fontVersionID).
func (g *glyphs) id(number int) int64 {
	b := []byte{byte(number), byte(g.height), byte(g.charSpacing), byte(g.lineSpacing), 1, byte(len(g.chars))}
	for _, c := range g.chars {
		b = append(b, byte(c.code>>8), byte(c.code), byte(c.width))
		switch n := len(c.bits); {
		case n < 128:
			b = append(b, byte(n))
		case n < 256:
			b = append(b, 0x81, byte(n))
		default:
			b = append(b, 0x82, byte(n>>8), byte(n))
		}
		b = append(b, c.bits...)
	}
	return int64(crc16(b))
}

// drawn is a character of a BDF file: its pixels lie at x from the origin
// and y above the baseline.
type drawn struct {
	code, advance int
	x, y, w, h    int
	rows          [][]byte
}

func (d *drawn) at(x, y int) bool {
	x, y = x-d.x, d.y+d.h-1-y // y counts up from the baseline
	return x >= 0 && x < d.w && y >= 0 && y < d.h && d.rows[y][x/8]>>(7-x%8)&1 == 1
}

// ink is the first and last column with pixels in it.
func (d *drawn) ink() (left, right int, any bool) {
	for x := d.x; x < d.x+d.w; x++ {
		for y := d.y; y < d.y+d.h; y++ {
			if d.at(x, y) {
				if !any {
					left = x
				}
				right, any = x, true
				break
			}
		}
	}
	return left, right, any
}

// parseBDF reads a font file. Every character gets the height that all of
// them need together, and the empty columns that they all have at their
// sides become the space between characters.
func parseBDF(text string) (*glyphs, error) {
	if !strings.HasPrefix(strings.TrimSpace(text), "STARTFONT") {
		return nil, errors.New("the font must be a BDF file")
	}
	g := &glyphs{}
	var chars []drawn
	var cur *drawn
	advance := 0 // the font's own, for characters without one
	seen := map[int]bool{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for line := 1; sc.Scan(); line++ {
		word, rest, _ := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		bad := func() (*glyphs, error) { return nil, fmt.Errorf("line %d of the font file is not valid", line) }
		numbers := func(n int) []int {
			var out []int
			for _, s := range strings.Fields(rest) {
				x, err := strconv.Atoi(s)
				if err != nil || x < -1000 || x > 1<<21 {
					return nil
				}
				out = append(out, x)
			}
			if len(out) < n {
				return nil
			}
			return out
		}
		switch word {
		case "FONT":
			g.name = shortName(rest)
		case "FAMILY_NAME":
			if s := strings.Trim(rest, `" `); s != "" {
				g.name = shortName(s)
			}
		case "STARTCHAR":
			cur = &drawn{code: -1, advance: -1}
		case "ENCODING":
			n := numbers(1)
			if n == nil || cur == nil {
				return bad()
			}
			cur.code = n[0]
		case "DWIDTH":
			n := numbers(1)
			if n == nil || n[0] < 0 || n[0] > 255 {
				return bad()
			}
			if cur == nil {
				advance = n[0]
			} else {
				cur.advance = n[0]
			}
		case "BBX":
			n := numbers(4)
			if n == nil || cur == nil || n[0] < 0 || n[0] > 255 || n[1] < 0 || n[1] > 255 || max(n[2], n[3]) > 1000 {
				return bad()
			}
			cur.w, cur.h, cur.x, cur.y = n[0], n[1], n[2], n[3]
		case "BITMAP":
			if cur == nil {
				return bad()
			}
			for range cur.h {
				if line++; !sc.Scan() {
					return bad()
				}
				row, err := hex.DecodeString(strings.TrimSpace(sc.Text()))
				if err != nil || len(row) < (cur.w+7)/8 {
					return bad()
				}
				cur.rows = append(cur.rows, row)
			}
		case "ENDCHAR":
			if cur == nil || len(cur.rows) != cur.h {
				return bad()
			}
			if c := cur.code; (c >= 32 && c < 127 || c >= 160 && c <= 255) && !seen[c] {
				if cur.advance < 0 {
					cur.advance = advance
				}
				seen[c] = true
				chars = append(chars, *cur)
			}
			cur = nil
		}
	}
	if sc.Err() != nil {
		return nil, errors.New("the font file has a line that is too long")
	}
	slices.SortFunc(chars, func(a, b drawn) int { return a.code - b.code })
	return g, g.lay(chars)
}

func shortName(s string) string {
	// An X font name lists its properties; the family is the second.
	if p := strings.Split(s, "-"); len(p) > 13 {
		s = p[2]
	}
	return s[:min(len(s), 64)]
}

func (g *glyphs) lay(chars []drawn) error {
	bottom, top, before, after, any := 0, 0, 1<<30, 1<<30, false
	for i := range chars {
		d := &chars[i]
		left, right, ink := d.ink()
		if !ink {
			continue
		}
		before, after = min(before, left), min(after, d.advance-1-right)
		for y := d.y; y < d.y+d.h; y++ {
			for x := d.x; x < d.x+d.w; x++ {
				if d.at(x, y) {
					if !any {
						bottom, top = y, y
					}
					bottom, top, any = min(bottom, y), max(top, y), true
					break
				}
			}
		}
	}
	if !any {
		return errors.New("the font has no printable Latin-1 characters")
	}
	if g.height = top - bottom + 1; g.height > 255 {
		return errors.New("the font is higher than 255 pixels")
	}
	// Characters that reach over their neighbors have a negative space.
	g.charSpacing = max(before+after, 0)
	g.lineSpacing = max(1, (g.height*2+2)/5)
	for i := range chars {
		d := &chars[i]
		w := max(d.advance-before-after, 1)
		if w > 255 {
			return fmt.Errorf("character %d of the font is wider than 255 pixels", d.code)
		}
		c := glyph{code: d.code, width: w, bits: make([]byte, (w*g.height+7)/8)}
		for y := range g.height {
			for x := range w {
				if n := y*w + x; d.at(x+before, top-y) {
					c.bits[n/8] |= 0x80 >> (n % 8)
				}
			}
		}
		g.chars = append(g.chars, c)
	}
	return nil
}

// UploadFont stores a font on a sign, or deletes one. Nothing is written
// when the sign has it already.
func (c *Client) UploadFont(f Font) error {
	g, err := f.check()
	if err != nil {
		return err
	}
	if f.Delete {
		return c.remove(&fontTable, f.Number)
	}
	name, _ := fileName(g.name)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.filesAt = time.Time{}
	v, err := c.get(maxFontChars, signWidthPixels, signHeightPixels, charWidthPixels, charHeightPixels)
	if err != nil {
		return err
	}
	// Signs may number characters no further than this.
	most := size(v, maxFontChars)
	g.chars = slices.DeleteFunc(g.chars, func(x glyph) bool { return x.code > most })
	if len(g.chars) == 0 {
		return fmt.Errorf("the sign only has characters up to number %d", most)
	}
	row, there, err := c.pick(&fontTable, f.Number, g.id(f.Number))
	if err != nil || there {
		return err
	}
	if h, ok := v.num(charHeightPixels); ok && h > 0 && int(h) != g.height {
		return fmt.Errorf("the font is %d pixels high, but the characters of this sign are %d", g.height, h)
	}
	if h := size(v, signHeightPixels); g.height > h {
		return fmt.Errorf("the font is %d pixels high, but the sign only %d", g.height, h)
	}
	fixed, _ := v.num(charWidthPixels)
	for _, x := range g.chars {
		if fixed > 0 && x.width != int(fixed) {
			return fmt.Errorf("character %d of the font is %d pixels wide, but the characters of this sign are %d", x.code, x.width, fixed)
		}
		if w := size(v, signWidthPixels); x.width > w {
			return fmt.Errorf("character %d of the font is %d pixels wide, but the sign only %d", x.code, x.width, w)
		}
	}
	if err := c.modify(&fontTable, row); err != nil {
		return err
	}
	if err := c.writeFont(f.Number, name, row, g); err != nil {
		c.abandon(&fontTable, row)
		return err
	}
	return nil
}

func (c *Client) writeFont(number int, name []byte, row SignFile, g *glyphs) error {
	at := func(column int) string { return fontTable.at(column, row.index) }
	// Another height clears the old characters.
	if row.Height != 0 {
		if err := c.write("height", object{at(fontTable.height), 0}); err != nil {
			return err
		}
	}
	if err := c.write("height", object{at(fontTable.height), g.height}); err != nil {
		return err
	}
	if row.Number != number {
		if err := c.write("number", object{at(fontTable.number), number}); err != nil {
			return err
		}
	}
	if err := c.write("name", object{at(fontTable.name), name}); err != nil {
		return err
	}
	if err := c.write("spacing", object{at(5), g.charSpacing}, object{at(6), g.lineSpacing}); err != nil {
		return err
	}
	char := func(column int, x glyph) string {
		return fmt.Sprintf("%s.%d.%d.%d", charRow, column, row.index, x.code)
	}
	for _, x := range g.chars {
		if err := c.write(fmt.Sprintf("character %q", rune(x.code)), object{char(2, x), x.width}, object{char(3, x), x.bits}); err != nil {
			return err
		}
	}
	id, err := c.finish(&fontTable, row)
	if err != nil {
		return err
	}
	if id == g.id(number) {
		return nil
	}
	// Version 1 leaves open how the checksum is counted: compare the
	// characters themselves.
	for part := range slices.Chunk(g.chars, getSize) {
		var oids []string
		for _, x := range part {
			oids = append(oids, char(3, x))
		}
		v, err := c.get(oids...)
		if err != nil {
			return err
		}
		for i, x := range part {
			if have, _ := v.bytes(oids[i]); !bytes.HasPrefix(have, x.bits) {
				return fmt.Errorf("the sign stored something other than the font sent, first at character %q", rune(x.code))
			}
		}
	}
	return nil
}
