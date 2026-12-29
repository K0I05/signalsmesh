package geomet

import (
	"encoding/binary"
	"errors"
	"math"
)

// grid is a layer over a box.
type grid struct {
	w, h         int
	west, north  float64 // the corner of the first value
	stepX, stepY float64
	values       []float32
}

var errTIFF = errors.New("the forecast service sends a map that cannot be read")

// parseTIFF reads the one kind of GeoTIFF that the service sends: 32-bit
// floating point numbers, one band, not compressed.
func parseTIFF(b []byte) (*grid, error) {
	if len(b) < 8 || string(b[:4]) != "II*\x00" {
		return nil, errTIFF
	}
	le := binary.LittleEndian
	size := uint64(len(b))
	at := uint64(le.Uint32(b[4:]))
	if at+2 > size {
		return nil, errTIFF
	}
	n := uint64(le.Uint16(b[at:]))
	if at+2+n*12 > size {
		return nil, errTIFF
	}
	numbers := map[uint16][]float64{}
	for i := range n {
		e := b[at+2+i*12:]
		tag, kind, count := le.Uint16(e), le.Uint16(e[2:]), uint64(le.Uint32(e[4:]))
		width := map[uint16]uint64{3: 2, 4: 4, 12: 8}[kind]
		if width == 0 || count == 0 || count > 1<<16 {
			continue
		}
		from := e[8:12]
		if width*count > 4 {
			o := uint64(le.Uint32(e[8:]))
			if o+width*count > size {
				return nil, errTIFF
			}
			from = b[o : o+width*count]
		}
		list := make([]float64, count)
		for k := range list {
			switch kind {
			case 3:
				list[k] = float64(le.Uint16(from[k*2:]))
			case 4:
				list[k] = float64(le.Uint32(from[k*4:]))
			case 12:
				list[k] = math.Float64frombits(le.Uint64(from[k*8:]))
			}
		}
		numbers[tag] = list
	}
	one := func(tag uint16, def int) int {
		if v := numbers[tag]; len(v) > 0 {
			return int(v[0])
		}
		return def
	}
	g := &grid{w: one(256, 0), h: one(257, 0)}
	offsets, lengths, scale, tie := numbers[273], numbers[279], numbers[33550], numbers[33922]
	if g.w < 1 || g.h < 1 || g.w > 1000 || g.h > 1000 || one(258, 1) != 32 || one(259, 1) != 1 || one(277, 1) != 1 || one(339, 1) != 3 ||
		len(offsets) == 0 || len(offsets) != len(lengths) || len(scale) < 2 || len(tie) < 6 {
		return nil, errTIFF
	}
	g.stepX, g.stepY = scale[0], scale[1]
	g.west, g.north = tie[3]-tie[0]*g.stepX, tie[4]+tie[1]*g.stepY
	if !(g.stepX > 0) || !(g.stepY > 0) {
		return nil, errTIFF
	}
	for i := range offsets {
		o, l := uint64(offsets[i]), uint64(lengths[i])
		if o+l > size || l%4 != 0 {
			return nil, errTIFF
		}
		if i == len(offsets)-1 {
			// The last strip may be as long as the others, with rows that are
			// not part of the map. It is where nothing falls.
			l = min(l, uint64(max(g.w*g.h-len(g.values), 0))*4)
		}
		for ; l > 0; o, l = o+4, l-4 {
			g.values = append(g.values, math.Float32frombits(le.Uint32(b[o:])))
		}
		if len(g.values) > g.w*g.h {
			return nil, errTIFF
		}
	}
	if len(g.values) != g.w*g.h {
		return nil, errTIFF
	}
	return g, nil
}

// at is the value of the cell that a point is in, NaN outside.
func (g *grid) at(p Point) float64 {
	x, y := int(math.Floor((p.Lon-g.west)/g.stepX)), int(math.Floor((g.north-p.Lat)/g.stepY))
	if x < 0 || y < 0 || x >= g.w || y >= g.h {
		return math.NaN()
	}
	return float64(g.values[y*g.w+x])
}
