package ntcip

import (
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"
)

// exampleFile is the study 1 data file of NTCIP 1206 annex C.3.1.7 with its
// first two hours, put together from the octets printed there. The times,
// which it leaves open, are 2001-09-05 from 00:00. by1102 writes the same
// the way NTCIP 1102 has OER.
func exampleFile(by1102 bool) []byte {
	var s strings.Builder
	add := func(format string, args ...any) { fmt.Fprintf(&s, format+" ", args...) }
	quantity, three := "", ""
	if by1102 {
		quantity, three = "01 ", "00 "
	}
	const node = "2b 06 01 04 01 89 36 04 02 09"
	add("0b %s 0a 00 64", node)
	add(quantity + "26")
	add("0b %s 09 0a %s", node, node)
	add("02 05 05 01 02 03 00 00 00 00 02 00 00 00 00 01 01")
	add("02 07 07 01 01 " + three + "00 0e 10 04 01 02 03")
	add("02 04 01 09 52 6f 75 74 65 20 33 30 31")
	for i := 1; i <= 17; i++ {
		heading, from := "0d "+node+" 04 07 01", i
		if i > 2 {
			heading, from = "0c "+node+" 01 04", i-2
		}
		add("02 06 08 %02x 01 %s %s00 00 %02x %s00 00 %02x 03 01", i, heading, three, from, three, from+1)
	}
	for i := 1; i <= 15; i++ {
		add("02 06 0b 01 01 %02x %02x 01", i, i+2)
	}
	add("02 06 0b 01 02 01 01 01 02 06 0b 01 02 02 02 01")
	add("02 06 1e " + quantity + "02")
	add("01 01 3b 95 6b 00 3b 95 79 10 " + three + "00 00 01 02 1f 01")
	add("09 52 07 03 02 06 02 02 0f 01 03 02 01 00 02 07 6a 03 04 01 04 02 01 1a 02 01 02 01 00 ac")
	add("01 02 3b 95 79 10 3b 95 87 20 " + three + "00 00 01 02 3d 02")
	add("00 06 00 42 00 02 00 04 00 02 00 05 00 03 00 02 00 1c 00 02 00 05 00 02 00 05 00 02 00 01")
	add("00 09 01 14 00 04 00 03 00 09 00 04 00 02 00 04 00 17 00 05 00 02 00 09 00 04 00 00 00 f2")
	b, err := hex.DecodeString(strings.ReplaceAll(s.String(), " ", ""))
	if err != nil {
		panic(err)
	}
	return b
}

func TestStandardsExample(t *testing.T) {
	for _, by1102 := range []bool{false, true} {
		f, err := parseStationFile(exampleFile(by1102))
		if err != nil {
			t.Fatal(err)
		}
		if site, _ := f.objects["4.1"].([]byte); string(site) != "Route 301" || len(f.rows) != 2 {
			t.Fatalf("site %q, %d rows", site, len(f.rows))
		}
		h := f.setup()[1]
		if len(h) != 2 || len(h[0]) != 15 || len(h[1]) != 2 {
			t.Fatalf("bins: %+v", h)
		}
		got, err := h.readings(f.rows[1], -5*time.Hour)
		if err != nil || len(got) != 1 {
			t.Fatal(got, err)
		}
		// 01:00 to 02:00: the end, five hours west of Greenwich.
		if want := time.Date(2001, 9, 5, 7, 0, 0, 0, time.UTC); !got[0].Time.Equal(want) {
			t.Errorf("time %s, not %s", got[0].Time.UTC(), want)
		}
		// The example has its classes at an object that is the axle number in
		// the MIB as published, so they stay nameless.
		for k, want := range map[string]float64{"study1.array1.heading1_2.volume": 0x42, "study1.array2.heading1_2.volume": 0x114, "study1.array2.heading1_15.volume": 0xf2,
			"study1.array1.volume": 0x6 + 0x42 + 2 + 4 + 2 + 5 + 3 + 2 + 0x1c + 2 + 5 + 2 + 5 + 2 + 1} {
			if got[0].Values[k] != want {
				t.Errorf("%s is %v, not %v", k, got[0].Values[k], want)
			}
		}
	}
}

func TestBrokenStationFiles(t *testing.T) {
	whole := exampleFile(false)
	for n := range whole {
		if _, err := parseStationFile(whole[:n]); err == nil {
			t.Fatalf("%d of %d octets were taken for a whole file", n, len(whole))
		}
	}
}

func FuzzStationFile(f *testing.F) {
	f.Add(exampleFile(false))
	f.Add(exampleFile(true))
	f.Add([]byte{0x30, 0x80})
	f.Fuzz(func(t *testing.T, b []byte) {
		file, err := parseStationFile(b)
		if err != nil {
			return
		}
		setup := file.setup()
		for _, r := range file.rows {
			if h := setup[r.study]; len(h) > 0 && r.end > r.start {
				h.readings(r, 0)
			}
		}
	})
}

func TestSeveralIntervalsInARow(t *testing.T) {
	h := headings{{{what: "class", name: "class1"}, {what: "class", name: "class2"}}}
	got, err := h.readings(dataRow{study: 3, start: 0, end: 1800, records: 2, data: []byte{1, 1, 2, 3, 4}}, 0)
	if err != nil || len(got) != 2 || got[0].Time.Unix() != 900 || got[1].Time.Unix() != 1800 || got[0].Values["study3.volume"] != 3.0 || got[1].Values["study3.class2.volume"] != 4.0 {
		t.Errorf("%v, %v", got, err)
	}
	if _, err := h.readings(dataRow{study: 3, start: 0, end: 1800, records: 2, data: []byte{1, 1, 2, 3}}, 0); err == nil {
		t.Error("a row that is too short was taken")
	}
}
