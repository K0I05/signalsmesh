package ntcip

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // formats that a graphic may come in
	_ "image/jpeg"
	_ "image/png"
	"time"
)

// Graphic is a picture to store on a sign, which messages then show with
// [g<number>] in MULTI markup.
type Graphic struct {
	Number int    `json:"number"` // 1 to 255; one with that number is replaced
	Name   string `json:"name"`
	// Image is a PNG, GIF or JPEG file with a pixel for each on the sign.
	// Transparent parts let through what is under the graphic.
	Image []byte `json:"image"`
	// OneColor stores only which pixels are lit. They take the text color
	// ([cf...]) where the graphic stands in the message. Signs with a single
	// color always do so.
	OneColor bool `json:"oneColor"`
	// Invert lights the dark pixels, for black drawings on white. It is for
	// signs with one color, or with OneColor.
	Invert bool `json:"invert"`
	Delete bool `json:"delete"` // take it off the sign instead
}

// Largest image taken; signs are far smaller.
const maxImagePixels = 1 << 20

// ParseGraphic reads a Graphic from JSON, with the image in base64.
func ParseGraphic(b []byte) (Graphic, error) {
	var g Graphic
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&g); err != nil {
		return g, errors.New(`a graphic is like {"number": 3, "name": "arrow", "image": "<a PNG file in base64>"}, or {"number": 3, "delete": true}`)
	}
	_, err := g.check()
	return g, err
}

func (g *Graphic) check() (image.Image, error) {
	if g.Number < 1 || g.Number > 255 {
		return nil, errors.New("the graphic needs a number from 1 to 255")
	}
	if g.Delete {
		return nil, nil
	}
	if _, err := fileName(g.Name); err != nil {
		return nil, err
	}
	if len(g.Image) == 0 {
		return nil, errors.New("the graphic needs an image")
	}
	size, _, err := image.DecodeConfig(bytes.NewReader(g.Image))
	if err != nil {
		return nil, errors.New("the image must be a PNG, GIF or JPEG file")
	}
	if size.Width < 1 || size.Height < 1 || size.Width > maxImagePixels/size.Height {
		return nil, errors.New("the image is far larger than any sign")
	}
	img, _, err := image.Decode(bytes.NewReader(g.Image))
	if err != nil {
		return nil, errors.New("the image file is damaged")
	}
	return img, nil
}

// fileName is the name of a font or graphic as the sign stores it.
func fileName(s string) ([]byte, error) {
	b, err := encodeText(s)
	if err != nil {
		return nil, fmt.Errorf("the name: %w", err)
	}
	if len(b) > 64 {
		return nil, errors.New("the name is longer than 64 characters")
	}
	return b, nil
}

// Color schemes of signs and types of graphics.
const (
	oneBit   = 1
	shades   = 2
	tenColor = 3
	fullRGB  = 4
)

// tenColors are the ones that version 1 numbered: black, red, yellow, green,
// cyan, blue, magenta, white, orange and amber.
var tenColors = [][3]int{{0, 0, 0}, {255, 0, 0}, {255, 255, 0}, {0, 255, 0}, {0, 255, 255}, {0, 0, 255}, {255, 0, 255},
	{255, 255, 255}, {255, 165, 0}, {255, 191, 0}}

// bitmap is a graphic in the form signs store.
type bitmap struct {
	width, height, kind int
	transparent         bool
	through             []byte // the color that lets through what is under it
	bits                []byte
}

// render turns an image into a bitmap of a kind.
func render(img image.Image, kind int, invert bool) (*bitmap, error) {
	r := img.Bounds()
	b := &bitmap{width: r.Dx(), height: r.Dy(), kind: kind, through: []byte{0}}
	n := b.width * b.height
	pixels := make([]color.NRGBA, 0, n)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			b.transparent = b.transparent || p.A < 128
			pixels = append(pixels, p)
		}
	}
	// A shade; clear pixels are dark.
	light := func(p color.NRGBA) byte {
		l := color.GrayModel.Convert(color.NRGBA{p.R, p.G, p.B, 255}).(color.Gray).Y
		if invert {
			l = 255 - l
		}
		if p.A < 128 {
			l = 0
		}
		return l
	}
	switch kind {
	case oneBit:
		b.bits = make([]byte, (n+7)/8)
		for i, p := range pixels {
			if light(p) >= 128 {
				b.bits[i/8] |= 0x80 >> (i % 8)
			}
		}
	case shades:
		for _, p := range pixels {
			b.bits = append(b.bits, light(p))
		}
	case tenColor:
		used := [10]bool{}
		for _, p := range pixels {
			best, least := 0, 1<<30
			for i, c := range tenColors {
				dr, dg, db := int(p.R)-c[0], int(p.G)-c[1], int(p.B)-c[2]
				if d := dr*dr + dg*dg + db*db; d < least {
					best, least = i, d
				}
			}
			if p.A >= 128 {
				used[best] = true
			}
			b.bits = append(b.bits, byte(best))
		}
		if b.transparent {
			free := 0
			for free < 10 && used[free] {
				free++
			}
			if free == 10 {
				return nil, errors.New("the image uses all ten colors of the sign, which leaves none to mark the transparent parts")
			}
			b.through = []byte{byte(free)}
			for i, p := range pixels {
				if p.A < 128 {
					b.bits[i] = byte(free)
				}
			}
		}
	case fullRGB:
		used := map[[3]byte]bool{}
		for _, p := range pixels {
			if p.A >= 128 {
				used[[3]byte{p.R, p.G, p.B}] = true
			}
		}
		free := [3]byte{}
		for i := 0; used[free]; i++ { // there are more colors than pixels
			free = [3]byte{byte(i >> 16), byte(i >> 8), byte(i)}
		}
		b.through = free[:]
		for _, p := range pixels {
			if p.A < 128 {
				p.R, p.G, p.B = free[0], free[1], free[2]
			}
			// Blue comes first here, though red does in the color above.
			b.bits = append(b.bits, p.B, p.G, p.R)
		}
	default:
		return nil, fmt.Errorf("the sign has a color scheme that is not known (%d)", kind)
	}
	return b, nil
}

