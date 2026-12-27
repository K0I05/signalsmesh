package model

import (
	"strings"
	"testing"
	"time"
)

func TestInterlock(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	fresh, old := now.Add(-time.Minute), now.Add(-time.Hour)
	level := Interlock{Allow: "level > 20 && valve == 1", When: "params.value == true", Message: "The tank is too low"}
	on, off := map[string]any{"value": true}, map[string]any{"value": false}
	for name, c := range map[string]struct {
		lock   Interlock
		params any
		have   map[string]Reading
		want   string // part of the answer; "" allows
	}{
		"holds":           {level, on, map[string]Reading{"level": {30.0, fresh}, "valve": {1.0, fresh}}, ""},
		"does not hold":   {level, on, map[string]Reading{"level": {10.0, fresh}, "valve": {1.0, fresh}}, "The tank is too low"},
		"other params":    {level, off, map[string]Reading{}, ""},
		"never read":      {level, on, map[string]Reading{"level": {30.0, fresh}}, "valve is not known"},
		"old":             {level, on, map[string]Reading{"level": {30.0, old}, "valve": {1.0, fresh}}, "older than 5m"},
		"old is fine":     {Interlock{Allow: "level > 20", MaxAge: "2h"}, nil, map[string]Reading{"level": {30.0, old}}, ""},
		"no message":      {Interlock{Allow: "level > 20"}, nil, map[string]Reading{"level": {1.0, fresh}}, "it needs level > 20"},
		"attribute":       {Interlock{Allow: `m == "auto"`, Inputs: map[string]string{"m": "attr:mode"}}, nil, map[string]Reading{"attr:mode": {"auto", old}}, ""},
		"when is unknown": {Interlock{Allow: "level > 20", When: "remote == 1"}, nil, map[string]Reading{"level": {1.0, fresh}}, "it needs"},
		"a word":          {Interlock{Allow: "level > 20"}, nil, map[string]Reading{"level": {"high", fresh}}, "it needs"},
	} {
		if err := c.lock.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		got := c.lock.Refuses(c.params, c.have, now)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
	for name, l := range map[string]Interlock{
		"empty":        {},
		"bad allow":    {Allow: "level >"},
		"bad when":     {Allow: "level > 1", When: "("},
		"bad age":      {Allow: "level > 1", MaxAge: "1s"},
		"unused input": {Allow: "level > 1", Inputs: map[string]string{"flow": "f"}},
		"params input": {Allow: "params.x > 1", Inputs: map[string]string{"params": "f"}},
		"bad input":    {Allow: "f > 1", Inputs: map[string]string{"f": "a b"}},
	} {
		if l.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
