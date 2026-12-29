package geomet

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
)

// square makes what the service sends for a tile, from what each pixel shows,
// counted from the corner of the tile.
func square(t *testing.T, z int, at func(x, y int) color.NRGBA) []byte {
	t.Helper()
	more := marginFor(z)
	im := image.NewNRGBA(image.Rect(0, 0, TileSize+2*more, TileSize+2*more))
	for y := range im.Rect.Dy() {
		for x := range im.Rect.Dx() {
			im.SetNRGBA(x, y, at(x-more, y-more))
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func drawn(t *testing.T, p Picture, z int, at func(x, y int) color.NRGBA) image.Image {
	t.Helper()
	b, err := smoothTile(p, square(t, z, at), z)
	if err != nil {
		t.Fatal(err)
	}
	im, err := png.Decode(bytes.NewReader(b))
	if err != nil || im.Bounds().Dx() != TileSize || im.Bounds().Dy() != TileSize {
		t.Fatal(im.Bounds(), err)
	}
	return im
}

func pixel(im image.Image, x, y int) color.NRGBA {
	return color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA)
}

func TestColoursReadBack(t *testing.T) {
	for _, p := range []Picture{Rain, Snow} {
		for v := float32(1); v <= 14; v += 0.25 {
			if got := placeOf(Scales[p], shade(Scales[p], v)); math.Abs(float64(got-v)) > 0.03 {
				t.Error(p, v, got)
			}
		}
		if v := placeOf(Scales[p], color.NRGBA{120, 60, 20, 255}); v != 0 {
			t.Error("brown stands for", v)
		}
		// Seen in the radar of 29 December 2026, in the heaviest rain and snow.
		if v := placeOf(Scales[p], color.NRGBA{94, 0, 142, 255}); v != 14 {
			t.Error("beyond the last step is", v)
		}
	}
}

func TestSmoothTiles(t *testing.T) {
	const z = 7
	// Blocks of 4 pixels, as the radar has them there, with an edge.
	dots := func(x, y int) color.NRGBA {
		x, y = int(math.Floor(float64(x)/4)), int(math.Floor(float64(y)/4))
		if x+y > 150 {
			return color.NRGBA{}
		}
		return shade(Scales[Rain], float32(2+(x*7+y*3)&3))
	}
	left := drawn(t, Rain, z, dots)
	right := drawn(t, Rain, z, func(x, y int) color.NRGBA { return dots(x+TileSize, y) })

	both := drawn(t, Rain, z, func(x, y int) color.NRGBA { return dots(x+TileSize/2, y) })

	// No jump from one pixel to the next, and a tile across two others is the same as those.
	off := func(a, b color.NRGBA) int {
		d := 0
		for _, p := range [][2]uint8{{a.R, b.R}, {a.G, b.G}, {a.B, b.B}} {
			d = max(d, int(p[0])*int(a.A)/255-int(p[1])*int(b.A)/255, int(p[1])*int(b.A)/255-int(p[0])*int(a.A)/255)
		}
		return d
	}
	for y := range TileSize {
		for x := 1; x < TileSize; x++ {
			if d := off(pixel(left, x-1, y), pixel(left, x, y)); d > 160 {
				t.Fatal("a jump of", d, "at", x, y)
			}
		}
		for x := range TileSize {
			want := pixel(left, x+TileSize/2, y)
			if x >= TileSize/2 {
				want = pixel(right, x-TileSize/2, y)
			}
			if d := off(pixel(both, x, y), want); d > 1 {
				t.Fatal("the tiles do not fit at", x, y, d)
			}
		}
	}
	if pixel(left, 10, 10).A != 255 || pixel(right, 500, 500).A != 0 {
		t.Error(pixel(left, 10, 10), pixel(right, 500, 500))
	}

	// A wide area keeps its strength.
	even := drawn(t, Snow, 4, func(int, int) color.NRGBA { return shade(Scales[Snow], 5.5) })
	if got := placeOf(Scales[Snow], pixel(even, 200, 200)); math.Abs(float64(got)-5.5) > 0.05 {
		t.Error(got)
	}
	if im := drawn(t, Rain, z, func(int, int) color.NRGBA { return color.NRGBA{} }); pixel(im, 5, 5).A != 0 {
		t.Error("nothing is drawn as something")
	}
	if _, err := smoothTile(Rain, square(t, z, func(int, int) color.NRGBA { return color.NRGBA{120, 60, 20, 255} }), z); err == nil {
		t.Error("read a colour that is not in the scale")
	}
	if _, err := smoothTile(Rain, square(t, 1, dots), z); err == nil {
		t.Error("read a picture of another size")
	}
}

func TestSmoothKinds(t *testing.T) {
	rain, snow, freezing := Scales[Kind][0].Color, Scales[Kind][3].Color, Scales[Kind][9].Color
	im := drawn(t, Kind, 7, func(x, y int) color.NRGBA {
		switch {
		case x >= 100 && x < 108 && y >= 100 && y < 108:
			return freezing // a few dots in the rain
		case x < 256:
			return rain
		}
		return snow
	})
	for _, x := range []struct {
		x, y int
		want color.NRGBA
	}{{20, 20, rain}, {400, 20, snow}, {104, 104, freezing}, {250, 300, rain}, {262, 300, snow}} {
		if got := pixel(im, x.x, x.y); stepOf(Scales[Kind], got) != stepOf(Scales[Kind], x.want) || got.A != 255 {
			t.Error(x, got)
		}
	}
}
