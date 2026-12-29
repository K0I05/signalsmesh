package dnp3

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/dnp3/dnp3test"
)

const (
	askEvents = "01 3c0206 3c0306 3c0406"
	askAll    = "01 3c0106"
	confirm   = "00"
	quiet     = "153c02063c03063c0406"
)

func client(t *testing.T, o Options) (*dnp3test.Outstation, *Client) {
	s := dnp3test.New(t)
	o.Outstation, o.Master = 10, 1
	if o.Timeout == 0 {
		o.Timeout = time.Second
	}
	c := NewClient(s.Addr, o)
	t.Cleanup(c.Close)
	return s, c
}

func TestFrames(t *testing.T) {
	// The well known "reset link" from address 1024 to 1.
	b := frame{control: 0xC0, to: 1, from: 1024}.encode()
	if hex.EncodeToString(b) != "056405c001000004e921" {
		t.Errorf("% x", b)
	}
	data := bytes.Repeat([]byte{1, 2, 3}, 30)
	good := frame{control: 0x44, to: 1, from: 10, data: data}.encode()
	bad := slices.Clone(good)
	bad[30] ^= 1
	f, err := readFrame(bufio.NewReader(bytes.NewReader(slices.Concat([]byte("noise\x05"), bad, good))))
	if err != nil || f.to != 1 || f.from != 10 || !bytes.Equal(f.data, data) {
		t.Errorf("%+v, %v", f, err)
	}
}

func TestParsePoint(t *testing.T) {
	for in, want := range map[string]Point{"ai:3": {AnalogInput, 3}, "binary-output:0": {BinaryOutput, 0}, "fctr:65535": {FrozenCounter, 65535}} {
		if p, err := ParsePoint(in); err != nil || p != want {
			t.Errorf("%s: %v, %v", in, p, err)
		}
	}
	for _, in := range []string{"ai", "ai:", "ai:-1", "ai:65536", "xx:1", ""} {
		if _, err := ParsePoint(in); err == nil {
			t.Errorf("%q passed", in)
		}
	}
}

func TestRead(t *testing.T) {
	s, c := client(t, Options{})
	s.On(askAll, "00 00"+
		"01 02 00 00 02 81 01 80"+ // binary inputs: on, off, offline
		"01 01 00 08 11 05 02"+ // packed: 8, 10 and 17 are on
		"03 02 00 00 03 41 81 01 c1"+ // open, closed, between, both
		"1e 05 01 0000 0100 01 cdcccc3d 21 0000c07f"+ // 0.1, and out of range
		"1e 02 00 02 02 01 feff"+ // -2
		"14 05 00 00 00 ffffffff"+
		"0a 02 00 00 00 03") // has not been set since the restart
	s.On("01 280001 0400 0400", "00 00 28 03 00 04 04 01 00004842") // an output outside class 0
	s.On("01 1e0001 0900 0900", "00 04")                            // no such point
	want := map[string]any{"bi:0": true, "bi:1": false, "bi:8": true, "bi:9": false, "bi:17": true, "dbi:0": false, "dbi:1": true,
		"ai:0": 0.1, "ai:2": -2.0, "ctr:0": 4294967295.0, "ao:4": 50.0}
	bad := map[string]string{"bi:2": "offline", "dbi:2": "neither", "dbi:3": "same time", "ai:1": "out of range", "bo:0": "since its restart"}
	points := []Point{{AnalogInput, 9}}
	for name := range want {
		p, _ := ParsePoint(name)
		points = append(points, p)
	}
	got, err := c.Read(points)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range want {
		if p, _ := ParsePoint(name); got[p].Value != v || got[p].Bad != "" {
			t.Errorf("%s: %+v, want %v", name, got[p], v)
		}
	}
	for name, why := range bad {
		if p, _ := ParsePoint(name); got[p].Value != nil || !strings.Contains(got[p].Bad, why) {
			t.Errorf("%s: %+v, want %q", name, got[p], why)
		}
	}
	if _, ok := got[Point{AnalogInput, 9}]; ok {
		t.Error("a point that is not there")
	}
}

