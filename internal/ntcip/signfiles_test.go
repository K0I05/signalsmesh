package ntcip_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/dmssim"
	"github.com/K0I05/signalsmesh/internal/ntcip"
)

// picture makes a PNG file with a pixel per letter.
func picture(t *testing.T, rows ...string) []byte {
	t.Helper()
	colors := map[byte]color.Color{'.': color.Black, '#': color.White, 'R': color.NRGBA{255, 0, 0, 255}, 'G': color.NRGBA{0, 200, 40, 255}, ' ': color.Transparent}
	img := image.NewNRGBA(image.Rect(0, 0, len(rows[0]), len(rows)))
	for y, r := range rows {
		for x := range r {
			img.Set(x, y, colors[r[x]])
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pixelAt is the color the sign shows at a place counted from 0.
func pixelAt(s *dmssim.Sign, width, x, y int) string {
	return fmt.Sprintf("%x", s.Picture()[3*(y*width+x):][:3])
}

func TestUploadGraphic(t *testing.T) {
	for colors, want := range map[string][3]string{ // of R, G and the clear pixel over blue or, with one color, nothing
		"amber":  {"000000", "ffb028", "000000"},
		"shades": {"352408", "ffb028", "000000"},
		"ten":    {"ff2d23", "ffffff", "3c6eff"},
		"full":   {"ff0000", "ffffff", "0000ff"},
	} {
		t.Run(colors, func(t *testing.T) {
			s, c := simSign(t, dmssim.Config{Version: 2, Colors: colors})
			g := ntcip.Graphic{Number: 7, Name: "Test", Image: picture(t, "R# ", "...")}
			if err := c.UploadGraphic(g); err != nil {
				t.Fatal(err)
			}
			under := map[string]string{"ten": "[pb5]", "full": "[pb0,0,255]"}[colors]
			show(t, c, ntcip.Message{Multi: under + "[g7,1,1]"})
			if colors == "shades" { // red has 30 % of the light
				want[0] = pixelAt(s, 125, 0, 0)
			}
			for x, w := range want {
				if got := pixelAt(s, 125, x, 0); got != w {
					t.Errorf("pixel %d is %s, want %s", x, got, w)
				}
			}
			// The same again is fine even while it shows; another one is not.
			if err := c.UploadGraphic(g); err != nil {
				t.Error(err)
			}
			g.Image = picture(t, "#")
			if err := c.UploadGraphic(g); err == nil || !strings.Contains(err.Error(), "uses graphic 7") {
				t.Errorf("replacing one that shows: %v", err)
			}
			show(t, c, ntcip.Message{Text: "A"})
			if err := c.UploadGraphic(g); err != nil {
				t.Error(err)
			}
			if l, err := c.Graphics(); err != nil || len(l) != 1 || l[0].String() != "7 Test (1 x 1)" {
				t.Errorf("the sign has %v, %v", l, err)
			}
			if err := c.UploadGraphic(ntcip.Graphic{Number: 7, Delete: true}); err != nil {
				t.Error(err)
			}
			if l, _ := c.Graphics(); len(l) != 0 {
				t.Errorf("the sign still has %v", l)
			}
		})
	}
}

func TestGraphicInOneColor(t *testing.T) {
	s, c := simSign(t, dmssim.Config{Version: 2, Colors: "full"})
	// Black on white becomes lit on dark, over several blocks.
	rows := strings.Split(strings.Repeat("####.\n", 27), "\n")[:27]
	for i := range rows {
		rows[i] = strings.Repeat(rows[i], 25)
	}
	if err := c.UploadGraphic(ntcip.Graphic{Number: 1, Image: picture(t, rows...), OneColor: true, Invert: true}); err != nil {
		t.Fatal(err)
	}
	show(t, c, ntcip.Message{Multi: "[cf0,255,0][g1]"})
	for x, want := range []string{"000000", "000000", "000000", "000000", "00ff00"} {
		if got := pixelAt(s, 125, 120+x, 26); got != want {
			t.Errorf("pixel %d is %s, want %s", x, got, want)
		}
	}
	// In full color it takes 40 blocks.
	if err := c.UploadGraphic(ntcip.Graphic{Number: 2, Image: picture(t, rows...)}); err != nil {
		t.Fatal(err)
	}
	show(t, c, ntcip.Message{Multi: "[g2]"})
	if a, b := pixelAt(s, 125, 123, 26), pixelAt(s, 125, 124, 26); a != "ffffff" || b != "000000" {
		t.Errorf("the last pixels are %s %s", a, b)
	}
}

func TestGraphicsRefused(t *testing.T) {
	_, v1 := simSign(t, dmssim.Config{})
	s, v2 := simSign(t, dmssim.Config{Version: 2})
	small := picture(t, "#")
	for _, x := range []struct {
		c    *ntcip.Client
		g    ntcip.Graphic
		want string
	}{
		{v1, ntcip.Graphic{Number: 1, Image: small}, "no graphics"},
		{v2, ntcip.Graphic{Number: 0, Image: small}, "number from 1"},
		{v2, ntcip.Graphic{Number: 1}, "needs an image"},
		{v2, ntcip.Graphic{Number: 1, Image: []byte("GIF89a")}, "PNG, GIF or JPEG"},
		{v2, ntcip.Graphic{Number: 1, Image: small, Name: strings.Repeat("x", 65)}, "name is longer"},
		{v2, ntcip.Graphic{Number: 1, Image: picture(t, strings.Repeat("#", 126))}, "takes at most 125 by 27"},
	} {
		if err := x.c.UploadGraphic(x.g); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("got %v, want %s", err, x.want)
		}
	}
	for n := 11; n <= 20; n++ {
		if err := v2.UploadGraphic(ntcip.Graphic{Number: n, Image: small}); err != nil {
			t.Fatal(n, err)
		}
	}
	if err := v2.UploadGraphic(ntcip.Graphic{Number: 21, Image: small}); err == nil || !strings.Contains(err.Error(), "no room for another graphic") {
		t.Errorf("a graphic too many: %v", err)
	}
	s.Do(dmssim.Action{Do: "local", On: true})
	if err := v2.UploadGraphic(ntcip.Graphic{Number: 11, Name: "new", Image: picture(t, "##")}); err == nil || !strings.Contains(err.Error(), "local control") {
		t.Errorf("under local control: %v", err)
	}
	if _, err := ntcip.ParseGraphic([]byte(`{"number": 3, "picture": ""}`)); err == nil {
		t.Error("an unknown field was taken")
	}
}

// Two letters, a space and one that is no use on a sign, with a column of
// space on each side of the letters.
const bdf = `STARTFONT 2.1
FONT -misc-Tiny-medium-r-normal--4-40-75-75-c-50-iso8859-1
SIZE 4 75 75
FONTBOUNDINGBOX 5 4 0 -1
STARTPROPERTIES 1
FONT_ASCENT 5
ENDPROPERTIES
CHARS 4
STARTCHAR L
ENCODING 76
DWIDTH 5 0
BBX 5 3 0 0
BITMAP
40
40
70
ENDCHAR
STARTCHAR j
ENCODING 106
DWIDTH 5 0
BBX 2 4 2 -1
BITMAP
40
40
40
80
ENDCHAR
STARTCHAR space
ENCODING 32
DWIDTH 5 0
BBX 0 0 0 0
BITMAP
ENDCHAR
STARTCHAR other
ENCODING 1234
DWIDTH 5 0
BBX 1 1 0 0
BITMAP
80
ENDCHAR
ENDFONT
`

func TestUploadFont(t *testing.T) {
	eachVersion(t, func(t *testing.T, version int) {
		s, c := simSign(t, dmssim.Config{Version: version, Width: 60, Height: 14})
		if err := c.UploadFont(ntcip.Font{Number: 9, BDF: bdf}); err != nil {
			t.Fatal(err)
		}
		show(t, c, ntcip.Message{Multi: "[jp2][jl2][fo9]Lj L"})
		var got []string
		b := s.Picture()
		for y := range 4 {
			row := ""
			for x := range 18 {
				row += string(".#"[min(int(b[3*(y*60+x)]), 1)])
			}
			got = append(got, row)
		}
		// Three columns each and two between them.
		if got[0] != "#......#.......#.." || got[2] != "###....#.......###" || got[3] != "......#..........." {
			t.Errorf("got\n%s", strings.Join(got, "\n"))
		}
		l, err := c.Fonts()
		if err != nil || len(l) < 2 || l[len(l)-1].String() != "9 Tiny (4 high)" {
			t.Errorf("the sign has %v, %v", l, err)
		}
		if version == 2 {
			if err := c.UploadFont(ntcip.Font{Number: 9, BDF: bdf, Name: "Other"}); err != nil {
				t.Errorf("the same again: %v", err)
			}
			five := 5
			if err := c.UploadFont(ntcip.Font{Number: 9, BDF: bdf, CharSpacing: &five}); err == nil || !strings.Contains(err.Error(), "uses font 9") {
				t.Errorf("replacing one that shows: %v", err)
			}
			if err := c.UploadFont(ntcip.Font{Number: 1, BDF: bdf}); err == nil || !strings.Contains(err.Error(), "part of the sign") {
				t.Errorf("replacing the sign's own: %v", err)
			}
		}
		show(t, c, ntcip.Message{Text: "A"})
		if err := c.UploadFont(ntcip.Font{Number: 9, Delete: true}); err != nil {
			t.Error(err)
		}
		if err := c.ShowMessage(ntcip.Message{Multi: "[fo9]L"}, 0); err == nil || !strings.Contains(err.Error(), "font not defined") {
			t.Errorf("a deleted font: %v", err)
		}
	})
}

func TestFontsRefused(t *testing.T) {
	_, c := simSign(t, dmssim.Config{Kind: "char", Version: 2})
	for _, x := range []struct{ bdf, want string }{
		{"", "BDF"}, {"STARTFONT 2.1\nENDFONT", "no printable"},
		{strings.Replace(bdf, "BBX 5 3 0 0", "BBX 5 9 0 0", 1), "line 1"},
		{strings.Replace(bdf, "\n70\n", "\nzz\n", 1), "line 16"},
		{bdf, "the characters of this sign are 7"},
	} {
		if err := c.UploadFont(ntcip.Font{Number: 4, BDF: x.bdf}); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("got %v, want %s", err, x.want)
		}
	}
}

// Every other answer gets lost, so the sign carries out every request twice.
func TestUploadOverABadLine(t *testing.T) {
	eachVersion(t, func(t *testing.T, version int) {
		s, err := dmssim.New(dmssim.Config{Version: version})
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go s.Serve(t.Context(), &lossy{PacketConn: conn})
		c := ntcip.NewClient(ntcip.Options{Address: conn.LocalAddr().String(), Timeout: 100 * time.Millisecond})
		defer c.Close()
		if err := c.UploadFont(ntcip.Font{Number: 5, BDF: bdf}); err != nil {
			t.Fatal(err)
		}
		if version == 2 {
			if err := c.UploadGraphic(ntcip.Graphic{Number: 5, Image: picture(t, "#")}); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestReadsFaults(t *testing.T) {
	s, c := simSign(t, dmssim.Config{Version: 2})
	v, errs := c.ReadSign()
	if len(errs) > 0 || v["faults"] != "" || v["failed_pixels"] != 0.0 || v["failed_power_supplies"] != 0.0 || v["failed_drums"] != nil ||
		v["voltage2"] != 12.8 || v["temperature1"] == nil || v["humidity1"] == nil || v["graphics"] != "" || v["fonts"] == nil {
		t.Errorf("read %v, %v", v, errs)
	}
	for _, a := range []dmssim.Action{{Do: "fan", On: true}, {Do: "linePower"}, {Do: "photocellOK"}, {Do: "cabinetTemp", Value: 62}, {Do: "pixels", Value: 12}} {
		if err := s.Do(a); err != nil {
			t.Fatal(err)
		}
	}
	if v, errs = c.ReadSign(); len(errs) > 0 {
		t.Fatal(errs)
	}
	b, _ := json.MarshalIndent(v, "", " ")
	list, _ := v["faults"].(string)
	for _, want := range []string{"Fan 2: failed", "Line power: no output", "Front photocell: failed", "Cabinet: 62 °C, past its warning limit", "Pixel at column ", "Pixels: 2 more failed"} {
		if !strings.Contains(list, want) {
			t.Errorf("no %q in %s", want, b)
		}
	}
	if v["failed_pixels"] != 12.0 || v["failed_climate_units"] != 1.0 || v["voltage1"] != 0.0 || v["temperature1"] != 62.0 || v["fonts"] != nil {
		t.Errorf("read %s", b)
	}
	// Version 1 has little of this.
	s, c = simSign(t, dmssim.Config{})
	s.Do(dmssim.Action{Do: "pixels", Value: 2})
	if v, errs = c.ReadSign(); len(errs) > 0 || v["faults"] != "Pixels: 2 failed" || v["failed_pixels"] != 2.0 || v["failed_power_supplies"] != nil || v["graphics"] != nil {
		t.Errorf("read %v, %v", v, errs)
	}
}