// id is the checksum that the sign should work out (dmsGraphicID).
func (b *bitmap) id(number int) int64 {
	enabled := byte(0)
	if b.transparent {
		enabled = 1
	}
	s := []byte{byte(number), byte(b.height >> 8), byte(b.height), byte(b.width >> 8), byte(b.width), byte(b.kind), enabled}
	s = append(append(s, b.through...), 0, 0)[:10]
	return int64(crc16(append(s, b.bits...)))
}

// crc16 is the ISO/IEC 3309 checksum with its first byte the high one.
func crc16(b []byte) uint16 {
	r := uint16(0xffff)
	for _, x := range b {
		r ^= uint16(x)
		for range 8 {
			if r&1 == 1 {
				r = r>>1 ^ 0x8408
			} else {
				r >>= 1
			}
		}
	}
	r = ^r
	return r<<8 | r>>8
}

// UploadGraphic stores a graphic on a sign, or deletes one. Nothing is
// written when the sign has it already.
func (c *Client) UploadGraphic(g Graphic) error {
	img, err := g.check()
	if err != nil {
		return err
	}
	if g.Delete {
		return c.remove(&graphicTable, g.Number)
	}
	name, _ := fileName(g.Name)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.filesAt = time.Time{}
	v, err := c.get(maxGraphics, colorScheme, signWidthPixels, signHeightPixels, maxGraphicSize, graphicBlockSize)
	if err != nil {
		return err
	}
	kind := oneBit
	if n, ok := v.num(colorScheme); ok && !g.OneColor {
		kind = int(n)
	}
	b, err := render(img, kind, g.Invert)
	if err != nil {
		return err
	}
	row, there, err := c.pick(&graphicTable, g.Number, b.id(g.Number))
	if err != nil || there {
		return err
	}
	if w, h := size(v, signWidthPixels), min(size(v, signHeightPixels), 255); b.width > w || b.height > h {
		return fmt.Errorf("the image is %d by %d pixels, but the sign takes at most %d by %d", b.width, b.height, w, h)
	}
	if most := size(v, maxGraphicSize); len(b.bits) > most {
		return fmt.Errorf("the image takes %d bytes in the sign's colors, but the sign holds at most %d per graphic", len(b.bits), most)
	}
	block, ok := v.num(graphicBlockSize)
	if !ok || block < 1 {
		return errors.New("the sign does not say how graphics are sent (dmsGraphicBlockSize)")
	}
	if err := c.modify(&graphicTable, row); err != nil {
		return err
	}
	if err := c.writeGraphic(g.Number, name, row, b, int(block)); err != nil {
		c.abandon(&graphicTable, row)
		return err
	}
	return nil
}

// size is a limit the sign gives, or no limit.
func size(v values, oid string) int {
	if n, ok := v.num(oid); ok && n > 0 {
		return int(n)
	}
	return 1 << 30
}

func (c *Client) writeGraphic(number int, name []byte, row SignFile, b *bitmap, block int) error {
	at := func(column int) string { return graphicTable.at(column, row.index) }
	enabled := 0
	if b.transparent {
		enabled = 1
	}
	if err := c.write("height", object{at(graphicTable.height), b.height}); err != nil {
		return err
	}
	if row.Number != number {
		if err := c.write("number", object{at(graphicTable.number), number}); err != nil {
			return err
		}
	}
	if err := c.write("width", object{at(graphicTable.width), b.width}); err != nil {
		return err
	}
	if err := c.write("kind of colors", object{at(6), b.kind}); err != nil {
		return err
	}
	if err := c.write("name", object{at(graphicTable.name), name}); err != nil {
		return err
	}
	if err := c.write("transparent color", object{at(8), enabled}, object{at(9), b.through}); err != nil {
		return err
	}
	for i := 0; i*block < len(b.bits); i++ {
		part := b.bits[i*block : min((i+1)*block, len(b.bits))]
		if err := c.write("picture", object{fmt.Sprintf("%s.%d.%d", graphicBlock, row.index, i+1), part}); err != nil {
			return err
		}
	}
	id, err := c.finish(&graphicTable, row)
	if err != nil {
		return err
	}
	if id == b.id(number) {
		return nil
	}
	// Signs may count the checksum another way: compare the picture itself.
	for i := 0; i*block < len(b.bits); i++ {
		oid := fmt.Sprintf("%s.%d.%d", graphicBlock, row.index, i+1)
		v, err := c.get(oid)
		if err != nil {
			return err
		}
		part := b.bits[i*block : min((i+1)*block, len(b.bits))]
		if have, _ := v.bytes(oid); !bytes.HasPrefix(have, part) {
			return errors.New("the sign stored something other than the graphic sent")
		}
	}
	return nil
}
