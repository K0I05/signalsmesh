package dmssim

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

// The examples of the version 2 MIB.
func TestExampleGraphicIDs(t *testing.T) {
	x1, _ := hex.DecodeString("84926308C248A170")
	z := []byte{1, 1, 1, 1, 7, 7, 1, 7, 7, 1, 7, 7, 1, 1, 1, 1}
	square, _ := hex.DecodeString("FFFFFFFF00FF00FF00FF00FF")
	for want, g := range map[int]*graphic{
		0xb95a: {number: 3, height: 6, width: 10, kind: 1, through: []byte{1}, bits: x1},
		0xbff5: {number: 4, height: 6, width: 10, kind: 1, through: []byte{0}, bits: x1},
		0x8fe0: {number: 5, height: 4, width: 4, kind: 3, transparent: 1, through: []byte{7}, bits: z},
		0x078d: {number: 7, height: 2, width: 2, kind: 4, transparent: 1, through: []byte{0, 255, 0}, bits: square},
	} {
		if id := g.id(); id != want {
			t.Errorf("graphic %d has the ID %04X, want %04X", g.number, id, want)
		}
	}
}

func version2Sign(t *testing.T, cfg Config) *Sign {
	t.Helper()
	cfg.Version = 2
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMarkupOfVersion2(t *testing.T) {
	for colors, list := range map[string]map[string]int{
		"amber": {
			"[cf1]A": synNone, "[cf0]A": synNone, "[cf9]A": synTagValue, "[cf1,2,3]A": synTagValue,
			"[pb1]A": synNone, "[pb]A": synNone, "[pb2]A": synTagValue,
			"[cr1,1,5,5,1]": synNone, "[cr121,23,5,5,1]": synNone, "[cr122,23,5,5,1]": synTagValue, "[cr1,1,0,0,1]": synNone,
			"[cr0,1,5,5,1]": synTagValue, "[cr1,1,5,5]": synTagValue, "[cr1,1,5,5,]": synTagValue,
			"[tr1,1,30,10]A": synNone, "[tr1,1,5,10]WW": synTooBig, "[tr1,1,0,0]A": synNone, "[tr1,1,126,5]": synTagValue,
			"[tr1,1,30,10]A[np]" + strings.Repeat("A", 20): synNone, "[tr1,20,30,8]A[nl]B": synTooBig,
			"[g1]": synGraphic, "[g2]": synNone, "[g2,1,1]": synNone, "[g2,2]": synTagValue, "[g2,124,1]": synNone, "[g2,125,1]": synTagValue,
			"[g2,1,1,0000]": synGraphicID, "[g2,1,1,00]": synTagValue,
			"[f12]": synNone, "[f13,8]": synNone, "[f14]": synTag, "[f99]": synTag, "[f100]": synTagValue, "[f12,7]": synTagValue,
			"[fo1,0000]A": synFontID, "[fo,0000]A": synFontID, "[fo1,00]A": synTagValue,
			"[jl1]A": synTag, "[jp1]A": synTag, "[pt0o0]A": synTagValue, "[pt1o0]A": synNone, "[nl12]A": synNone,
			// The background comes first on its page.
			"A[pb0]": synConflict, "[cr1,1,5,5,1][pb0]A": synConflict, "[g2][pb0]A": synConflict, "A[np][pb0]B": synNone, "A[cb0]B": synNone, "[pb0][pb1]A": synNone,
			// Nothing goes over what flashes or moves.
			"[fl][g2,1,1][/fl][cr1,1,5,5,1]": synConflict, "[fl][g2,1,1][/fl][cr3,1,5,5,1]": synNone, "[flt0o5][g2,1,1][/fl][cr1,1,5,5,1]": synNone,
			"[jp2][jl2][fl]A[/fl]B[tr1,1,9,9]C": synConflict, "[jp2][jl2]B[fl]A[/fl][tr1,1,5,9]C": synNone,
			"[jp2][jl2][mvcl20,1,1,HI][tr1,1,9,9]C": synConflict, "[jp2][jl2][fl][g2][/fl]A": synConflict, "[jp2][jl2][g2]A": synNone,
			"[fl][g2,1,1][/fl][np][cr1,1,5,5,1]": synNone, "[ms1,1]": synTag, "[xy1,1]A": synTag,
		},
		"shades": {"[cf200]A": synNone, "[cf256]A": synTagValue},
		"ten":    {"[cf9]A": synNone, "[cf10]A": synTagValue, "[cf255,0,0]A": synTagValue, "[cr1,1,5,5,3]": synNone},
		"full":   {"[cf9]A": synNone, "[cf255,0,0]A": synNone, "[cf256,0,0]A": synTagValue, "[cf1,2]A": synTagValue, "[pb0,0,99]A": synNone, "[cr1,1,5,5,1,2,3]": synNone, "[cr1,1,5,5,1,2]": synTagValue},
	} {
		s := version2Sign(t, Config{Colors: colors})
		*s.graphics[1] = graphic{number: 2, height: 2, width: 2, kind: 1, through: []byte{0}, status: tableReady, bits: []byte{0x90}}
		for text, want := range list {
			_, e := s.markup().parse([]byte(text))
			got := synNone
			if e != nil {
				got = e.code
			}
			if got != want {
				t.Errorf("%s, %s: %s, want %s", colors, text, syntaxNames[got], syntaxNames[want])
			}
		}
	}
	// Rectangles for text start and end with a character module, and such
	// signs have no graphics.
	s := version2Sign(t, Config{Kind: "char"})
	for text, want := range map[string]int{"[tr6,8,10,7]AB": synNone, "[tr5,8,10,7]AB": synTagValue, "[tr6,8,10,6]AB": synTagValue, "[g1]": synTag} {
		_, e := s.markup().parse([]byte(text))
		if got := e; got == nil && want != synNone || got != nil && got.code != want {
			t.Errorf("%s: %v, want %s", text, e, syntaxNames[want])
		}
	}
}

// rows draws the pixels with a letter per color.
func rows(s *Sign, text string, letters map[rgb]byte) string {
	m, e := s.markup().parse([]byte(text))
	if e != nil {
		return e.Error()
	}
	b := strings.Builder{}
	for i, p := range s.markup().draw(m, 0) {
		if i > 0 && i%s.cfg.Width == 0 {
			b.WriteByte('\n')
		}
		if c, ok := letters[p]; ok {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "<%06x>", uint32(p))
		}
	}
	return b.String()
}

