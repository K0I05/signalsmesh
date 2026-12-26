package dmssim

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Values of dmsMultiSyntaxError. Version 2 added the last three.
const (
	synOther       = 1
	synNone        = 2
	synTag         = 3
	synTagValue    = 4
	synTooBig      = 5
	synFont        = 6
	synChar        = 7
	synNoDevice    = 8
	synDeviceError = 9
	synConflict    = 11
	synPages       = 12
	synFontID      = 13
	synGraphicID   = 14
	synGraphic     = 15
)

// syntaxError says what is wrong with a MULTI string and where: the offset
// of the character or tag.
type syntaxError struct{ code, pos int }

func (e *syntaxError) Error() string { return fmt.Sprintf("%s at %d", syntaxNames[e.code], e.pos) }

type flashing struct {
	on, off  int // tenths of a second
	offFirst bool
}

// style is what the tags before a character say about it.
type style struct {
	font    *font
	color   rgb
	spacing int // between characters; -1 for the font's own
	jl, jp  int
	flash   *flashing
}

type moving struct {
	width, step, rate int
	left, circular    bool
	delay             int // tenths of a second before a linear text starts over
	glyphs            []glyph
	spacing           int // between characters
}

// token is one thing on a page: a character, a field, moving text, or the
// start of a new line.
type token struct {
	pos     int
	style   style
	glyph   glyph
	field   int // 1 and up
	width   int // of a field, in characters; 0 as needed
	move    *moving
	newline bool
	spacing int // before the new line; -1 for the font's own
}

type page struct {
	on, off    int // tenths of a second
	background rgb
	regions    []region
}

// region is a part of the page that text is laid out in: the whole of it,
// or a text rectangle of version 2, with what is drawn under the text.
type region struct {
	box
	pos    int // of its tag
	shapes []shape
	tokens []token
	fields bool
	placed []placed // the layout, when no field can change it
}

// box is a rectangle on the sign; the top left pixel is 0, 0.
type box struct{ x, y, w, h int }

func (b box) overlaps(o box) bool {
	return b.x < o.x+o.w && o.x < b.x+b.w && b.y < o.y+o.h && o.y < b.y+b.h
}

// placed is a token with its position on the sign.
type placed struct {
	x, y, height int
	token
}

// message is a MULTI string made ready for display.
type message struct {
	pages    []page
	fonts    map[*font]bool
	graphics map[*graphic]bool
}

// fields are the fields in it, in order.
func (m *message) fields() []token {
	var out []token
	for _, p := range m.pages {
		for _, r := range p.regions {
			for _, t := range r.tokens {
				if t.field > 0 {
					out = append(out, t)
				}
			}
		}
	}
	return out
}

// surroundings are what fields in a message show.
type surroundings struct {
	now         time.Time // local time of the sign
	temperature int       // °C
	speed       int       // km/h
	speedSensor int       // 0 none, 1 working, 2 failed
}

// markup knows what the sign can show, for reading MULTI strings.
type markup struct {
	width, height         int
	charWidth, charHeight int // of a character module; 0 for none
	version, scheme       int
	maxPages              int
	fonts                 []*font
	graphics              []*graphic
	defaults              defaults
	around                surroundings
}

// defaults are the objects under multiCfg.
type defaults struct {
	background, foreground, flashOn, flashOff, font, line, page, pageOn, pageOff int
}

func (m *markup) font(number int) *font {
	for _, f := range m.fonts {
		if f.number == number && f.height > 0 && f.usable() {
			return f
		}
	}
	return nil
}

// number reads digits; nothing gives the default.
func number(s string, def, low, high int) (int, bool) {
	if s == "" {
		return def, true
	}
	n, err := strconv.ParseUint(s, 10, 31)
	return int(n), err == nil && int(n) >= low && int(n) <= high
}

