package ntcip_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"strings"
	"testing"

	"github.com/K0I05/signalsmesh/internal/dmssim"
	"github.com/K0I05/signalsmesh/internal/ntcip"
)

func describe(t *testing.T, c *ntcip.Client) map[string]any {
	t.Helper()
	if _, errs := c.ReadSign(); len(errs) > 0 {
		t.Fatal(errs)
	}
	a, err := c.SignAttributes()
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range a {
		if b, err := json.Marshal(v); err != nil || len(b) > 16<<10 {
			t.Errorf("%s takes %d bytes, %v", k, len(b), err)
		}
	}
	return a
}

func TestSignAttributes(t *testing.T) {
	eachVersion(t, func(t *testing.T, version int) {
		_, c := simSign(t, dmssim.Config{Version: version, NoBeacons: version == 2})
		a := describe(t, c)
		info := a["sign"].(ntcip.SignInfo)
		if info.Width != 125 || info.Height != 27 || info.Beacons != (version == 1) || (info.Graphics != nil) != (version == 2) || len(info.Fonts) != 3 || info.Font != 1 {
			t.Errorf("the sign is %+v", info)
		}
		// An L in the sign's own font, by rows of five pixels.
		width, bits, _ := strings.Cut(a["sign.font.1"].(map[string]string)["L"], ":")
		if b, _ := base64.StdEncoding.DecodeString(bits); width != "5" || !bytes.Equal(b, []byte{0x84, 0x21, 0x08, 0x43, 0xe0}) {
			t.Errorf("L is %s:%x", width, b)
		}
		if a, err := c.SignAttributes(); a != nil || err != nil {
			t.Errorf("nothing new, but got %v, %v", a, err)
		}
		// Another font only brings that one.
		if err := c.UploadFont(ntcip.Font{Number: 9, BDF: bdf}); err != nil {
			t.Fatal(err)
		}
		a = describe(t, c)
		if f := a["sign.font.9"].(map[string]string); len(a) != 2 || len(f) != 3 || f["L"] == "" {
			t.Errorf("after an upload: %v", a)
		}
		if err := c.UploadFont(ntcip.Font{Number: 9, Delete: true}); err != nil {
			t.Fatal(err)
		}
		if a = describe(t, c); len(a) != 1 || len(a["sign"].(ntcip.SignInfo).Fonts) != 3 {
			t.Errorf("after deleting it: %v", a)
		}
	})
}

func TestGraphicAttributes(t *testing.T) {
	for colors, want := range map[string]struct {
		text string
		tint bool
		red  [4]uint32
	}{
		"amber": {"#ffb028", true, [4]uint32{0, 0, 0, 0}}, "shades": {"#ffb028", true, [4]uint32{76, 76, 76, 255}},
		"ten": {"#ffbf00", false, [4]uint32{255, 0, 0, 255}}, "full": {"", false, [4]uint32{255, 0, 0, 255}},
	} {
		t.Run(colors, func(t *testing.T) {
			_, c := simSign(t, dmssim.Config{Version: 2, Colors: colors})
			if err := c.UploadGraphic(ntcip.Graphic{Number: 7, Image: picture(t, "R# ", "...")}); err != nil {
				t.Fatal(err)
			}
			a := describe(t, c)
			if got := a["sign"].(ntcip.SignInfo).Color; want.text != "" && got != want.text {
				t.Errorf("text is %s", got)
			}
			g := a["sign.graphic.7"].(ntcip.GraphicPicture)
			img, err := png.Decode(bytes.NewReader(g.PNG))
			if err != nil {
				t.Fatal(err)
			}
			at := func(x, y int) [4]uint32 {
				r, g, b, a := img.At(x, y).RGBA()
				return [4]uint32{r >> 8, g >> 8, b >> 8, a >> 8}
			}
			if g.Tint != want.tint || at(0, 0) != want.red || at(1, 0) != [4]uint32{255, 255, 255, 255} || at(2, 0)[3] != 0 {
				t.Errorf("tint %v, pixels %v %v %v", g.Tint, at(0, 0), at(1, 0), at(2, 0))
			}
		})
	}
}
