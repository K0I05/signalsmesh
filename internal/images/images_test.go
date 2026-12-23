package images

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func solid(w, h int, c color.Color) image.Image {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.Set(x, y, c)
		}
	}
	return m
}

func TestParse(t *testing.T) {
	var j, p, clear bytes.Buffer
	jpeg.Encode(&j, solid(1200, 900, color.NRGBA{200, 30, 30, 255}), nil)
	png.Encode(&p, solid(7, 3, color.NRGBA{0, 0, 255, 255}))
	png.Encode(&clear, solid(20, 20, color.NRGBA{255, 0, 0, 128}))

	pic, err := Parse(j.Bytes())
	if err != nil || pic.ContentType != "image/jpeg" || pic.Width != 1200 || pic.Height != 900 {
		t.Fatalf("jpeg: %+v %v", pic, err)
	}
	th, err := jpeg.Decode(bytes.NewReader(pic.Thumb))
	if err != nil || th.Bounds().Dx() != ThumbWidth || th.Bounds().Dy() != 360 {
		t.Fatalf("preview is %v, %v", th.Bounds(), err)
	}
	if r, g, _, _ := th.At(100, 100).RGBA(); r>>8 < 180 || g>>8 > 50 {
		t.Errorf("preview colour is off: %d %d", r>>8, g>>8)
	}

	if pic, err = Parse(p.Bytes()); err != nil || pic.ContentType != "image/png" {
		t.Fatalf("png: %v", err)
	}
	if th, _ = jpeg.Decode(bytes.NewReader(pic.Thumb)); th.Bounds().Dx() != 7 || th.Bounds().Dy() != 3 {
		t.Errorf("a small picture was resized to %v", th.Bounds())
	}
	pic, _ = Parse(clear.Bytes())
	th, _ = jpeg.Decode(bytes.NewReader(pic.Thumb))
	if r, g, _, _ := th.At(10, 10).RGBA(); r>>8 < 245 || g>>8 < 115 || g>>8 > 140 {
		t.Errorf("half transparent red on white came out as %d %d", r>>8, g>>8)
	}

	for name, bad := range map[string][]byte{
		"empty":     nil,
		"text":      []byte("hello"),
		"svg":       []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>`),
		"cut off":   j.Bytes()[:j.Len()/2],
		"too large": make([]byte, MaxBytes+1),
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// A header that claims 60000 x 60000 must be refused before decoding.
	huge := bytes.Clone(p.Bytes())
	copy(huge[16:], []byte{0, 0, 0xea, 0x60, 0, 0, 0xea, 0x60})
	if _, err := Parse(huge); err == nil {
		t.Error("a huge picture was accepted")
	}
}