// parse reads a MULTI string and lays it out, so that everything wrong with
// it shows up here.
func (m *markup) parse(text []byte) (*message, *syntaxError) {
	d := m.defaults
	start := style{font: m.font(d.font), color: m.byDefault(d.foreground), spacing: -1, jl: d.line, jp: d.page}
	st := start
	face := box{w: m.width, h: m.height}
	out := &message{pages: []page{{on: d.pageOn, off: d.pageOff, background: m.byDefault(d.background), regions: []region{{box: face}}}},
		fonts: map[*font]bool{}, graphics: map[*graphic]bool{}}
	cur := &out.pages[0]
	here := func() *region { return &cur.regions[len(cur.regions)-1] }
	put := func(t token) {
		r := here()
		r.tokens = append(r.tokens, t)
		r.fields = r.fields || t.field > 0
		if t.style.font != nil {
			out.fonts[t.style.font] = true
		}
	}
	addChar := func(c, pos int) *syntaxError {
		if st.font == nil {
			return &syntaxError{synFont, pos}
		}
		g, ok := st.font.chars[c]
		if !ok || g.width == 0 {
			return &syntaxError{synChar, pos}
		}
		put(token{pos: pos, style: st, glyph: g})
		return nil
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c != '[' && c != ']' {
			if err := addChar(int(c), i); err != nil {
				return nil, err
			}
			continue
		}
		if i+1 < len(text) && text[i+1] == c {
			if err := addChar(int(c), i); err != nil {
				return nil, err
			}
			i++
			continue
		}
		end := strings.IndexByte(string(text[i:]), ']')
		if c == ']' || end < 0 {
			return nil, &syntaxError{synTag, i}
		}
		pos, tag := i, string(text[i+1:i+end])
		i += end
		bad := &syntaxError{synTagValue, pos}
		name := strings.ToLower(tag)
		cut := func(n int) string { return name[n:] }
		switch {
		case strings.HasPrefix(name, "cb"), m.version > 1 && strings.HasPrefix(name, "pb"):
			c, ok := m.color(cut(2), d.background)
			if !ok {
				return nil, bad
			}
			if name[0] == 'p' && cur.started() {
				return nil, &syntaxError{synConflict, pos}
			}
			cur.background = c
		case strings.HasPrefix(name, "cf"):
			c, ok := m.color(cut(2), d.foreground)
			if !ok {
				return nil, bad
			}
			st.color = c
		case m.version > 1 && strings.HasPrefix(name, "cr"):
			p := strings.SplitN(cut(2), ",", 5)
			if len(p) < 5 || p[4] == "" {
				return nil, bad
			}
			b, ok := m.box(p[:4])
			c, ok2 := m.color(p[4], 0)
			if !ok || !ok2 {
				return nil, bad
			}
			r := here()
			r.shapes = append(r.shapes, shape{box: b, pos: pos, fill: c})
		case m.version > 1 && strings.HasPrefix(name, "tr"):
			b, ok := m.box(strings.Split(cut(2), ","))
			w, h := max(m.charWidth, 1), max(m.charHeight, 1)
			if !ok || b.x%w != 0 || b.w%w != 0 || b.y%h != 0 || b.h%h != 0 {
				return nil, bad
			}
			cur.regions = append(cur.regions, region{box: b, pos: pos})
		case m.version > 1 && m.charHeight == 0 && len(name) > 1 && name[0] == 'g' && name[1] >= '0' && name[1] <= '9':
			g, x, y, err := m.graphic(cut(1), pos)
			if err != nil {
				return nil, err
			}
			r := here()
			r.shapes = append(r.shapes, shape{box: box{x, y, g.width, g.height}, pos: pos, pixels: g.pixels(m, st.color), flash: st.flash})
			out.graphics[g] = true
		case strings.HasPrefix(name, "fo"):
			// The checksum came with version 2.
			id, version, has := strings.Cut(cut(2), ",")
			n, ok := number(id, d.font, 1, 255)
			if !ok || has && m.version < 2 {
				return nil, bad
			}
			if st.font = m.font(n); st.font == nil {
				return nil, &syntaxError{synFont, pos}
			}
			if v, err := strconv.ParseUint(version, 16, 16); has && (err != nil || len(version) != 4) {
				return nil, bad
			} else if has && int(v) != st.font.versionID() {
				return nil, &syntaxError{synFontID, pos}
			}
		case strings.HasPrefix(name, "fl"):
			f, ok := m.flash(cut(2))
			if !ok {
				return nil, bad
			}
			st.flash = f
		case name == "/fl":
			st.flash = nil
		case len(name) > 1 && name[0] == 'f' && name[1] >= '0' && name[1] <= '9':
			id, width, has := strings.Cut(cut(1), ",")
			last, least, most := 11, 1, 99
			if m.version > 1 {
				last = len(fieldFormats) - 1
			}
			n, ok := number(id, 0, 1, 99)
			if !ok {
				return nil, bad
			}
			if n > last {
				return nil, &syntaxError{synTag, pos}
			}
			if m.version > 1 {
				least, most = fieldFormats[n].least, fieldFormats[n].most
			}
			w, ok := number(width, 0, least, most)
			if !ok || has && width == "" {
				return nil, bad
			}
			if n == 5 || n == 6 {
				switch m.around.speedSensor {
				case 0:
					return nil, &syntaxError{synNoDevice, pos}
				case 2:
					return nil, &syntaxError{synDeviceError, pos}
				}
			}
			if st.font == nil {
				return nil, &syntaxError{synFont, pos}
			}
			if w == 0 && m.version < 2 {
				w = fieldFormats[n].usual
			}
			put(token{pos: pos, style: st, field: n, width: w})
		case strings.HasPrefix(name, "hc"):
			n, err := strconv.ParseUint(cut(2), 16, 16)
			if err != nil || n == 0 {
				return nil, bad
			}
			if err := addChar(int(n), pos); err != nil {
				return nil, err
			}
		case strings.HasPrefix(name, "jl"):
			n, ok := number(cut(2), d.line, 2, 5)
			if !ok {
				return nil, m.badJustification(pos)
			}
			st.jl = n
		case strings.HasPrefix(name, "jp"):
			n, ok := number(cut(2), d.page, 2, 4)
			if !ok {
				return nil, m.badJustification(pos)
			}
			st.jp = n
		case strings.HasPrefix(name, "mv"):
			mv, err := m.moving(tag[2:], st, pos, here().w)
			if err != nil {
				return nil, err
			}
			put(token{pos: pos, style: st, move: mv})
		case strings.HasPrefix(name, "nl"):
			n, ok := number(cut(2), -1, 0, 99)
			if !ok || n > 0 && m.charHeight > 0 {
				return nil, bad
			}
			put(token{pos: pos, style: st, newline: true, spacing: n})
		case name == "np":
			if len(out.pages) == m.maxPages {
				return nil, &syntaxError{synPages, pos}
			}
			next := page{on: cur.on, off: cur.off, background: cur.background, regions: []region{{box: face}}}
			out.pages = append(out.pages, next)
			cur = &out.pages[len(out.pages)-1]
		case strings.HasPrefix(name, "np"):
			return nil, bad
		case strings.HasPrefix(name, "pt"):
			on, off, _ := strings.Cut(cut(2), "o")
			a, ok := number(on, d.pageOn, m.version-1, 255)
			b, ok2 := number(off, d.pageOff, 0, 255)
			if !ok || !ok2 {
				return nil, bad
			}
			cur.on, cur.off = a, b
		case strings.HasPrefix(name, "sc"):
			n, ok := number(cut(2), -1, 0, 99)
			if !ok || n < 0 || n > 0 && m.charWidth > 0 {
				return nil, bad
			}
			st.spacing = n
		case name == "/sc":
			st.spacing = -1
		default:
			// Among them other makers' tags and, in version 1, the graphics,
			// rectangles and page background of later versions.
			return nil, &syntaxError{synTag, pos}
		}
	}
	for i := range out.pages {
		placed := make([][]placed, len(out.pages[i].regions))
		for j := range out.pages[i].regions {
			r := &out.pages[i].regions[j]
			l, err := m.layout(r)
			if err != nil {
				return nil, err
			}
			if !r.fields {
				r.placed = l
			}
			placed[j] = l
		}
		if err := covered(out.pages[i].regions, placed); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// badJustification is the error for one that the sign doesn't have.
func (m *markup) badJustification(pos int) *syntaxError {
	if m.version > 1 {
		return &syntaxError{synTag, pos}
	}
	return &syntaxError{synTagValue, pos}
}

// started reports whether anything is on the page yet.
func (p *page) started() bool {
	for _, r := range p.regions {
		if len(r.shapes) > 0 || slices.ContainsFunc(r.tokens, func(t token) bool { return !t.newline }) {
			return true
		}
	}
	return false
}

// covered finds what is put over something that flashes or moves, which
// version 2 forbids. Each region has the layout of its text.
func covered(regions []region, text [][]placed) *syntaxError {
	var busy []box
	over := func(b box, pos int) *syntaxError {
		if slices.ContainsFunc(busy, b.overlaps) {
			return &syntaxError{synConflict, pos}
		}
		return nil
	}
	for i, r := range regions {
		if i > 0 {
			if err := over(r.box, r.pos); err != nil {
				return err
			}
		}
		for _, s := range r.shapes {
			if err := over(s.box, s.pos); err != nil {
				return err
			}
			if s.flash.flashes() {
				busy = append(busy, s.box)
			}
		}
		var next []box
		for _, t := range text[i] {
			b := box{t.x, t.y, t.pixels(), t.height}
			if err := over(b, t.pos); err != nil {
				return err
			}
			if t.style.flash.flashes() || t.move != nil {
				next = append(next, b)
			}
		}
		busy = append(busy, next...)
	}
	return nil
}

// flash reads what follows [fl: nothing, t<on>o<off> or o<off>t<on>.
func (m *markup) flash(s string) (*flashing, bool) {
	f := &flashing{on: m.defaults.flashOn, off: m.defaults.flashOff}
	if s == "" {
		return f, true
	}
	second := "o"
	if s[0] == 'o' {
		f.offFirst, second = true, "t"
	} else if s[0] != 't' {
		return nil, false
	}
	a, b, _ := strings.Cut(s[1:], second)
	if f.offFirst {
		a, b = b, a
	}
	var ok, ok2 bool
	f.on, ok = number(a, f.on, 0, 99)
	f.off, ok2 = number(b, f.off, 0, 99)
	return f, ok && ok2
}

// moving reads what follows [mv: the type (c for circular, or l and
// perhaps a delay), the direction, width, pixels per step, tenths of a
// second per step, and the text. The room it has is in pixels.
func (m *markup) moving(s string, st style, pos, room int) (*moving, *syntaxError) {
	bad := &syntaxError{synTagValue, pos}
	parts := strings.SplitN(s, ",", 4)
	if len(parts) != 4 {
		return nil, bad
	}
	head := strings.ToLower(parts[0])
	mv := &moving{}
	switch {
	case strings.HasPrefix(head, "c"):
		mv.circular = true
	case !strings.HasPrefix(head, "l"):
		return nil, bad
	}
	head = head[1:]
	at := strings.IndexAny(head, "lr")
	if at < 0 || mv.circular && at > 0 {
		return nil, bad
	}
	var ok [4]bool
	mv.delay, ok[3] = number(head[:at], 0, 0, 99)
	mv.left = head[at] == 'l'
	mv.width, ok[0] = number(head[at+1:], room, 1, room)
	mv.step, ok[1] = number(parts[1], 0, 1, 99)
	mv.rate, ok[2] = number(parts[2], 0, 1, 99)
	if ok != [4]bool{true, true, true, true} || parts[1] == "" || parts[2] == "" || m.charWidth > 0 {
		return nil, bad
	}
	if st.font == nil {
		return nil, &syntaxError{synFont, pos}
	}
	for _, c := range []byte(parts[3]) {
		g, ok := st.font.chars[int(c)]
		if !ok || g.width == 0 {
			return nil, &syntaxError{synChar, pos}
		}
		mv.glyphs = append(mv.glyphs, g)
	}
	if mv.spacing = st.spacing; mv.spacing < 0 {
		mv.spacing = st.font.charSpacing
	}
	return mv, nil
}

// fieldFormats says how wide each field may be, by its number, and what
// fills it when the value is shorter or doesn't fit. Version 2 added the
// last two. Version 1 has only the usual widths, which apply when a tag
// gives none, and allows any other; the rest is as in version 2.
var fieldFormats = []struct {
	least, most, usual int
	fill, overflow     string
}{{}, {5, 5, 5, " ", ""}, {5, 5, 5, "0", ""}, {2, 3, 3, " ", " "}, {2, 3, 3, " ", " "}, {2, 3, 3, " ", "-"}, {2, 3, 2, " ", "-"}, {3, 3, 3, "", ""},
	{2, 2, 2, "0", ""}, {2, 2, 2, "0", ""}, {2, 2, 2, "0", ""}, {4, 4, 4, "0", ""}, {8, 8, 8, " ", ""}, {8, 8, 8, " ", ""}}

// fieldText is what a field shows, in a number of characters or, with 0,
// in as many as it needs.
func fieldText(id, width int, e surroundings) string {
	f, s := fieldFormats[id], fieldValue(id, e)
	if width == 0 && f.least == f.most {
		width = f.least
	}
	if len(s) > cmp.Or(width, f.most) {
		return strings.Repeat(f.overflow, cmp.Or(width, f.most))
	}
	s = strings.Repeat(f.fill, max(min(width, f.most)-len(s), 0)) + s
	return strings.Repeat(" ", max(width-len(s), 0)) + s
}

func fieldValue(id int, e surroundings) string {
	t := e.now
	switch id {
	case 1:
		return t.Format("3:04")
	case 2:
		return t.Format("15:04")
	case 3:
		return strconv.Itoa(e.temperature)
	case 4:
		return strconv.Itoa(int(math.Round(float64(e.temperature)*1.8 + 32)))
	case 5:
		return strconv.Itoa(e.speed)
	case 6:
		return strconv.Itoa(int(float64(e.speed)*0.621371 + 0.5))
	case 7:
		return strings.ToUpper(t.Weekday().String()[:3])
	case 8:
		return strconv.Itoa(t.Day())
	case 9:
		return strconv.Itoa(int(t.Month()))
	case 10:
		return t.Format("06")
	case 11:
		return strconv.Itoa(t.Year())
	case 12:
		return t.Format("3:04 PM")
	case 13:
		return t.Format("3:04 pm")
	}
	return ""
}

// spaceBetween is the average of two spacings, rounded up.
func spaceBetween(a, b int) int { return (a + b + 1) / 2 }

type textLine struct {
	spacing int // before it; -1 for the fonts' own
	font    *font
	tokens  []token
	jp      int
	pos     int
}

func (l *textLine) height() int {
	h := 0
	if len(l.tokens) == 0 && l.font != nil {
		h = l.font.height
	}
	for _, t := range l.tokens {
		h = max(h, t.style.font.height)
	}
	return h
}

func (l *textLine) lineSpacing() int {
	s := 0
	if len(l.tokens) == 0 && l.font != nil {
		s = l.font.lineSpacing
	}
	for _, t := range l.tokens {
		s = max(s, t.style.font.lineSpacing)
	}
	return s
}

func (t *token) pixels() int {
	if t.move != nil {
		return t.move.width
	}
	return t.glyph.width
}

func (m *markup) layout(r *region) ([]placed, *syntaxError) {
	// Fields turn into characters.
	var all []token
	for _, t := range r.tokens {
		if t.field == 0 {
			all = append(all, t)
			continue
		}
		for _, c := range []byte(fieldText(t.field, t.width, m.around)) {
			g, ok := t.style.font.chars[int(c)]
			if !ok {
				return nil, &syntaxError{synChar, t.pos}
			}
			all = append(all, token{pos: t.pos, style: t.style, glyph: g})
		}
	}
	// Lines, in blocks by page justification.
	lines := []*textLine{}
	cur := &textLine{spacing: -1}
	for _, t := range all {
		switch {
		case t.newline:
			if cur.jp == 0 {
				cur.jp, cur.font, cur.pos = t.style.jp, t.style.font, t.pos
			}
			lines = append(lines, cur)
			cur = &textLine{spacing: t.spacing, font: t.style.font, pos: t.pos, jp: t.style.jp}
			continue
		case len(cur.tokens) > 0 && t.style.jp != cur.jp:
			lines = append(lines, cur)
			cur = &textLine{spacing: -1}
		}
		if len(cur.tokens) == 0 {
			cur.jp, cur.pos = t.style.jp, t.pos
		}
		cur.tokens = append(cur.tokens, t)
	}
	// A new line at the very end that nothing follows takes no room.
	if len(cur.tokens) > 0 {
		lines = append(lines, cur)
	}
	var out []placed
	bottom := 0
	for i := 0; i < len(lines); {
		j := i + 1
		for j < len(lines) && lines[j].jp == lines[i].jp {
			j++
		}
		if j < len(lines) && lines[j].jp < lines[i].jp {
			return nil, &syntaxError{synConflict, lines[j].pos}
		}
		block := lines[i:j]
		tops, height := make([]int, len(block)), 0
		for k, l := range block {
			if k > 0 {
				gap := l.spacing
				if m.charHeight > 0 {
					gap = 0 // the rows of modules decide
				} else if gap < 0 {
					gap = spaceBetween(block[k-1].lineSpacing(), l.lineSpacing())
				}
				height += gap
			}
			tops[k] = height
			height += l.height()
			if height > r.h {
				return nil, &syntaxError{synTooBig, l.pos}
			}
		}
		top := 0
		switch block[0].jp {
		case 3:
			top = (r.h - height) / 2
		case 4:
			top = r.h - height
		}
		if m.charHeight > 0 {
			top -= top % m.charHeight
		}
		if top < bottom {
			return nil, &syntaxError{synTooBig, block[0].pos}
		}
		for k, l := range block {
			p, err := m.layoutLine(l, r.box, top+tops[k])
			if err != nil {
				return nil, err
			}
			out = append(out, p...)
		}
		bottom, i = top+height, j
	}
	return out, nil
}

// layoutLine places the characters of a line: a left part, a center part
// and a right part, or one part spread over the full width.
func (m *markup) layoutLine(l *textLine, r box, top int) ([]placed, *syntaxError) {
	var out []placed
	height := l.height()
	end := 0
	for i := 0; i < len(l.tokens); {
		jl := l.tokens[i].style.jl
		var offsets []int
		width, j := 0, i
		for ; j < len(l.tokens) && l.tokens[j].style.jl == jl; j++ {
			t := &l.tokens[j]
			if j > i {
				width += m.charSpace(&l.tokens[j-1], t)
			}
			offsets = append(offsets, width)
			if width += t.pixels(); width > r.w {
				return nil, &syntaxError{synTooBig, t.pos}
			}
		}
		if j < len(l.tokens) && l.tokens[j].style.jl < jl || jl == 5 && (i > 0 || j < len(l.tokens)) {
			return nil, &syntaxError{synConflict, l.tokens[min(j, len(l.tokens)-1)].pos}
		}
		unit := max(m.charWidth, 1)
		left := 0
		switch jl {
		case 3:
			left = (r.w - width) / 2
		case 4:
			left = r.w - width
		case 5:
			if gaps := len(offsets) - 1; gaps > 0 {
				extra := (r.w - width) / unit
				for k := range offsets {
					offsets[k] += extra * k / gaps * unit
				}
			}
		}
		left -= left % unit
		if left < end {
			return nil, &syntaxError{synTooBig, l.tokens[i].pos}
		}
		for k, x := range offsets {
			t := l.tokens[i+k]
			// Characters of different heights stand on the same line.
			out = append(out, placed{x: r.x + left + x, y: r.y + top + height - t.style.font.height, height: t.style.font.height, token: t})
		}
		end, i = left+width, j
	}
	return out, nil
}

func (m *markup) charSpace(a, b *token) int {
	if m.charWidth > 0 {
		return 0
	}
	if b.style.spacing >= 0 {
		return b.style.spacing
	}
	return spaceBetween(a.style.font.charSpacing, b.style.font.charSpacing)
}

// draw paints what the message looks like some time after it came up: a
// color per pixel, by rows, where 0 is off.
func (m *markup) draw(msg *message, since time.Duration) []rgb {
	pix := make([]rgb, m.width*m.height)
	if msg == nil {
		return pix
	}
	tenths := int(since / (100 * time.Millisecond))
	p := &msg.pages[0]
	if len(msg.pages) > 1 {
		cycle := 0
		for _, q := range msg.pages {
			cycle += q.on + q.off
		}
		tenths %= max(cycle, 1)
		for i := range msg.pages {
			p = &msg.pages[i]
			if tenths < p.on+p.off {
				break
			}
			tenths -= p.on + p.off
		}
		if tenths >= p.on {
			return pix
		}
	}
	for i := range pix {
		pix[i] = p.background
	}
	for i := range p.regions {
		m.drawRegion(&p.regions[i], pix, p.background, tenths)
	}
	return pix
}

// flashes reports whether it does: a time of zero turns it off.
func (f *flashing) flashes() bool { return f != nil && f.on > 0 && f.off > 0 }

// lit reports whether something that may be flashing shows.
func (f *flashing) lit(tenths int) bool {
	if !f.flashes() {
		return true
	}
	t := tenths % (f.on + f.off)
	if f.offFirst {
		return t >= f.off
	}
	return t < f.on
}

func (m *markup) drawRegion(r *region, pix []rgb, background rgb, tenths int) {
	for i := range r.shapes {
		if r.shapes[i].flash.lit(tenths) {
			r.shapes[i].draw(pix, m.width, background)
		}
	}
	items := r.placed
	if r.fields {
		// A value that no longer fits leaves it empty.
		items, _ = m.layout(r)
	}
	for _, it := range items {
		if !it.style.flash.lit(tenths) {
			continue
		}
		set := func(x, y int) {
			if x >= 0 && x < m.width && y >= 0 && y < m.height {
				pix[y*m.width+x] = it.style.color
			}
		}
		if it.move != nil {
			it.move.draw(tenths, it.height, func(x, y int) { set(it.x+x, it.y+y) })
			continue
		}
		for y := range it.height {
			for x := range it.glyph.width {
				if it.glyph.at(x, y) {
					set(it.x+x, it.y+y)
				}
			}
		}
	}
}

func (mv *moving) draw(tenths, height int, set func(x, y int)) {
	length := -mv.spacing
	for _, g := range mv.glyphs {
		length += g.width + mv.spacing
	}
	put := func(x0 int) {
		for _, g := range mv.glyphs {
			for y := range height {
				for x := range g.width {
					if g.at(x, y) && x0+x >= 0 && x0+x < mv.width {
						set(x0+x, y)
					}
				}
			}
			x0 += g.width + mv.spacing
		}
	}
	// It starts with its first character at the left edge or, when it moves
	// to the right, with its last one at the right edge.
	at, way := 0, 1
	if mv.left {
		way = -1
	} else {
		at = mv.width - length
	}
	if mv.circular {
		// One copy follows another.
		loop := length + mv.spacing
		if loop <= 0 {
			return
		}
		at = (at + way*(tenths/mv.rate*mv.step)) % loop
		for x := at - loop; x < mv.width; x += loop {
			put(x)
		}
		return
	}
	// Linear: until the other end shows, a pause, and again. Text that fits
	// stays where it is.
	hidden := max(length-mv.width, 0)
	steps := (hidden + mv.step - 1) / mv.step
	tenths %= steps*mv.rate + max(mv.delay, mv.rate)
	put(at + way*min(tenths/mv.rate*mv.step, hidden))
}
