package terrain

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLand(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if strings.HasPrefix(r.URL.Path, "/12/0/") {
			w.WriteHeader(404)
			return
		}
		// 100 m up, with a wall of 400 m more in the east half of each tile.
		img := image.NewRGBA(image.Rect(0, 0, 256, 256))
		for x := range 256 {
			for y := range 256 {
				h := 32768 + 100
				if x >= 128 {
					h += 400
				}
				img.Set(x, y, color.RGBA{uint8(h >> 8), uint8(h), 128, 255})
			}
		}
		_ = png.Encode(w, img)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), URL: srv.URL}
	tile := 360 / math.Exp2(12)
	west := -64 - math.Mod(-64+180, tile) + tile
	flat, err := c.At(t.Context(), 0.02, west+tile*0.85)
	if err != nil || flat.Height != 501 || flat.Sky != 1 { // 500.5 on top of the wall
		t.Error(flat, err)
	}
	below, err := c.At(t.Context(), 0.02, west+tile*0.48)
	if err != nil || below.Height != 101 || below.Sky > 0.8 || below.Sky < 0.3 {
		t.Error(below, err)
	}
	if asked > 6 {
		t.Error("asked", asked, "times")
	}
	if _, err := c.At(t.Context(), 0.02, -179.99); err == nil {
		t.Error("no error")
	}
}
