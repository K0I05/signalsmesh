package ntcip

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strconv"
	"time"
)

// SignInfo says what a sign can show, so that a message can be written and
// previewed away from it. Sizes are in pixels.
type SignInfo struct {
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
	// CharWidth and CharHeight are the size of a character module, for signs
	// that are made of them.
	CharWidth  int  `json:"charWidth,omitempty"`
	CharHeight int  `json:"charHeight,omitempty"`
	Beacons    bool `json:"beacons"`
	// Color is what text has unless told otherwise, as #rrggbb.
	Color string `json:"color"`
	// Font, Line and Page are the font and justification of messages that
	// name none.
	Font     int        `json:"font,omitempty"`
	Line     int        `json:"line,omitempty"`
	Page     int        `json:"page,omitempty"`
	Fonts    []FileInfo `json:"fonts"`
	Graphics []FileInfo `json:"graphics,omitempty"` // left out by signs that can't have any
}

// FileInfo is a font or graphic that messages can use.
type FileInfo struct {
	Number      int    `json:"number"`
	Name        string `json:"name"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height"`
	CharSpacing int    `json:"charSpacing,omitempty"`
	LineSpacing int    `json:"lineSpacing,omitempty"`
}

const (
	beaconType        = dms + ".1.8.0"
	monochromeColor   = dms + ".2.7.0"
	defaultForeground = dms + ".4.2.0"
	defaultFont       = dms + ".4.5.0"
	defaultLine       = dms + ".4.6.0"
	defaultPage       = dms + ".4.7.0"
	defaultRGB        = dms + ".4.13.0" // foreground
)

// Pictures of fonts and graphics are attributes, which hold 16 KiB.
const maxPicture = 16 << 10

// picturesFor is how long reading them may keep the sign from other work;
// the rest follows the next time.
const picturesFor = 10 * time.Second

// SignAttributes describes the sign for whoever writes messages: "sign" is
// a SignInfo, "sign.font.<number>" the characters of a font (each as
// "<width>:<bitmap in base64>") and "sign.graphic.<number>" a picture. It
// goes by the fonts and graphics that ReadSign listed last, and is nil when
// nothing is new since the last call. With an error, what it returns still
// counts as given.
func (c *Client) SignAttributes() (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.described || c.lists == nil {
		return nil, nil
	}
	v, err := c.get(signWidthPixels, signHeightPixels, charWidthPixels, charHeightPixels, beaconType, maxFontChars, colorScheme,
		monochromeColor, defaultForeground, defaultRGB, defaultFont, defaultLine, defaultPage, maxGraphics, graphicBlockSize)
	if err != nil {
		return nil, err
	}
	num := func(oid string) int { n, _ := v.num(oid); return int(n) }
	info := SignInfo{Width: num(signWidthPixels), Height: num(signHeightPixels), CharWidth: num(charWidthPixels), CharHeight: num(charHeightPixels),
		Beacons: num(beaconType) > 2, // 1 is other, 2 none
		Font:    num(defaultFont), Line: num(defaultLine), Page: num(defaultPage), Fonts: []FileInfo{}}
	colors := signColors(v)
	info.Color = fmt.Sprintf("#%02x%02x%02x", colors.text.R, colors.text.G, colors.text.B)
	if num(maxGraphics) > 0 && info.CharWidth == 0 && info.CharHeight == 0 {
		info.Graphics = []FileInfo{}
	}
	out := map[string]any{}
	until := time.Now().Add(picturesFor)
	all := true
	// picture reads one unless it is as it was.
	picture := func(t *fileTable, f SignFile, read func() (any, error)) error {
		key := fmt.Sprintf("sign.%s.%d", t.what, f.Number)
		if was, ok := c.pictures[key]; ok && was == f.version() {
			return nil
		}
		if time.Now().After(until) || c.urgent.Load() > 0 {
			all = false
			return nil
		}
		p, err := read()
		if err != nil {
			return fmt.Errorf("could not read %s %d of the sign: %w", t.what, f.Number, err)
		}
		out[key] = p
		c.pictures[key] = f.version()
		return nil
	}
	if c.pictures == nil {
		c.pictures = map[string]SignFile{}
	}
	for _, f := range c.lists[&fontTable] {
		if !f.showable() {
			continue
		}
		s, err := c.get(fontTable.at(5, f.index), fontTable.at(6, f.index))
		if err != nil {
			return out, err
		}
		between, _ := s.num(fontTable.at(5, f.index))
		lines, _ := s.num(fontTable.at(6, f.index))
		info.Fonts = append(info.Fonts, FileInfo{Number: f.Number, Name: f.Name, Height: f.Height, CharSpacing: int(between), LineSpacing: int(lines)})
		if err := picture(&fontTable, f, func() (any, error) { return c.fontPicture(f, num(maxFontChars)) }); err != nil {
			return out, err
		}
	}
	if info.Graphics != nil {
		for _, f := range c.lists[&graphicTable] {
			if !f.showable() {
				continue
			}
			info.Graphics = append(info.Graphics, FileInfo{Number: f.Number, Name: f.Name, Width: f.Width, Height: f.Height})
			if err := picture(&graphicTable, f, func() (any, error) { return c.graphicPicture(f, num(graphicBlockSize), colors) }); err != nil {
				return out, err
			}
		}
	}
	out["sign"] = info
	c.described = all
	return out, nil
}

// version is what tells one font or graphic from another. Its state
// changes as messages use it.
func (f SignFile) version() SignFile {
	f.status, f.Permanent = 0, false
	return f
}

// showable reports whether messages can use it now.
func (f SignFile) showable() bool {
	switch f.status {
	case 0, fileReady, fileInUse, filePermanent, fileUnmanaged:
		return f.Height > 0
	}
	return false
}

