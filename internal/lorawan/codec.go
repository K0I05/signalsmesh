package lorawan

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
)

// Codec says how to turn a device's payload bytes into stream values.
// Formats: "cayenne" (Cayenne LPP), "fields" (fixed byte positions) and
// "hex" (the payload as text in a stream called payload).
type Codec struct {
	Format string  `json:"format"`
	Fields []Field `json:"fields,omitempty"` // for "fields"
	// Ports limits decoding to these ports; others are stored as hex.
	Ports []int `json:"ports,omitempty"`
}

// Field reads one value at a fixed position.
type Field struct {
	Stream string  `json:"stream"`
	Offset int     `json:"offset"`
	Type   string  `json:"type"` // uint8, int8, uint16, int16, uint24, int24, uint32, int32, float32; add "le" for little-endian; bool with bit
	Bit    int     `json:"bit,omitempty"`
	Scale  float64 `json:"scale,omitempty"` // value = raw*scale + add; scale defaults to 1
	Add    float64 `json:"add,omitempty"`
}

var fieldStream = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.\-]{0,99}$`)

var fieldSizes = map[string]int{"uint8": 1, "int8": 1, "bool": 1, "uint16": 2, "int16": 2, "uint24": 3,
	"int24": 3, "uint32": 4, "int32": 4, "float32": 4}

// Check validates a codec.
func (c *Codec) Check() error {
	switch c.Format {
	case "", "hex", "cayenne":
		if len(c.Fields) > 0 {
			return errors.New("fields only apply to the fields format")
		}
	case "fields":
		if len(c.Fields) == 0 || len(c.Fields) > 64 {
			return errors.New("the fields format needs 1 to 64 fields")
		}
		seen := map[string]bool{}
		for i, f := range c.Fields {
			if !fieldStream.MatchString(f.Stream) || seen[f.Stream] {
				return fmt.Errorf("field %d: each field needs a unique, valid stream name", i+1)
			}
			seen[f.Stream] = true
			base := strings.TrimSuffix(f.Type, "le")
			if _, ok := fieldSizes[base]; !ok {
				return fmt.Errorf("field %s: unknown type %q", f.Stream, f.Type)
			}
			if f.Offset < 0 || f.Offset > 241 {
				return fmt.Errorf("field %s: offset must be 0 to 241", f.Stream)
			}
			if f.Bit < 0 || f.Bit > 7 {
				return fmt.Errorf("field %s: bit must be 0 to 7", f.Stream)
			}
		}
	default:
		return fmt.Errorf("unknown payload format %q (cayenne, fields or hex)", c.Format)
	}
	for _, p := range c.Ports {
		if p < 1 || p > 223 {
			return errors.New("ports must be 1 to 223")
		}
	}
	return nil
}

// Decode turns a payload into stream values.
func (c *Codec) Decode(port int, b []byte) (map[string]any, error) {
	if len(c.Ports) > 0 {
		ok := false
		for _, p := range c.Ports {
			ok = ok || p == port
		}
		if !ok {
			return map[string]any{"payload": hex.EncodeToString(b)}, nil
		}
	}
	switch c.Format {
	case "cayenne":
		return decodeCayenne(b)
	case "fields":
		return c.decodeFields(b)
	}
	return map[string]any{"payload": hex.EncodeToString(b)}, nil
}

func (c *Codec) decodeFields(b []byte) (map[string]any, error) {
	out := map[string]any{}
	for _, f := range c.Fields {
		le := strings.HasSuffix(f.Type, "le")
		t := strings.TrimSuffix(f.Type, "le")
		n := fieldSizes[t]
		if f.Offset+n > len(b) {
			continue // short payload (some devices send variants); skip what isn't there
		}
		d := b[f.Offset : f.Offset+n]
		if le {
			d = reversed(d)
		}
		var v float64
		switch t {
		case "bool":
			out[f.Stream] = d[0]>>f.Bit&1 == 1
			continue
		case "uint8", "uint16", "uint24", "uint32":
			v = float64(beUint(d))
		case "int8", "int16", "int24", "int32":
			shift := 64 - 8*n
			v = float64(int64(beUint(d)<<shift) >> shift)
		case "float32":
			v = float64(math.Float32frombits(binary.BigEndian.Uint32(d)))
			if math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
		}
		scale := f.Scale
		if scale == 0 {
			scale = 1
		}
		out[f.Stream] = roundTo(v*scale+f.Add, 6)
	}
	return out, nil
}

func beUint(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}

func roundTo(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// Cayenne LPP types: name, size, scale (0 means unsigned whole number,
// negative means signed).
var lpp = map[byte]struct {
	name   string
	size   int
	div    float64
	signed bool
	parts  []string
}{
	0: {"digital_in", 1, 1, false, nil}, 1: {"digital_out", 1, 1, false, nil},
	2: {"analog_in", 2, 100, true, nil}, 3: {"analog_out", 2, 100, true, nil},
	100: {"generic", 4, 1, false, nil}, 101: {"illuminance", 2, 1, false, nil},
	102: {"presence", 1, 1, false, nil}, 103: {"temperature", 2, 10, true, nil},
	104: {"humidity", 1, 2, false, nil}, 113: {"accelerometer", 6, 1000, true, []string{"x", "y", "z"}},
	115: {"barometer", 2, 10, false, nil}, 116: {"voltage", 2, 100, false, nil},
	117: {"current", 2, 1000, false, nil}, 118: {"frequency", 4, 1, false, nil},
	120: {"percentage", 1, 1, false, nil}, 121: {"altitude", 2, 1, true, nil},
	125: {"concentration", 2, 1, false, nil}, 128: {"power", 2, 1, false, nil},
	130: {"distance", 4, 1000, false, nil}, 131: {"energy", 4, 1000, false, nil},
	132: {"direction", 2, 1, false, nil}, 133: {"unixtime", 4, 1, false, nil},
	134: {"gyrometer", 6, 100, true, []string{"x", "y", "z"}}, 142: {"switch", 1, 1, false, nil},
}

func decodeCayenne(b []byte) (map[string]any, error) {
	out := map[string]any{}
	for len(b) > 0 {
		if len(b) < 2 {
			return out, errors.New("cayenne: trailing byte")
		}
		ch, typ := b[0], b[1]
		b = b[2:]
		if typ == 136 { // GPS: lat, lon (0.0001 deg) and altitude (0.01 m), 3 bytes each, signed
			if len(b) < 9 {
				return out, errors.New("cayenne: short GPS value")
			}
			s := func(d []byte) float64 { return float64(int32(uint32(d[0])<<24|uint32(d[1])<<16|uint32(d[2])<<8) >> 8) }
			out[fmt.Sprintf("gps_%d_lat", ch)] = roundTo(s(b[0:3])/10000, 4)
			out[fmt.Sprintf("gps_%d_lon", ch)] = roundTo(s(b[3:6])/10000, 4)
			out[fmt.Sprintf("gps_%d_alt", ch)] = roundTo(s(b[6:9])/100, 2)
			b = b[9:]
			continue
		}
		t, ok := lpp[typ]
		if !ok {
			return out, fmt.Errorf("cayenne: unknown type %d", typ)
		}
		if len(b) < t.size {
			return out, fmt.Errorf("cayenne: short %s value", t.name)
		}
		read := func(d []byte) float64 {
			if t.signed {
				shift := 64 - 8*len(d)
				return float64(int64(beUint(d)<<shift)>>shift) / t.div
			}
			return float64(beUint(d)) / t.div
		}
		if len(t.parts) > 0 {
			w := t.size / len(t.parts)
			for i, p := range t.parts {
				out[fmt.Sprintf("%s_%d_%s", t.name, ch, p)] = roundTo(read(b[i*w:i*w+w]), 4)
			}
		} else {
			out[fmt.Sprintf("%s_%d", t.name, ch)] = roundTo(read(b[:t.size]), 4)
		}
		b = b[t.size:]
	}
	return out, nil
}
