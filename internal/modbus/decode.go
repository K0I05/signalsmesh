package modbus

import (
	"fmt"
	"math"
	"strconv"
)

// Types a point can be read as. Multi-register values are big-endian by
// default (high word first); WordSwap reverses the words, which many meters
// need.
var registerCount = map[string]int{
	"uint16": 1, "int16": 1, "uint32": 2, "int32": 2, "float32": 2,
	"uint64": 4, "int64": 4, "float64": 4,
}

// Registers is how many registers a type takes, or 0 if the type is unknown.
func Registers(typ string) int { return registerCount[typ] }

// Decode turns registers into a number. wordSwap puts the low word first.
func Decode(typ string, regs []uint16, wordSwap bool) (float64, error) {
	n := registerCount[typ]
	if n == 0 {
		return 0, fmt.Errorf("unknown type %q", typ)
	}
	if len(regs) != n {
		return 0, fmt.Errorf("%s needs %d registers, got %d", typ, n, len(regs))
	}
	var u uint64
	for i := 0; i < n; i++ {
		r := regs[i]
		if wordSwap {
			r = regs[n-1-i]
		}
		u = u<<16 | uint64(r)
	}
	switch typ {
	case "uint16", "uint32", "uint64":
		return float64(u), nil
	case "int16":
		return float64(int16(u)), nil
	case "int32":
		return float64(int32(u)), nil
	case "int64":
		return float64(int64(u)), nil
	case "float32":
		// Go through the shortest decimal form so 21.05 stays 21.05, not 21.049999237.
		f := math.Float32frombits(uint32(u))
		v, _ := strconv.ParseFloat(strconv.FormatFloat(float64(f), 'g', -1, 32), 64)
		return v, nil
	default: // float64
		return math.Float64frombits(u), nil
	}
}

// Encode is the reverse of Decode, for writes. Integer types round v and
// refuse values out of range.
func Encode(typ string, v float64, wordSwap bool) ([]uint16, error) {
	n := registerCount[typ]
	if n == 0 {
		return nil, fmt.Errorf("unknown type %q", typ)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, fmt.Errorf("cannot write %v", v)
	}
	r := math.Round(v)
	ranges := map[string][2]float64{
		"uint16": {0, math.MaxUint16}, "int16": {math.MinInt16, math.MaxInt16},
		"uint32": {0, math.MaxUint32}, "int32": {math.MinInt32, math.MaxInt32},
		"uint64": {0, 1 << 63}, "int64": {math.MinInt64, math.MaxInt64},
	}
	var u uint64
	switch typ {
	case "float32":
		u = uint64(math.Float32bits(float32(v)))
	case "float64":
		u = math.Float64bits(v)
	default:
		if lim := ranges[typ]; r < lim[0] || r > lim[1] {
			return nil, fmt.Errorf("%v is out of range for %s", v, typ)
		}
		if typ[0] == 'u' {
			u = uint64(r)
		} else {
			u = uint64(int64(r))
		}
	}
	out := make([]uint16, n)
	for i := n - 1; i >= 0; i-- {
		out[i] = uint16(u)
		u >>= 16
	}
	if wordSwap {
		for i, j := 0, n-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, nil
}
