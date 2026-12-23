// Package images checks pictures sent by cameras and makes their previews.
package images

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png" // cameras send JPEG or PNG
)

// Stream is the stream a device's pictures are recorded on, as their size
// in kilobytes. Shares, alarms and flows treat pictures as this stream.
const Stream = "image"

const (
	// MaxBytes is the largest picture accepted.
	MaxBytes = 10 << 20
	// maxPixels bounds the memory needed to decode one.
	maxPixels = 25_000_000
	// ThumbWidth is the width of previews; they are never enlarged.
	ThumbWidth = 480
)

// Picture is a checked picture.
type Picture struct {
	ContentType   string
	Width, Height int
	Data          []byte
	Thumb         []byte // a small JPEG
}

// decoding limits how many pictures are held decoded at once: a small file
// can be large in memory.
var decoding = make(chan struct{}, 2)

// Parse checks that data is a whole JPEG or PNG and makes its preview. What
// the sender says it is does not matter. Errors are fit to show the sender.
func Parse(data []byte) (Picture, error) {
	if len(data) == 0 {
		return Picture{}, errors.New("the picture is empty")
	}
	if len(data) > MaxBytes {
		return Picture{}, fmt.Errorf("a picture is at most %d MiB", MaxBytes>>20)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Picture{}, errors.New("send a JPEG or PNG picture")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxPixels/cfg.Height {
		return Picture{}, fmt.Errorf("a picture has at most %d million pixels", maxPixels/1_000_000)
	}
	decoding <- struct{}{}
	defer func() { <-decoding }()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Picture{}, errors.New("the picture is damaged or incomplete")
	}
	var thumb bytes.Buffer
	if err := jpeg.Encode(&thumb, shrink(img, ThumbWidth), &jpeg.Options{Quality: 75}); err != nil {
		return Picture{}, err
	}
	return Picture{ContentType: "image/" + format, Width: cfg.Width, Height: cfg.Height, Data: data, Thumb: thumb.Bytes()}, nil
}

// shrink scales img down to width by averaging, on white where it is
// transparent. At most 4 by 4 points are read for each new one, which is
// enough for a preview and keeps large pictures quick.
func shrink(img image.Image, width int) image.Image {
	b := img.Bounds()
	width = min(width, b.Dx())
	height := max(1, b.Dy()*width/b.Dx())
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		y0, y1 := b.Min.Y+y*b.Dy()/height, b.Min.Y+(y+1)*b.Dy()/height
		for x := range width {
			x0, x1 := b.Min.X+x*b.Dx()/width, b.Min.X+(x+1)*b.Dx()/width
			var r, g, bl, a, n uint32
			for sy := y0; sy < y1; sy += max(1, (y1-y0+3)/4) {
				for sx := x0; sx < x1; sx += max(1, (x1-x0+3)/4) {
					pr, pg, pb, pa := img.At(sx, sy).RGBA()
					r, g, bl, a, n = r+pr>>8, g+pg>>8, bl+pb>>8, a+pa>>8, n+1
				}
			}
			white := 255 - a/n
			out.SetRGBA(x, y, color.RGBA{uint8(r/n + white), uint8(g/n + white), uint8(bl/n + white), 255})
		}
	}
	return out
}
