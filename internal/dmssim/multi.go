package dmssim

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Values of dmsMultiSyntaxError in version 1.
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
	color   byte
	spacing int // between characters; -1 for the font's own
	jl, jp  int
	flash   *flashing
}

type moving struct {
	width, step, rate int
	left, circular    bool
	delay             int // tenths of a second before a linear text starts over
	glyphs            []glyph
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
	background byte
	tokens     []token
	fields     bool
	placed     []placed // the layout, when no field can change it
}

// placed is a token with its position on the sign.
type placed struct {
	x, y, height int
	token
}

// message is a MULTI string made ready for display.
type message struct{ pages []page }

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
	colors                [10]bool
	maxPages              int
	fonts                 []*font
	defaults              defaults
	around                surroundings
}

// defaults are the objects under multiCfg.
type defaults struct {
	background, foreground, flashOn, flashOff, font, line, page, pageOn, pageOff int
}

func (m *markup) font(number int) *font {
	for _, f := range m.fonts {
		if f.number == number && f.height > 0 {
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
	start := style{font: m.font(d.font), color: byte(d.foreground), spacing: -1, jl: d.line, jp: d.page}
	st := start
	out := &message{pages: []page{{on: d.pageOn, off: d.pageOff, background: byte(d.background)}}}
	cur := &out.pages[0]
	addChar := func(c, pos int) *syntaxError {
		if st.font == nil {
			return &syntaxError{synFont, pos}
		}
		g, ok := st.font.chars[c]
		if !ok || g.width == 0 {
			return &syntaxError{synChar, pos}
		}
		cur.tokens = append(cur.tokens, token{pos: pos, style: st, glyph: g})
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
		case strings.HasPrefix(name, "cb"):
			n, ok := number(cut(2), d.background, 0, 9)
			if !ok || !m.colors[n] {
				return nil, bad
			}
			cur.background = byte(n)
		case strings.HasPrefix(name, "cf"):
			n, ok := number(cut(2), d.foreground, 0, 9)
			if !ok || !m.colors[n] {
				return nil, bad
			}
			st.color = byte(n)
		case strings.HasPrefix(name, "fo"):
			id, version, has := strings.Cut(cut(2), ",")
			n, ok := number(id, d.font, 1, 255)
			if !ok || has && id == "" {
				return nil, bad
			}
			if st.font = m.font(n); st.font == nil {
				return nil, &syntaxError{synFont, pos}
			}
			if v, err := strconv.ParseUint(version, 16, 16); has && (err != nil || len(version) != 4 || int(v) != st.font.versionID()) {
				return nil, bad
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
			id, width, _ := strings.Cut(cut(1), ",")
			n, ok := number(id, 0, 1, 11)
			w, ok2 := number(width, 0, 0, 99)
			if !ok || !ok2 {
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
			cur.tokens = append(cur.tokens, token{pos: pos, style: st, field: n, width: w})
			cur.fields = true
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
				return nil, bad
			}
			st.jl = n
		case strings.HasPrefix(name, "jp"):
			n, ok := number(cut(2), d.page, 2, 4)
			if !ok {
				return nil, bad
			}
			st.jp = n
		case strings.HasPrefix(name, "mv"):
			mv, err := m.moving(tag[2:], st, pos)
			if err != nil {
				return nil, err
			}
			cur.tokens = append(cur.tokens, token{pos: pos, style: st, move: mv})
		case strings.HasPrefix(name, "nl"):
			n, ok := number(cut(2), -1, 0, 9)
			if !ok || n > 0 && m.charHeight > 0 {
				return nil, bad
			}
			cur.tokens = append(cur.tokens, token{pos: pos, style: st, newline: true, spacing: n})
		case name == "np":
			if len(out.pages) == m.maxPages {
				return nil, &syntaxError{synPages, pos}
			}
			next := page{on: cur.on, off: cur.off, background: cur.background}
			out.pages = append(out.pages, next)
			cur = &out.pages[len(out.pages)-1]
		case strings.HasPrefix(name, "np"):
			return nil, bad
		case strings.HasPrefix(name, "pt"):
			on, off, _ := strings.Cut(cut(2), "o")
			a, ok := number(on, d.pageOn, 1, 255)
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
			// Among them the graphics, rectangles and page background of
			// later versions, and other makers' tags.
			return nil, &syntaxError{synTag, pos}
		}
	}
	for i := range out.pages {
		p := &out.pages[i]
		l, err := m.layout(p.tokens)
		if err != nil {
			return nil, err
		}
		if !p.fields {
			p.placed = l
		}
	}
	return out, nil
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
// second per step, and the text.
func (m *markup) moving(s string, st style, pos int) (*moving, *syntaxError) {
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
	if !mv.circular && head != "" && head[0] >= '0' && head[0] <= '9' {
		mv.delay, head = int(head[0]-'0')*10, head[1:]
	}
	if head == "" || head[0] != 'l' && head[0] != 'r' {
		return nil, bad
	}
	mv.left = head[0] == 'l'
	var ok [3]bool
	mv.width, ok[0] = number(head[1:], m.width, 1, m.width)
	mv.step, ok[1] = number(parts[1], 0, 1, 99)
	mv.rate, ok[2] = number(parts[2], 0, 1, 99)
	if !ok[0] || !ok[1] || !ok[2] || parts[1] == "" || parts[2] == "" || m.charWidth > 0 {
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
	return mv, nil
}

// fieldText is what a field shows.
func fieldText(id int, e surroundings) string {
	t := e.now
	switch id {
	case 1:
		return fmt.Sprintf("%2d:%02d", (t.Hour()+11)%12+1, t.Minute())
	case 2:
		return fmt.Sprintf("%02d:%02d", t.Hour(), t.Minute())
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
		return fmt.Sprintf("%02d", t.Year()%100)
	case 11:
		return strconv.Itoa(t.Year())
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

func (m *markup) layout(tokens []token) ([]placed, *syntaxError) {
	// Fields turn into characters.
	var all []token
	for _, t := range tokens {
		if t.field == 0 {
			all = append(all, t)
			continue
		}
		s := fieldText(t.field, m.around)
		for len(s) < t.width {
			s = " " + s
		}
		if t.width > 0 && len(s) > t.width {
			s = strings.Repeat("*", t.width)
		}
		for _, c := range []byte(s) {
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
			if height > m.height {
				return nil, &syntaxError{synTooBig, l.pos}
			}
		}
		top := 0
		switch block[0].jp {
		case 3:
			top = (m.height - height) / 2
		case 4:
			top = m.height - height
		}
		if m.charHeight > 0 {
			top -= top % m.charHeight
		}
		if top < bottom {
			return nil, &syntaxError{synTooBig, block[0].pos}
		}
		for k, l := range block {
			p, err := m.layoutLine(l, top+tops[k])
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
func (m *markup) layoutLine(l *textLine, top int) ([]placed, *syntaxError) {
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
			if width += t.pixels(); width > m.width {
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
			left = (m.width - width) / 2
		case 4:
			left = m.width - width
		case 5:
			if gaps := len(offsets) - 1; gaps > 0 {
				extra := (m.width - width) / unit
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
			out = append(out, placed{x: left + x, y: top + height - t.style.font.height, height: t.style.font.height, token: t})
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
func (m *markup) draw(msg *message, since time.Duration) []byte {
	pix := make([]byte, m.width*m.height)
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
		tenths %= cycle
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
	items := p.placed
	if p.fields {
		// A value that no longer fits leaves the page empty.
		items, _ = m.layout(p.tokens)
	}
	for _, it := range items {
		if f := it.style.flash; f != nil && f.on > 0 && f.off > 0 {
			t := tenths % (f.on + f.off)
			if !f.offFirst && t >= f.on || f.offFirst && t < f.off {
				continue
			}
		}
		set := func(x, y int) {
			if x >= 0 && x < m.width && y >= 0 && y < m.height {
				pix[y*m.width+x] = it.style.color
			}
		}
		if it.move != nil {
			it.move.draw(tenths, it.height, it.style.font.charSpacing, func(x, y int) { set(it.x+x, it.y+y) })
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
	return pix
}

func (mv *moving) draw(tenths, height, spacing int, set func(x, y int)) {
	length := 0
	for _, g := range mv.glyphs {
		length += g.width + spacing
	}
	if length == 0 {
		return
	}
	steps := tenths / mv.rate * mv.step
	put := func(x0 int) {
		for _, g := range mv.glyphs {
			for y := range height {
				for x := range g.width {
					if g.at(x, y) && x0+x >= 0 && x0+x < mv.width {
						set(x0+x, y)
					}
				}
			}
			x0 += g.width + spacing
		}
	}
	if mv.circular {
		loop := max(length, mv.width)
		at := steps % loop
		if mv.left {
			at = -at
		}
		for x := at - loop; x < mv.width; x += loop {
			put(x)
		}
		return
	}
	// Linear: in from one side, out on the other, a pause, and again.
	way := mv.width + length
	pause := mv.delay / mv.rate * mv.step
	at := min(steps%(way+pause), way)
	if mv.left {
		put(mv.width - at)
	} else {
		put(at - length)
	}
}
