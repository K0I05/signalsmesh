package expr

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 21, 23, 30, 0, 0, time.UTC) // a Monday

func env() map[string]any {
	return map[string]any{
		"t": 21.5, "door": true, "mode": "cool", "missing": nil, "ts": float64(t0.UnixMilli()),
		"w":      Series{{t0, 1.0}, {t0.Add(10 * time.Second), 2.0}, {t0.Add(20 * time.Second), 6.0}},
		"device": map[string]any{"name": "Pump 1", "labels": map[string]string{"site": "north"}},
	}
}

func TestEval(t *testing.T) {
	for src, want := range map[string]any{
		"1 + 2 * 3":                        7.0,
		"-2 ^ 2":                           -4.0,
		"2 ^ 3 ^ 2":                        512.0,
		"2 ^ -1":                           0.5,
		"(1 + 2) * 3 % 4":                  1.0,
		"t > 20 and not (mode == 'heat')":  true,
		"t > 20 && !door":                  false,
		"door == 1":                        true, // streams store booleans as 1 and 0
		"door ? 'open' : 'shut'":           "open",
		"t > 30 ? 2 : t > 20 ? 1 : 0":      1.0,
		"missing + 1":                      nil,
		"missing > 1":                      false,
		"missing < 1":                      false,
		"missing == null":                  true,
		"coalesce(missing, unknown, 4)":    4.0,
		"1 / 0":                            nil,
		"sqrt(-1)":                         nil,
		"round(t * 1.8 + 32, 1)":           70.7,
		"avg(w)":                           3.0,
		"max(w) - min(w)":                  5.0,
		"max(1, t, 3)":                     21.5,
		"median(w)":                        2.0,
		"slope(w)":                         0.25,
		"increase([5, 7, 1, 2])":           4.0,
		"w[0] + w[-1]":                     7.0,
		"w[9]":                             nil,
		"count(w)":                         3.0,
		"avg(missing)":                     nil,
		"device.name + ': ' + t":           "Pump 1: 21.5",
		"device.labels.site":               "north",
		"device.labels['none']":            nil,
		"contains(['a','cool'], mode)":     true,
		"startsWith(upper(mode), 'CO')":    true,
		"num('3.5') + num('x')":            nil,
		"hour(ts)":                         23.0,
		"hour(ts, 'America/Toronto')":      18.0,
		"weekday(ts)":                      1.0,
		"weekday(ts, 'Asia/Tokyo')":        2.0,
		"round(distance(0, 0, 0, 1)/1000)": 111.0,
	} {
		p, err := Parse(src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		got, err := p.Eval(env())
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if g, ok := got.(float64); ok {
			if w, ok := want.(float64); ok && math.Abs(g-w) < 1e-9 {
				continue
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", src, got, want)
		}
	}
}

func TestErrors(t *testing.T) {
	for _, src := range []string{"", "1 +", "foo(1)", "abs()", "abs(1,2)", "'open", "a b", "(1", "1..2", "a = 1", "{}",
		strings.Repeat("(", 500) + "1" + strings.Repeat(")", 500), strings.Repeat("-", 500) + "1", strings.Repeat("1+", 3000) + "1"} {
		if _, err := Parse(src); err == nil {
			t.Errorf("%.20q parsed", src)
		}
	}
	for _, src := range []string{"mode * 2", "mode > 3", "-mode", "t.x", "abs(mode)", "hour(ts, 'Nowhere')"} {
		p, err := Parse(src)
		if err != nil {
			t.Fatal(src, err)
		}
		if v, err := p.Eval(env()); err == nil {
			t.Errorf("%s = %v, want an error", src, v)
		}
	}
}

func TestWorkIsBounded(t *testing.T) {
	big := make(Series, 200_000)
	for i := range big {
		big[i] = Point{t0, 1.0}
	}
	p, err := Parse(strings.Repeat("sum(w)+", 20) + "0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Eval(map[string]any{"w": big}); err == nil {
		t.Fatal("no limit on work")
	}
}

func TestTemplates(t *testing.T) {
	got, err := Fill(map[string]any{"v": "{{t}}", "msg": "{{device.name}} at {{round(t)}}{{missing}}", "n": 3.0, "l": []any{"{{door}}", "{{w}}"}}, env())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"v": 21.5, "msg": "Pump 1 at 22", "n": 3.0, "l": []any{true, []any{1.0, 2.0, 6.0}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	if _, err := ParseTemplate("{{ t"); err == nil {
		t.Fatal("unclosed template parsed")
	}
	vars, err := CheckTemplates(map[string]any{"a": "{{t + x}}"})
	if err != nil || len(vars) != 2 {
		t.Fatal(vars, err)
	}
}

func TestSameTime(t *testing.T) {
	at := time.Date(2026, 7, 5, 14, 30, 0, 0, time.UTC)
	hour := func(h float64, v any) Point { return Point{at.Add(time.Duration(h * float64(time.Hour))), v} }
	env := map[string]any{"ts": float64(at.UnixMilli()), "none": nil, "w": Series{hour(-49.5, 9.0), hour(-49, 1.0), hour(-47.2, 2.0), hour(-46.5, 9.0), hour(-24, 3.0), hour(-1, 9.0), hour(0, 9.0)}}
	for src, want := range map[string]any{"sum(sameTime(w, ts))": 6.0, "count(sameTime(w, ts, 2))": 5.0, "max(sameTime(none, ts))": nil} {
		p, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := p.Eval(env); err != nil || got != want {
			t.Errorf("%s = %v %v, want %v", src, got, err, want)
		}
	}
}