func TestDrawingOfVersion2(t *testing.T) {
	s := version2Sign(t, Config{Width: 16, Height: 8, Colors: "full"})
	// One bit per pixel with the zeros let through, and full color with blue
	// first.
	*s.graphics[0] = graphic{number: 1, height: 2, width: 3, kind: 1, transparent: 1, through: []byte{0}, status: tableReady, bits: []byte{0b10101000}}
	*s.graphics[1] = graphic{number: 2, height: 1, width: 2, kind: 4, transparent: 1, through: []byte{255, 0, 0}, status: tableReady, bits: []byte{255, 0, 0, 0, 0, 255}}
	letters := map[rgb]byte{0: '.', 0xff0000: 'R', 0x00ff00: 'G', 0x0000ff: 'B', 0x111111: '-'}
	got := rows(s, "[pb17,17,17][cr2,1,0,2,0,0,0][cr3,2,4,2,0,255,0][cf255,0,0][g1,4,2][g2,15,8][tr12,1,3,7][jp2][jl2]I", letters)
	want := strings.Join([]string{
		"-..........RRR..",
		"-.GRGR......R...",
		"--GGRG------R---",
		"------------R---",
		"------------R---",
		"------------R---",
		"-----------RRR--",
		"--------------B-",
	}, "\n")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestUploadGraphic(t *testing.T) {
	r := start(t, Config{Version: 2, Colors: "ten"})
	g := func(column int) string { return fmt.Sprintf(".10.6.1.%d.2", column) }
	r.wantNum(".10.2.0", 0)
	r.refuses(gosnmp.GenErr, g(4), 9) // not modifying yet
	r.refuses(gosnmp.BadValue, g(10), 8)
	r.must(g(10), 7)
	r.refuses(gosnmp.GenErr, g(10), 7, g(4), 9) // a state goes alone
	r.refuses(gosnmp.BadValue, g(2), 1)         // taken
	r.refuses(gosnmp.BadValue, g(4), 28)
	r.refuses(gosnmp.BadValue, g(6), 4)
	r.must(g(4), 27, g(5), 40, g(6), 3, g(2), 20, g(3), "arrow", ".10.7.1.3.2.1", bytes.Repeat([]byte{3}, 256), ".10.7.1.3.2.5", []byte{1})
	r.refuses(gosnmp.BadValue, ".10.7.1.3.2.2", make([]byte, 257))
	if b := r.str(".10.7.1.3.2.5"); len(b) != 256 || b[0] != 1 || b[1] != 0 {
		t.Errorf("block 5 is %x", b)
	}
	r.must(g(10), 8)
	r.wantNum(g(10), 4)
	r.wantNum(".10.2.0", 1)
	id := r.store(1, fmt.Sprintf("[g20,1,1,%04X]", r.num(g(7))), 128)
	r.must(".6.3.0", activation(10, 255, id))
	r.wantNum(g(10), 5) // in use
	for _, n := range []int{7, 9} {
		r.refuses(gosnmp.BadValue, g(10), n)
	}
	if b := r.Picture(); !bytes.Equal(b[:3], colorBytes(tenColors[3:4])) || !bytes.Equal(b[125*3*25+24*3:][:3], colorBytes(tenColors[1:2])) {
		t.Error("the graphic is not on the sign") // block 5 starts at 24, 25
	}
	r.must(".6.3.0", activation(10, 255, messageID(7, 200, 0)))
	r.wantNum(g(10), 4)
	r.must(g(10), 9)
	r.refuses(gosnmp.GenErr, ".6.3.0", activation(10, 255, id))
	r.wantNum(".6.18.0", 15)
	r.wantStr(".6.24.0", string(activation(10, 255, id)))
	r.wantStr(".6.3.0", string(activation(10, 255, messageID(7, 200, 0))))
}

func TestFontStates(t *testing.T) {
	r := start(t, Config{Version: 2})
	font := func(column, row int) string { return fmt.Sprintf(".3.2.1.%d.%d", column, row) }
	r.wantNum(font(8, 1), 6)
	r.refuses(gosnmp.BadValue, font(8, 1), 7)
	r.refuses(gosnmp.GenErr, font(5, 1), 2)
	// It starts without the states and can leave them only that way.
	r.wantNum(font(8, 4), 11)
	r.refuses(gosnmp.BadValue, font(8, 4), 8)
	r.must(font(8, 4), 9)
	r.wantNum(font(8, 4), 1)
	r.refuses(gosnmp.GenErr, ".3.4.1.2.4.65", 1)
	r.must(font(8, 4), 7)
	r.refuses(gosnmp.BadValue, font(2, 4), 1)
	r.must(font(2, 4), 9, font(4, 4), 3)
	r.must(".3.4.1.2.4.65", 1, ".3.4.1.3.4.65", []byte{0xe0})
	r.must(".5.8.1.9.3.1", 6)
	r.must(".5.8.1.3.3.1", "[fo9]A")
	r.must(".5.8.1.9.3.1", 7)
	r.wantNum(".6.18.0", 6) // not ready
	r.must(font(8, 4), 8)
	r.must(".6.3.0", activation(10, 128, r.store(1, "[fo9]A", 1)))
	r.wantNum(font(8, 4), 5)
	// Without the states, as in version 1.
	r.must(".6.3.0", activation(10, 128, messageID(7, 1, 0)))
	r.refuses(gosnmp.BadValue, font(8, 4), 10)
	r.must(font(8, 4), 7)
	r.must(font(8, 4), 10)
	r.must(font(5, 4), 2)
	r.must(".6.3.0", activation(10, 128, r.store(1, "[fo9]A", 1)))
}

func TestBlankMessages(t *testing.T) {
	r := start(t, Config{Version: 2})
	r.wantStr(".6.5.0", string(messageID(7, 1, 0)))
	r.wantNum(".5.8.1.8.7.255", 255)
	r.wantNum(".5.8.1.5.7.9", 0)
	r.refuses(gosnmp.GenErr, ".5.8.1.3.7.9", "A")
	r.refuses(gosnmp.BadValue, ".5.8.1.9.7.9", 6)
	r.must(".6.3.0", activation(65535, 200, messageID(7, 150, 0)))
	// It stays dark for anything less than its number.
	id := r.store(1, "HELLO", 1)
	r.refuses(gosnmp.GenErr, ".6.3.0", activation(10, 149, id))
	r.wantNum(".6.17.0", 3)
	r.must(".6.3.0", activation(10, 150, id))
	r.refuses(gosnmp.GenErr, ".6.3.0", activation(10, 255, messageID(7, 256, 0)))
	r.wantNum(".6.17.0", 6)
	r.pass(11 * time.Minute)
	r.wantStr(".6.5.0", string(messageID(7, 1, 0)))
	r.wantNum(".6.7.0", 14)
}

func TestStatesOfVersion2(t *testing.T) {
	r := start(t, Config{Version: 2, ValidateTime: time.Hour})
	const status, text = ".5.8.1.9.3.1", ".5.8.1.3.3.1"
	r.must(status, 9-1) // not used already, which is fine
	r.refuses(gosnmp.BadValue, status, 7)
	r.must(status, 6)
	r.must(status, 6)
	r.refuses(gosnmp.BadValue, status, 4)
	r.refuses(gosnmp.GenErr, status, 7, text, "A")
	r.must(text, "A")
	r.must(status, 7)
	r.refuses(gosnmp.BadValue, status, 6)
	r.refuses(gosnmp.GenErr, text, "B")
	r.must(status, 8)
	r.wantNum(status, 1)
}

func TestLocalControlOfVersion2(t *testing.T) {
	r := start(t, Config{Version: 2})
	id := r.store(1, "CENTRAL", 128)
	r.refuses(gosnmp.BadValue, ".6.1.0", 4)
	r.refuses(gosnmp.BadValue, ".6.1.0", 2)
	r.do(Action{Do: "local", On: true})
	r.refuses(gosnmp.GenErr, ".4.8.0", 20)
	r.refuses(gosnmp.GenErr, ".6.3.0", activation(10, 255, id))
	r.wantNum(".6.17.0", 9)
	r.refuses(gosnmp.GenErr, ".6.1.0", 5, ".4.8.0", 20)
	r.must(".6.1.0", 5)
	r.must(".4.8.0", 20)
	r.must(".6.3.0", activation(10, 255, id))
}

func TestDefaultsAtActivation(t *testing.T) {
	r := start(t, Config{Version: 2, Colors: "full"})
	r.must(".4.13.0", []byte{255, 0, 0}, ".4.8.0", 25)
	r.refuses(gosnmp.BadValue, ".4.13.0", []byte{1})
	r.refuses(gosnmp.GenErr, ".4.2.0", 1)
	r.must(".6.3.0", activation(10, 255, r.store(1, "I", 128)))
	r.must(".4.13.0", []byte{0, 255, 0}, ".4.8.0", 30)
	r.wantStr(".4.25.0", "\xff\x00\x00")
	r.wantNum(".4.22.0", 25)
	red := false
	for i, c := range r.Picture() {
		if red = red || c != 0; c != 0 && i%3 != 0 {
			t.Fatal("the message changed with the default")
		}
	}
	if !red {
		t.Error("nothing is lit")
	}
}

func TestFaultsOfVersion2(t *testing.T) {
	r := start(t, Config{Version: 2})
	r.must(".6.3.0", activation(10, 255, r.store(1, "I", 128)))
	r.wantNum(".9.7.1.0", 0)
	r.do(Action{Do: "linePower"})
	r.do(Action{Do: "fan", On: true})
	r.do(Action{Do: "door", On: true})
	r.wantNum(".9.7.1.0", 1<<2|1<<10|1<<13)
	r.wantStr(".9.7.11.0", "\x01")
	r.wantNum(".9.7.13.1.4.1", 3)
	r.wantNum(".9.7.13.1.4.2", 2)
	r.wantStr(".9.7.14.0", "\x02")
	r.wantNum(".9.7.17.1.4.2", 3)
	r.must(".9.7.17.1.6.2", 3)
	r.wantNum(".9.7.17.1.6.2", 3)
	r.wantNum(".9.7.17.1.6.1", 2)
	r.refuses(gosnmp.BadValue, ".9.7.17.1.6.2", 4)
	r.pass(time.Minute)
	r.wantNum(".9.7.17.1.6.2", 2)
	r.do(Action{Do: "cabinetTemp", Value: 65})
	r.wantStr(".9.9.7.0", "\x01")
	lit := func() bool { return bytes.ContainsFunc(r.Picture(), func(c rune) bool { return c != 0 }) }
	if !lit() {
		t.Error("the sign went dark with a warning")
	}
	r.do(Action{Do: "cabinetTemp", Value: 80})
	r.wantStr(".9.9.8.0", "\x01")
	if r.num(".9.7.1.0")&(1<<11) == 0 || lit() {
		t.Error("a critical temperature leaves the sign on")
	}
	r.wantStr(".5.8.1.3.5.1", "I")
	r.do(Action{Do: "cabinetTemp", Value: 20})
	if !lit() {
		t.Error("the sign stays dark")
	}
	r.do(Action{Do: "pixels", Value: 1})
	x, y := r.num(".9.7.3.1.3.3.1"), r.num(".9.7.3.1.4.3.1")
	at := (y-1)*125 + x - 1
	b := r.str(".9.7.18.1.2." + fmt.Sprint(at/3200+1))
	if at %= 3200; b[at/8] != 1<<(at%8) {
		t.Errorf("pixel %d is not in the map", at)
	}
	r.wantNum(".9.7.20.0", 1)
}

func TestLightOfVersion2(t *testing.T) {
	r := start(t, Config{Version: 2})
	r.do(Action{Do: "daylight", Value: 100})
	r.must(".7.1.0", 6)
	r.wantNum(".7.6.0", 8) // the brightest row
	r.refuses(gosnmp.BadValue, ".7.6.0", 9)
	r.must(".7.6.0", 1)
	r.wantNum(".7.9.0", 65535/8)
	r.must(".7.1.0", 5)
	r.wantNum(".7.6.0", 2)
	r.must(".7.6.0", 16)
	r.wantNum(".7.9.0", 65535)
}
