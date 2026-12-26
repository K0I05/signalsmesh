package dmssim

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMarkup(t *testing.T) {
	s, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]int{
		"":                               synNone,
		"HELLO":                          synNone,
		"[[A]] ]]":                       synNone,
		"[jp3][jl3]A[nl]B[np]C":          synNone,
		"[JP2]A":                         synNone,
		"[pt20o5]A[np]B":                 synNone,
		"[fo2]A[fo]B":                    synNone,
		"[fl]A[/fl]":                     synNone,
		"[flt5o5]A[/fl]":                 synNone,
		"[f1]":                           synNone,
		"[hc41]":                         synNone,
		"[cf9]A":                         synNone,
		"[g1]":                           synTag, // graphics came with version 2
		"[tr1,1,5,5]A":                   synTag,
		"[pb1]":                          synTag,
		"[cf1]A":                         synTagValue, // an amber sign
		"[jl9]A":                         synTagValue,
		"[fo1,0000]A":                    synTagValue, // so did checksums in tags
		"[f4,9][f1,12]":                  synNone,
		"[f12]":                          synTag,
		"[pt0o0]A":                       synNone,
		"[fo9]A":                         synFont,
		"[jp3":                           synTag,
		"A\x01B":                         synChar,
		strings.Repeat("W", 60):          synTooBig,
		"A[nl]B[nl]C[nl]D":               synTooBig,
		strings.Repeat("A[np]", 6) + "B": synPages,
	} {
		_, e := s.markup().parse([]byte(text))
		got := synNone
		if e != nil {
			got = e.code
		}
		if got != want {
			t.Errorf("%q: %s, want %s", text, syntaxNames[got], syntaxNames[want])
		}
	}
}

// face draws a message as text, from the first to the last lit row.
func face(s *Sign, text string, after time.Duration) string {
	m, e := s.markup().parse([]byte(text))
	if e != nil {
		return e.Error()
	}
	pix := s.markup().draw(m, after)
	var rows []string
	for y := range s.cfg.Height {
		b := strings.Builder{}
		for _, p := range pix[y*s.cfg.Width : (y+1)*s.cfg.Width] {
			b.WriteByte(".#"[min(p, 1)])
		}
		rows = append(rows, b.String())
	}
	return strings.Join(rows, "\n")
}

func TestLayout(t *testing.T) {
	s, err := New(Config{Width: 20, Height: 8})
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{
		"[jp2][jl2]TI":      "#####.###...........",
		"[jp2][jl3]TI":      ".....#####.###......",
		"[jp2][jl4]TI":      "...........#####.###",
		"[jp2][jl2]T[jl4]I": "#####............###",
		"[jp2][jl2][sc6]TI": "#####......###......",
		"[jp4][jl2]T":       "....................",
	} {
		if got := strings.SplitN(face(s, text, 0), "\n", 2)[0]; got != want {
			t.Errorf("%s: the first row is\n%s, want\n%s", text, got, want)
		}
	}
	if face(s, "[jp2][jl2]T", 0) == face(s, "[jp4][jl2]T", 0) {
		t.Error("the bottom of the page is its top")
	}
}

func TestFlashAndPages(t *testing.T) {
	s, err := New(Config{Width: 20, Height: 8})
	if err != nil {
		t.Fatal(err)
	}
	dark := face(s, "", 0)
	const flash = "[flt10o5]T[/fl]"
	for ms, lit := range map[int]bool{0: true, 900: true, 1100: false, 1400: false, 1600: true} {
		if got := face(s, flash, time.Duration(ms)*time.Millisecond) != dark; got != lit {
			t.Errorf("after %d ms lit is %v", ms, got)
		}
	}
	const pages = "[pt10o5]T[np]I"
	for ms, want := range map[int]string{0: "T", 1200: "", 1600: "I", 2700: "", 3100: "T"} {
		if face(s, pages, time.Duration(ms)*time.Millisecond) != face(s, want, 0) {
			t.Errorf("after %d ms the sign does not show %q", ms, want)
		}
	}
}

// The examples in the markup section of version 2, which says more than that
// of version 1.
func TestFieldFormats(t *testing.T) {
	at := surroundings{now: time.Date(2000, 4, 3, 9, 0, 0, 0, time.UTC), temperature: -10, speed: 114}
	for _, c := range []struct {
		id, width int
		want      string
	}{
		{1, 0, " 9:00"}, {1, 5, " 9:00"}, {2, 0, "09:00"}, {3, 0, "-10"}, {3, 2, "  "}, {4, 0, "14"}, {4, 3, " 14"},
		{5, 0, "114"}, {5, 2, "--"}, {6, 0, "71"}, {6, 3, " 71"}, {7, 0, "MON"}, {8, 0, "03"}, {9, 0, "04"}, {10, 0, "00"},
		{2, 7, "  09:00"}, {8, 4, "  03"}, {3, 5, "  -10"}, {11, 0, "2000"}, {12, 0, " 9:00 AM"}, {13, 0, " 9:00 am"},
	} {
		if got := fieldText(c.id, c.width, at); got != c.want {
			t.Errorf("field %d,%d is %q, want %q", c.id, c.width, got, c.want)
		}
	}
	if got := fieldText(3, 0, surroundings{temperature: -100}); got != "   " {
		t.Errorf("a temperature out of range is %q", got)
	}
}