func TestEvents(t *testing.T) {
	s, c := client(t, Options{})
	at := time.Date(2026, 12, 29, 3, 4, 5, 678e6, time.UTC)
	c.now = func() time.Time { return at }
	stamp := hex.EncodeToString(fromTime(at))
	s.On(askEvents,
		"unasked 80 00", // it was just switched on
		"more 90 00 02 02 28 0100 0300 81"+stamp,                   // restarted, and wants the time
		"confirm 02 00 33 01 07 01"+stamp+"02 03 17 01 05 01 0a00", // 10 ms later; and there is more
		"confirm 00 00 20 07 28 0100 0000 01 0000803f"+stamp)
	s.On("02 5001 00 07 07 00", "00 00")
	s.On("02 3201 07 01"+stamp, "00 00")
	var got []Value
	if err := c.Events(func(v []Value) error {
		if n := count(s.Asked(), confirm); len(got) == 0 && n > 1 { // the one for the unasked message
			t.Error("confirmed before it was kept")
		}
		got = append(got, v...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := []Value{{Point: Point{BinaryInput, 3}, Value: true, Time: at}, {Point: Point{BinaryInput, 5}, Value: false, Time: at.Add(10 * time.Millisecond)},
		{Point: Point{AnalogInput, 0}, Value: 1.0, Time: at}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
	time.Sleep(20 * time.Millisecond)
	if asked := s.Asked(); asked[len(asked)-1] != confirm {
		t.Errorf("the last ones were not confirmed: %v", asked)
	}
}

func count(list []string, s string) (n int) {
	for _, l := range list {
		if l == s {
			n++
		}
	}
	return n
}

func TestEventsNotKept(t *testing.T) {
	s, c := client(t, Options{})
	s.On(askEvents, "confirm 00 00 02 01 17 01 05 81")
	full := errors.New("disk full")
	if err := c.Events(func([]Value) error { return full }); !errors.Is(err, full) {
		t.Errorf("got %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if asked := s.Asked(); count(asked, confirm) != 0 {
		t.Errorf("events that were not kept were confirmed: %v", asked)
	}
}

func TestEventsLost(t *testing.T) {
	s, c := client(t, Options{})
	keep := func([]Value) error { return nil }
	s.On(askEvents, "02 08", "00 08", "00 08", "00 00", "00 08") // the first has more, which is fetched at once
	for i, want := range []error{ErrLost, nil, nil, ErrLost} {
		if err := c.Events(keep); err != want {
			t.Errorf("%d: got %v, want %v", i, err, want)
		}
	}
}

func TestCommands(t *testing.T) {
	s, c := client(t, Options{})
	crob := "0c01 28 0100 0200 03 01 00000000 00000000 "
	s.On("03"+crob+"00", "00 00"+crob+"00")
	s.On("04"+crob+"00", "00 00"+crob+"00")
	if err := c.Operate(2, Relay{Code: LatchOn}); err != nil {
		t.Error(err)
	}
	if asked := s.Asked(); len(asked) != 3 || asked[0] != quiet || asked[1][:2] != "03" || asked[2][:2] != "04" {
		t.Errorf("asked %v", asked)
	}
	set := "2903 28 0100 0000 00004842 "
	s.On("03"+set+"00", "20 00"+set+"07")
	if err := c.Set(0, 50, Single); err == nil || !strings.Contains(err.Error(), "switched to local") {
		t.Errorf("got %v", err)
	}
	if asked := s.Asked(); len(asked) != 1 {
		t.Errorf("went on after a refusal: %v", asked)
	}
	if c.Set(0, 40000, Int16) == nil || c.Set(0, 1e39, Single) == nil || len(s.Asked()) != 0 {
		t.Error("sent a number that does not fit")
	}
	// A connection that has gone meanwhile is noticed before the command.
	s.Hangup()
	if err := c.Operate(2, Relay{Code: LatchOn}); err != nil {
		t.Error(err)
	}
	if err := c.Operate(9, Relay{Code: LatchOn}); err == nil || !strings.Contains(err.Error(), "does not know") {
		t.Errorf("got %v", err)
	}
}

func TestDirectWithoutAnswer(t *testing.T) {
	s, c := client(t, Options{Direct: true, Timeout: 100 * time.Millisecond})
	s.On("05 2902 28 0100 0000 3200 00", "nothing at all")
	if err := c.Set(0, 50, Int16); err == nil || !strings.Contains(err.Error(), "may or may not") {
		t.Errorf("got %v", err)
	}
	if asked := s.Asked(); len(asked) != 2 {
		t.Errorf("a command was sent again: %v", asked)
	}
}

func TestReadAfterHangup(t *testing.T) {
	s, c := client(t, Options{})
	s.On(askAll, "00 00 01 02 00 00 00 81")
	for range 2 {
		if got, err := c.Read(nil); err != nil || len(got) != 1 {
			t.Errorf("got %v, %v", got, err)
		}
		s.Hangup()
	}
}

func TestWrongAddress(t *testing.T) {
	s := dnp3test.New(t)
	c := NewClient(s.Addr, Options{Outstation: 11, Master: 1, Timeout: 100 * time.Millisecond})
	defer c.Close()
	if _, err := c.Read(nil); err == nil {
		t.Error("read from the wrong outstation")
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"01020000028101 80", "0c0128010002000301", "3301070100", "030100000341", "1e0502000000000000008001", "6e0528010000"} {
		b, _ := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		objects, _ := parse(b)
		values(objects)
	})
}
