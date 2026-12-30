package nexrad

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNexrad(t *testing.T) {
	newest := time.Date(2026, 12, 30, 1, 35, 0, 0, time.UTC)
	var asked string
	size := tileSize
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".json") {
			_, _ = fmt.Fprintf(w, `{"meta": {"valid": %q}}`, newest.Format(time.RFC3339))
			return
		}
		asked = r.URL.RawQuery
		im := image.NewNRGBA(image.Rect(0, 0, size, size))
		im.SetNRGBA(1, 1, palette[(3+32)*2])  // 3 dBZ, noise
		im.SetNRGBA(2, 1, palette[(45+32)*2]) // 45 dBZ
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, im)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), URL: srv.URL}
	if at, err := c.Newest(t.Context()); err != nil || !at.Equal(newest) {
		t.Fatal(at, err)
	}
	b, err := c.Tile(t.Context(), newest, 1, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	im, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	at := func(x int) color.NRGBA { return color.NRGBAModel.Convert(im.At(x, 1)).(color.NRGBA) }
	if at(0).A != 0 || at(1).A != 0 || at(2) != palette[(45+32)*2] {
		t.Error(at(0), at(1), at(2))
	}
	if !strings.Contains(asked, "BBOX=-20037508.343%2C0.000%2C0.000%2C20037508.343") || !strings.Contains(asked, "TIME=2026-12-30T01%3A35%3A00Z") {
		t.Error(asked)
	}
	size = 10
	if _, err := c.Tile(t.Context(), newest, 1, 0, 0); err == nil {
		t.Error("took a picture of another size")
	}
	// Nothing that is shown has a colour that is hidden.
	for i := (Least + 32) * 2; i < len(palette); i++ {
		if hidden[palette[i]] && i < (75+32)*2 {
			t.Error("hidden", i, palette[i])
		}
	}
	if len(Scale) != 15 {
		t.Error(len(Scale))
	}
}
