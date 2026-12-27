// Package signalperf works out how well a traffic signal serves its traffic
// from a log of what its lights and detectors did, to a tenth of a second.
//
// Events have the numbers of the "Indiana Traffic Signal Hi Resolution Data
// Logger Enumerations" (Purdue University and Indiana DOT), which the makers
// of signal controllers use for such logs.
package signalperf

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The events that are used. Others are kept, but nothing reads them.
const (
	GreenBegins     = 1 // by phase, like all up to 45
	GapOut          = 4
	MaxOut          = 5
	ForceOff        = 6
	GreenEnds       = 7
	YellowBegins    = 8
	YellowEnds      = 9
	RedClearBegins  = 10
	RedClearEnds    = 11
	WalkBegins      = 21
	PedClearBegins  = 22
	DontWalkBegins  = 23
	PedCall         = 45
	DetectorOff     = 81 // by detector
	DetectorOn      = 82
	PreemptCallOn   = 102 // by preempt
	PreemptCallOff  = 104
	PatternChange   = 131
	FlashChange     = 173 // unitFlashStatus of NTCIP 1202; 2 is not in flash
	flashNone       = 2
	largestStandard = 255

	// The log can't say by itself that it has a hole, so the edge node adds
	// two events of its own, outside the range of the standard ones.
	Interrupted = 1000 // what happened before this one isn't known
	Alive       = 1001 // nothing happened, but the log goes on
)

// Silence is how long a log may have no event at all before it counts as
// interrupted. Whoever writes one has to write Alive more often than that.
const Silence = 10 * time.Minute

// Event is one entry of the log.
type Event struct {
	Time  time.Time
	Code  int
	Param int
}

// Resolution is that of the times in a log.
const Resolution = 100 * time.Millisecond

// MaxEvents is the most one file or request may have.
const MaxEvents = 1_000_000

const timeFormat = "2006-01-02T15:04:05.0Z"

// Line is the event as a line of CSV.
func (e Event) Line() []byte {
	return fmt.Appendf(nil, "%s,%d,%d", e.Time.UTC().Format(timeFormat), e.Code, e.Param)
}

// ParseCSV reads events, one to a line: time, event code, parameter. A
// column before the time, as exports for several signals have, is skipped,
// and so is a line of headings. Times without a zone are in loc.
func ParseCSV(r io.Reader, loc *time.Location) ([]Event, error) {
	var out []Event
	column := -1 // of the time
	s := bufio.NewScanner(r)
	for n := 1; s.Scan(); n++ {
		text := strings.TrimSpace(strings.TrimPrefix(s.Text(), "\ufeff"))
		if text == "" {
			continue
		}
		f := strings.Split(text, ",")
		for i := range f {
			f[i] = strings.Trim(strings.TrimSpace(f[i]), `"`)
		}
		if len(f) != 3 && len(f) != 4 {
			if len(out) == 0 && n <= 20 {
				continue // some logs begin with a few lines about the controller
			}
			return nil, fmt.Errorf("line %d: expected time, event code and parameter", n)
		}
		at := len(f) - 3
		t, err := parseTime(f[at], loc)
		if err != nil {
			if len(out) == 0 && n <= 20 {
				continue
			}
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if column < 0 {
			column = at
		} else if column != at {
			return nil, fmt.Errorf("line %d: has another number of columns than the lines before", n)
		}
		code, err1 := strconv.Atoi(f[at+1])
		param, err2 := strconv.Atoi(f[at+2])
		if err1 != nil || err2 != nil || code < 0 || param < 0 || param > 65535 || code > largestStandard && code != Interrupted && code != Alive {
			return nil, fmt.Errorf("line %d: the event code must be 0 to 255 and the parameter 0 to 65535", n)
		}
		if len(out) == MaxEvents {
			return nil, fmt.Errorf("more than %d events; send them in parts", MaxEvents)
		}
		out = append(out, Event{t, code, param})
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("no events found; each line needs a time, an event code and a parameter, like 2026-12-01 08:00:00.1,1,2")
	}
	return out, nil
}

func parseTime(s string, loc *time.Location) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "1/2/2006 15:04:05", "1/2/2006 3:04:05 PM"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a time like 2026-12-01 08:00:00.1", s)
}

// A minute of events is kept as one piece: for each event its tenth of a
// second, code and parameter, two bytes each.
const packed = 6

// Pack adds events of one minute to what is kept of it, and tells how many
// were new. Those that are there already are left out, so that a log may be
// sent twice. Events of the same tenth keep the order they came in.
func Pack(have []byte, minute time.Time, events []Event) ([]byte, int) {
	seen := make(map[[packed]byte]bool, len(have)/packed+len(events))
	var all [][packed]byte
	for b := range slices.Chunk(have, packed) {
		if len(b) == packed {
			seen[[packed]byte(b)] = true
			all = append(all, [packed]byte(b))
		}
	}
	added := 0
	for _, e := range events {
		var b [packed]byte
		binary.BigEndian.PutUint16(b[0:], uint16(e.Time.Sub(minute)/Resolution))
		binary.BigEndian.PutUint16(b[2:], uint16(e.Code))
		binary.BigEndian.PutUint16(b[4:], uint16(e.Param))
		if !seen[b] {
			seen[b] = true
			all = append(all, b)
			added++
		}
	}
	slices.SortStableFunc(all, func(x, y [packed]byte) int { return bytes.Compare(x[:2], y[:2]) })
	out := make([]byte, 0, len(all)*packed)
	for _, b := range all {
		out = append(out, b[:]...)
	}
	return out, added
}

// Unpack is the reverse of Pack; it adds to events.
func Unpack(events []Event, minute time.Time, b []byte) []Event {
	for ; len(b) >= packed; b = b[packed:] {
		events = append(events, Event{minute.Add(time.Duration(binary.BigEndian.Uint16(b)) * Resolution),
			int(binary.BigEndian.Uint16(b[2:])), int(binary.BigEndian.Uint16(b[4:]))})
	}
	return events
}
