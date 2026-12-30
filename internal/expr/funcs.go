package expr

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Point is one value of a Series.
type Point struct {
	TS    time.Time
	Value any
}

// Series is a stream's recent values, oldest first.
type Series []Point

type function struct {
	min, max int // argument count; max -1 is unlimited
	run      func([]any) (any, error)
}

func (f function) arity() string {
	switch {
	case f.max < 0:
		return fmt.Sprintf("at least %d argument(s)", f.min)
	case f.min == f.max:
		return fmt.Sprintf("%d argument(s)", f.min)
	}
	return fmt.Sprintf("%d to %d arguments", f.min, f.max)
}

var functions map[string]function

// Functions returns the names of every function, sorted.
func Functions() []string {
	out := make([]string, 0, len(functions))
	for n := range functions {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func init() {
	functions = map[string]function{
		"abs": math1(math.Abs), "ceil": math1(math.Ceil), "floor": math1(math.Floor), "sqrt": math1(math.Sqrt),
		"exp": math1(math.Exp), "ln": math1(math.Log), "log10": math1(math.Log10),
		"sin": math1(math.Sin), "cos": math1(math.Cos), "tan": math1(math.Tan),
		"asin": math1(math.Asin), "acos": math1(math.Acos), "atan": math1(math.Atan),
		"radians": math1(func(d float64) float64 { return d * math.Pi / 180 }),
		"degrees": math1(func(r float64) float64 { return r * 180 / math.Pi }),
		"atan2":   mathN(2, func(a []float64) float64 { return math.Atan2(a[0], a[1]) }),
		"pow":     mathN(2, func(a []float64) float64 { return math.Pow(a[0], a[1]) }),
		"clamp":   mathN(3, func(a []float64) float64 { return math.Max(a[1], math.Min(a[2], a[0])) }),
		// Metres between two points given in degrees.
		"distance": mathN(4, func(a []float64) float64 { return Distance(a[0], a[1], a[2], a[3]) }),
		"round": {1, 2, func(a []any) (any, error) {
			f, ok := num(a[0])
			if !ok {
				return nil, notNumber(a[0])
			}
			p := 1.0
			if len(a) == 2 {
				d, ok := num(a[1])
				if !ok || d < 0 || d > 12 {
					return nil, errors.New("decimals must be 0 to 12")
				}
				p = math.Pow(10, math.Floor(d))
			}
			return math.Round(f*p) / p, nil
		}},

		"min":    stat(func(v []float64) float64 { return pick(v, func(a, b float64) bool { return a < b }) }),
		"max":    stat(func(v []float64) float64 { return pick(v, func(a, b float64) bool { return a > b }) }),
		"sum":    stat(sum),
		"avg":    stat(func(v []float64) float64 { return sum(v) / float64(len(v)) }),
		"median": stat(median),
		"stddev": stat(func(v []float64) float64 {
			mean, sq := sum(v)/float64(len(v)), 0.0
			for _, x := range v {
				sq += (x - mean) * (x - mean)
			}
			return math.Sqrt(sq / float64(len(v)))
		}),
		"count": {1, -1, func(a []any) (any, error) {
			n := 0
			for _, v := range spread(a) {
				if v != nil {
					n++
				}
			}
			return float64(n), nil
		}},
		"first": {1, 1, func(a []any) (any, error) { return at(a[0], 0.0) }},
		"last":  {1, 1, func(a []any) (any, error) { return at(a[0], -1.0) }},
		// Increase of a counter over the window; a drop is a reset to zero.
		"increase": {1, 1, func(a []any) (any, error) {
			v := numbers(a)
			if len(v) < 2 {
				return nil, nil
			}
			total := 0.0
			for i := 1; i < len(v); i++ {
				if d := v[i] - v[i-1]; d >= 0 {
					total += d
				} else {
					total += v[i]
				}
			}
			return total, nil
		}},
		// The values from earlier days that were measured within some hours of
		// the same time of day: what is usual at this hour.
		"sameTime": {2, 3, func(a []any) (any, error) {
			s, ok := a[0].(Series)
			if !ok {
				if a[0] == nil {
					return nil, nil
				}
				return nil, errors.New("needs the recent values of a stream")
			}
			ms, ok := num(a[1])
			if !ok {
				return nil, notNumber(a[1])
			}
			within := 1.0
			if len(a) == 3 {
				if within, ok = num(a[2]); !ok || within < 0 || within > 12 {
					return nil, errors.New("the hours must be 0 to 12")
				}
			}
			out := Series{}
			for _, p := range s {
				h := (ms/1000 - float64(p.TS.UnixMilli())/1000) / 3600
				if n := math.Round(h / 24); n >= 1 && math.Abs(h-24*n) <= within+1e-9 {
					out = append(out, p)
				}
			}
			return out, nil
		}},
		// Change per second between the first and last value.
		"slope": {1, 1, func(a []any) (any, error) {
			s, ok := a[0].(Series)
			if !ok || len(s) < 2 {
				return nil, nil
			}
			x, ok1 := num(s[0].Value)
			y, ok2 := num(s[len(s)-1].Value)
			secs := s[len(s)-1].TS.Sub(s[0].TS).Seconds()
			if !ok1 || !ok2 || secs <= 0 {
				return nil, nil
			}
			return (y - x) / secs, nil
		}},

		"coalesce": {1, -1, func(a []any) (any, error) {
			for _, v := range a {
				if v != nil {
					return v, nil
				}
			}
			return nil, nil
		}},
		"num": {1, 1, func(a []any) (any, error) {
			if s, ok := a[0].(string); ok {
				f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
				if err != nil {
					return nil, nil
				}
				return f, nil
			}
			if f, ok := num(a[0]); ok {
				return f, nil
			}
			return nil, nil
		}},
		"text": {1, 1, func(a []any) (any, error) {
			s := Text(a[0])
			if len(s) > maxString {
				return nil, errors.New("the text is too long")
			}
			return s, nil
		}},
		"len": {1, 1, func(a []any) (any, error) {
			switch x := a[0].(type) {
			case string:
				return float64(len([]rune(x))), nil
			case Series:
				return float64(len(x)), nil
			case []any:
				return float64(len(x)), nil
			}
			return nil, nil
		}},
		"lower":      text1(strings.ToLower),
		"upper":      text1(strings.ToUpper),
		"trim":       text1(strings.TrimSpace),
		"startsWith": text2(strings.HasPrefix),
		"endsWith":   text2(strings.HasSuffix),
		"contains": {2, 2, func(a []any) (any, error) {
			if s, ok := a[0].(string); ok {
				return strings.Contains(s, Text(a[1])), nil
			}
			for _, v := range spread(a[:1]) {
				if equal(v, a[1]) {
					return true, nil
				}
			}
			return false, nil
		}},

		"hour":    clock(func(t time.Time) float64 { return float64(t.Hour()) }),
		"minute":  clock(func(t time.Time) float64 { return float64(t.Minute()) }),
		"weekday": clock(func(t time.Time) float64 { return float64((int(t.Weekday())+6)%7 + 1) }), // Monday is 1
		"day":     clock(func(t time.Time) float64 { return float64(t.Day()) }),
		"month":   clock(func(t time.Time) float64 { return float64(t.Month()) }),
	}
	maps.Copy(functions, environ())
}

func notNumber(v any) error {
	if v == nil {
		return nil // null in, null out
	}
	return fmt.Errorf("needs a number, not %s", kind(v))
}

func math1(f func(float64) float64) function {
	return mathN(1, func(a []float64) float64 { return f(a[0]) })
}

func mathN(n int, f func([]float64) float64) function {
	return function{n, n, func(a []any) (any, error) {
		v := make([]float64, n)
		for i := range a {
			x, ok := num(a[i])
			if !ok {
				return nil, notNumber(a[i])
			}
			v[i] = x
		}
		return f(v), nil
	}}
}

// spread flattens lists given as arguments: max(a, b) and max(window) both work.
func spread(args []any) []any {
	var out []any
	for _, a := range args {
		switch x := a.(type) {
		case Series:
			for _, p := range x {
				out = append(out, p.Value)
			}
		case []any:
			out = append(out, x...)
		default:
			out = append(out, a)
		}
	}
	return out
}

func numbers(args []any) []float64 {
	var out []float64
	for _, v := range spread(args) {
		if f, ok := num(v); ok {
			out = append(out, f)
		}
	}
	return out
}

func stat(f func([]float64) float64) function {
	return function{1, -1, func(a []any) (any, error) {
		v := numbers(a)
		if len(v) == 0 {
			return nil, nil
		}
		return f(v), nil
	}}
}

func sum(v []float64) float64 {
	t := 0.0
	for _, x := range v {
		t += x
	}
	return t
}

func pick(v []float64, better func(a, b float64) bool) float64 {
	best := v[0]
	for _, x := range v[1:] {
		if better(x, best) {
			best = x
		}
	}
	return best
}

func median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	if n := len(s); n%2 == 0 {
		return (s[n/2-1] + s[n/2]) / 2
	}
	return s[len(s)/2]
}

func text1(f func(string) string) function {
	return function{1, 1, func(a []any) (any, error) {
		if a[0] == nil {
			return nil, nil
		}
		return f(Text(a[0])), nil
	}}
}

func text2(f func(a, b string) bool) function {
	return function{2, 2, func(a []any) (any, error) {
		if a[0] == nil {
			return false, nil
		}
		return f(Text(a[0]), Text(a[1])), nil
	}}
}

// clock makes a function of a time in Unix milliseconds and an optional
// time zone name, such as hour(ts, "America/Toronto").
func clock(f func(time.Time) float64) function {
	return function{1, 2, func(a []any) (any, error) {
		ms, ok := num(a[0])
		if !ok {
			return nil, notNumber(a[0])
		}
		loc := time.UTC
		if len(a) == 2 {
			var err error
			if loc, err = time.LoadLocation(Text(a[1])); err != nil {
				return nil, fmt.Errorf("unknown time zone %q", Text(a[1]))
			}
		}
		return f(time.UnixMilli(int64(ms)).In(loc)), nil
	}}
}

// Text formats a value the way it appears inside other text.
func Text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case Series:
		return Text(spread([]any{x}))
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// Distance is the great-circle distance in metres.
func Distance(lat1, lon1, lat2, lon2 float64) float64 {
	const radius, rad = 6371008.8, math.Pi / 180
	dLat, dLon := (lat2-lat1)*rad/2, (lon2-lon1)*rad/2
	h := math.Pow(math.Sin(dLat), 2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Pow(math.Sin(dLon), 2)
	return 2 * radius * math.Asin(math.Min(1, math.Sqrt(h)))
}

// Call applies a list function such as "avg" to values, for use outside an
// expression. It returns nil when there is no result.
func Call(name string, vals []any) any {
	fn, ok := functions[name]
	if !ok || len(vals) == 0 {
		return nil
	}
	v, err := fn.run([]any{vals})
	if err != nil {
		return nil
	}
	return clean(v)
}
