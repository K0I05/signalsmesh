package model

import (
	"strings"
	"testing"
)

func TestDiagramValidate(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg"><rect id="tank" width="10" height="10"/></svg>`
	spec := func(opts map[string]any) *DashboardSpec {
		return &DashboardSpec{Widgets: []Widget{{ID: "d", Type: WidgetDiagram, X: 0, Y: 0, W: 6, H: 4,
			Source: WidgetSource{DeviceID: "dev"}, Options: opts}}}
	}
	ok := map[string]any{"svg": svg,
		"bindings": []any{map[string]any{"element": "tank", "stream": "level", "action": "level", "rules": "< 10 red"}},
		"clicks":   []any{map[string]any{"element": "tank", "command": "refill", "params": map[string]any{"to": 90}}}}
	if err := spec(ok).Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []map[string]any{
		{},
		{"svg": `<svg><script>alert(1)</script></svg>`},
		{"svg": `<svg><rect onclick="x()"/></svg>`},
		{"svg": `<svg><a href="javascript:x()"><rect/></a></svg>`},
		{"svg": `<svg><foreignObject><div/></foreignObject></svg>`},
		{"svg": strings.Repeat("x", MaxDiagramSVG+1)},
		{"svg": svg, "bindings": []any{map[string]any{"element": "tank", "stream": "level", "action": "explode"}}},
		{"svg": svg, "bindings": []any{map[string]any{"element": "bad id!", "stream": "level", "action": "text"}}},
		{"svg": svg, "clicks": []any{map[string]any{"element": "tank", "command": "no spaces allowed"}}},
		{"svg": svg, "clicks": []any{map[string]any{"element": "tank", "command": "go", "params": []any{1}}}},
		{"svg": svg, "bindings": "nope"},
	}
	for i, o := range bad {
		if err := spec(o).Validate(); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	labelled := spec(ok)
	labelled.Widgets[0].Source = WidgetSource{Labels: map[string]string{"k": "v"}}
	if err := labelled.Validate(); err == nil {
		t.Error("diagram by labels accepted")
	}
}
