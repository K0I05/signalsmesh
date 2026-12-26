package dmssim

import "encoding/binary"

// lighting is the brightness control: a table from ambient light to one of
// a number of levels.
type lighting struct {
	manual    bool
	level     int // manual level
	photocell int // 0 to maxPhotocell
	rows      []lightRow
	at        int // row in use, from 0
	err       int // dmsIllumBrightnessValuesError
}

type lightRow struct{ output, down, up int }

const maxPhotocell, brightLevels = 1023, 16

func (l *lighting) init() {
	l.photocell, l.err = 512, 2
	// Eight steps, each overlapping the next so that it does not flicker.
	for i := range 8 {
		r := lightRow{output: 65535 * (i + 1) / 8, down: i*128 - 16, up: i*128 + 143}
		l.rows = append(l.rows, lightRow{r.output, max(r.down, 0), min(r.up, maxPhotocell)})
	}
	l.update(false)
}

// update moves to the row for the light there is. A failed photocell
// counts as full daylight, so that the sign stays readable.
func (l *lighting) update(failed bool) {
	p := l.photocell
	if failed {
		p = maxPhotocell
	}
	l.at = min(l.at, len(l.rows)-1)
	for l.at+1 < len(l.rows) && p > l.rows[l.at].up {
		l.at++
	}
	for l.at > 0 && p < l.rows[l.at].down {
		l.at--
	}
}

func (l *lighting) output() int {
	if l.manual {
		return 65535 * l.level / brightLevels
	}
	return l.rows[l.at].output
}

func (l *lighting) current() int {
	if l.manual {
		return l.level
	}
	return (l.rows[l.at].output*brightLevels + 32767) / 65535
}

func (l *lighting) encode() []byte {
	b := []byte{byte(len(l.rows))}
	for _, r := range l.rows {
		for _, n := range []int{r.output, r.down, r.up} {
			b = binary.BigEndian.AppendUint16(b, uint16(n))
		}
	}
	return b
}

// parseLight reads a table; the code is a dmsIllumBrightnessValuesError.
func parseLight(b []byte) ([]lightRow, int) {
	if len(b) == 0 || len(b) != 1+int(b[0])*6 || b[0] == 0 {
		return nil, 6
	}
	if int(b[0]) > brightLevels {
		return nil, 5
	}
	var rows []lightRow
	for b = b[1:]; len(b) > 0; b = b[6:] {
		n := func(i int) int { return int(binary.BigEndian.Uint16(b[i:])) }
		r := lightRow{n(0), n(2), n(4)}
		if r.up < r.down || r.up > maxPhotocell {
			return nil, 6
		}
		if len(rows) > 0 {
			last := rows[len(rows)-1]
			if r.output < last.output || r.down < last.down || r.up < last.up {
				return nil, 4
			}
			if r.down > last.up+1 {
				return nil, 3
			}
		} else if r.down != 0 {
			return nil, 3
		}
		rows = append(rows, r)
	}
	if rows[len(rows)-1].up < maxPhotocell {
		return nil, 3
	}
	return rows, 2
}