func TestMovingText(t *testing.T) {
	s, err := New(Config{Width: 40, Height: 8})
	if err != nil {
		t.Fatal(err)
	}
	// TIM takes 5+1+3+1+5 pixels and one between copies.
	const text = "#####.###.#...#"
	at := func(tag string, tenths int) string {
		row := strings.SplitN(face(s, "[jp2][jl2]"+tag, time.Duration(tenths)*100*time.Millisecond), "\n", 2)[0]
		return row[:10]
	}
	for _, c := range []struct {
		tag    string
		tenths int
		want   string
	}{
		// To the left from the first character, the last step cut short.
		{"[mvll10,3,2,TIM]", 0, text[:10]}, {"[mvll10,3,2,TIM]", 1, text[:10]}, {"[mvll10,3,2,TIM]", 2, text[3:13]},
		{"[mvll10,3,2,TIM]", 4, text[5:]}, {"[mvll10,3,2,TIM]", 6, text[:10]},
		{"[mvl9l10,3,2,TIM]", 12, text[5:]}, {"[mvl9l10,3,2,TIM]", 13, text[:10]}, {"[mvl10l10,3,2,TIM]", 13, text[5:]},
		// To the right from the last one.
		{"[mvlr10,3,2,TIM]", 0, text[5:]}, {"[mvlr10,3,2,TIM]", 2, text[2:12]}, {"[mvlr10,3,2,TIM]", 4, text[:10]},
		// Text that fits stays.
		{"[mvll10,1,1,T]", 7, "#####....."}, {"[mvlr10,1,1,T]", 7, ".....#####"},
		// Around and around.
		{"[mvcl10,1,1,TIM]", 0, text[:10]}, {"[mvcl10,1,1,TIM]", 10, text[10:] + ".####"}, {"[mvcl10,1,1,TIM]", 16, text[:10]},
		{"[mvcr10,1,1,TIM]", 0, text[5:]}, {"[mvcr10,1,1,TIM]", 7, "#." + "#####.##"}, {"[mvcr10,1,1,TIM]", 16, text[5:]},
		{"[mvcl10,1,1,T]", 0, "#####.####"},
	} {
		if got := at(c.tag, c.tenths); got != c.want {
			t.Errorf("%s after %d: %s, want %s", c.tag, c.tenths, got, c.want)
		}
	}
}

// The space of a spacing tag comes before the characters it applies to:
// T*H*I*S*_**I**S**_**A**_*T*E*S*T, where a * is one pixel.
func TestCharacterSpacing(t *testing.T) {
	s, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	m, bad := s.markup().parse([]byte("[jl2]THIS [sc2]IS A [/sc]TEST"))
	if bad != nil {
		t.Fatal(bad)
	}
	var gaps []int
	p := m.pages[0].regions[0].placed
	for i := 1; i < len(p); i++ {
		gaps = append(gaps, p[i].x-p[i-1].x-p[i-1].glyph.width)
	}
	if want := []int{1, 1, 1, 1, 2, 2, 2, 2, 2, 1, 1, 1, 1}; !slices.Equal(gaps, want) {
		t.Errorf("the gaps are %v, want %v", gaps, want)
	}
}

func FuzzMarkup(f *testing.F) {
	for _, s := range []string{"[jp3]A[nl]B", "[mvcl2,1,20,HELLO]", "[flt5o5]A[/fl][np][pt3o0]B", "[hc7f][sc3]A[/sc]", "[cb0][cf9][f3,2]", "[tr2,3,40,9]A[cr1,1,0,5,3][g2,5,6][pb1,2,3]"} {
		f.Add(s)
	}
	var signs []*Sign
	for _, cfg := range []Config{{Colors: "ten"}, {Version: 2, Colors: "full"}, {Version: 2, Kind: "char"}} {
		s, err := New(cfg)
		if err != nil {
			f.Fatal(err)
		}
		for i := range s.graphics {
			s.graphics[i].width, s.graphics[i].status = 1+i*13, tableReady
		}
		signs = append(signs, s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		for _, s := range signs {
			if m, e := s.markup().parse([]byte(text)); e == nil {
				for _, at := range []time.Duration{0, time.Second, time.Hour} {
					s.markup().draw(m, at)
				}
			}
		}
	})
}
