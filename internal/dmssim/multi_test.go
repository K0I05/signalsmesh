package dmssim

import (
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

func FuzzMarkup(f *testing.F) {
	for _, s := range []string{"[jp3]A[nl]B", "[mvcl2,1,20,HELLO]", "[flt5o5]A[/fl][np][pt3o0]B", "[hc7f][sc3]A[/sc]", "[cb0][cf9][f3,2]"} {
		f.Add(s)
	}
	s, err := New(Config{Color: true})
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if m, e := s.markup().parse([]byte(text)); e == nil {
			for _, at := range []time.Duration{0, time.Second, time.Hour} {
				s.markup().draw(m, at)
			}
		}
	})
}