// fontPicture reads the characters of a font. One that is too large for an
// attribute is left out.
func (c *Client) fontPicture(f SignFile, most int) (any, error) {
	if most <= 0 {
		most = 255
	}
	at := func(column, code int) string { return fmt.Sprintf("%s.%d.%d.%d", charRow, column, f.index, code) }
	var codes []int
	var oids []string
	for code := 32; code <= min(most, 255); code++ {
		if code < 127 || code >= 160 {
			codes = append(codes, code)
			oids = append(oids, at(2, code))
			// Another font may have been in this row, without the character.
			delete(c.missing, at(2, code))
			delete(c.missing, at(3, code))
		}
	}
	widths, err := c.get(oids...)
	if err != nil {
		return nil, err
	}
	oids = oids[:0]
	for _, code := range codes {
		if w, _ := widths.num(at(2, code)); w > 0 {
			oids = append(oids, at(3, code))
		}
	}
	bits, err := c.get(oids...)
	if err != nil {
		return nil, err
	}
	for _, last := range []int{255, 126} {
		chars := map[string]string{}
		for _, code := range codes {
			w, _ := widths.num(at(2, code))
			if b, ok := bits.bytes(at(3, code)); ok && w > 0 && code <= last {
				chars[string(rune(code))] = strconv.Itoa(int(w)) + ":" + base64.StdEncoding.EncodeToString(b)
			}
		}
		if fits(chars) {
			return chars, nil
		}
	}
	return map[string]string{}, nil
}

func fits(v any) bool {
	b, err := json.Marshal(v)
	return err == nil && len(b) <= maxPicture
}

// GraphicPicture is what a graphic looks like. Where Tint is set, its
// shades of white take the color of the text.
type GraphicPicture struct {
	PNG  []byte `json:"png,omitempty"` // left out when it is too large
	Tint bool   `json:"tint,omitempty"`
}

func (c *Client) graphicPicture(f SignFile, block int, colors palette) (any, error) {
	kindOID, enabledOID, throughOID := graphicTable.at(6, f.index), graphicTable.at(8, f.index), graphicTable.at(9, f.index)
	v, err := c.get(kindOID, enabledOID, throughOID)
	if err != nil {
		return nil, err
	}
	kind, _ := v.num(kindOID)
	enabled, _ := v.num(enabledOID)
	through, _ := v.bytes(throughOID)
	n := f.Width * f.Height
	size := n
	switch kind {
	case oneBit:
		size = (n + 7) / 8
	case fullRGB:
		size = 3 * n
	}
	if block < 1 || n < 1 || size > maxImagePixels {
		return GraphicPicture{}, nil
	}
	var oids []string
	for i := 0; i*block < size; i++ {
		oids = append(oids, fmt.Sprintf("%s.%d.%d", graphicBlock, f.index, i+1))
	}
	var bits []byte
	// One at a time: a block may fill a packet.
	for _, oid := range oids {
		if v, err = c.get(oid); err != nil {
			return nil, err
		}
		b, _ := v.bytes(oid)
		bits = append(bits, append(b, make([]byte, max(block-len(b), 0))...)[:block]...)
	}
	img := image.NewNRGBA(image.Rect(0, 0, f.Width, f.Height))
	first := byte(0)
	if len(through) > 0 {
		first = through[0]
	}
	for i := range n {
		var p color.NRGBA
		var clear bool
		switch kind {
		case oneBit:
			bit := bits[i/8] >> (7 - i%8) & 1
			p, clear = color.NRGBA{bit * 255, bit * 255, bit * 255, 255}, bit == first
		case shades:
			p, clear = color.NRGBA{bits[i], bits[i], bits[i], 255}, bits[i] == first
		case fullRGB:
			p = color.NRGBA{bits[3*i+2], bits[3*i+1], bits[3*i], 255}
			clear = len(through) >= 3 && [3]byte(through) == [3]byte{p.R, p.G, p.B}
		default:
			p, clear = colors.numbered(int(bits[i])), bits[i] == first
		}
		if !clear || enabled != 1 {
			img.SetNRGBA(i%f.Width, i/f.Width, p)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return nil, err
	}
	p := GraphicPicture{PNG: b.Bytes(), Tint: kind == oneBit || kind == shades}
	if !fits(p) {
		p.PNG = nil
	}
	return p, nil
}

// palette is how a sign's colors look on a screen.
type palette struct{ text color.NRGBA }

func (palette) numbered(n int) color.NRGBA {
	if n < 0 || n >= len(tenColors) {
		n = 0
	}
	c := tenColors[n]
	return color.NRGBA{uint8(c[0]), uint8(c[1]), uint8(c[2]), 255}
}

// signColors works out the color of text. Signs with one color say which
// in version 2; before, it is nearly always amber, the ninth color.
func signColors(v values) palette {
	amber := palette{}.numbered(9)
	scheme, known := v.num(colorScheme)
	rgb, _ := v.bytes(defaultRGB)
	number, has := v.num(defaultForeground)
	if len(rgb) == 1 {
		number, has = int64(rgb[0]), true
	}
	switch {
	case scheme == fullRGB && len(rgb) == 3:
		return palette{color.NRGBA{rgb[0], rgb[1], rgb[2], 255}}
	case scheme == oneBit || scheme == shades:
		if m, ok := v.bytes(monochromeColor); ok && len(m) >= 3 && (m[0]|m[1]|m[2]) != 0 {
			return palette{color.NRGBA{m[0], m[1], m[2], 255}}
		}
	case has && number > 0 && (!known || scheme == tenColor):
		return palette{palette{}.numbered(int(number))}
	}
	return palette{amber}
}
