package model

import "testing"

func TestWidgetOptions(t *testing.T) {
	type opts = map[string]any
	dash := func(kind string, o opts, streams ...string) *DashboardSpec {
		return &DashboardSpec{Widgets: []Widget{{ID: "w", Type: kind, W: 4, H: 3, Streams: streams,
			Source: WidgetSource{DeviceID: "dev"}, Options: o}}}
	}
	control := func(c opts) opts { return opts{"controls": []any{c}} }
	loop := func(o opts) opts { return opts{"loop": o} }
	good := map[string]*DashboardSpec{
		"bars": dash(WidgetChart, opts{"style": "bar", "stack": true, "bucket": "24h", "compare": "week",
			"thresholds": []any{opts{"value": 0, "label": "Limit", "color": "#e12d39"}}}, "kwh"),
		"gauge":      dash(WidgetGauge, opts{"min": -10, "max": 40, "rules": `> 30 red "Hot"`}, "temp"),
		"wind dial":  dash(WidgetGauge, opts{"style": "wind", "unit": "m/s"}, "wind_speed", "wind_direction", "wind_gust"),
		"categories": dash(WidgetChart, opts{"style": "category", "stack": true, "rules": `>= 17 red "Gale"`}, "wind_speed"),
		"attribute":  dash(WidgetValue, nil, "attr:site"),
		"map":        dash(WidgetMap, opts{"lat": "attr:lat", "lon": "attr:lon", "trail": true, "overview": true}),
		"button":     dash(WidgetControl, control(opts{"kind": "button", "name": "reboot", "params": opts{"in": 5}})),
		"loop":       dash(WidgetLoop, loop(opts{"value": "level", "setpoint": "sp", "output": "valve", "auto": "auto", "change": []any{"setpoint", "mode", "output"}})),
		"watched":    dash(WidgetLoop, loop(opts{"value": "level", "setpoint": "sp", "min": -10, "max": 5})),
		"switch":     dash(WidgetControl, control(opts{"kind": "switch", "target": "attribute", "name": "fan"})),
	}
	for name, s := range good {
		if err := s.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]*DashboardSpec{
		"style":                  dash(WidgetChart, opts{"style": "pie"}, "kwh"),
		"bucket":                 dash(WidgetChart, opts{"bucket": "1 day"}, "kwh"),
		"threshold value":        dash(WidgetChart, opts{"thresholds": []any{opts{"label": "x"}}}, "kwh"),
		"threshold color":        dash(WidgetChart, opts{"thresholds": []any{opts{"value": 1, "color": "url(x)"}}}, "kwh"),
		"wrong option type":      dash(WidgetChart, opts{"min": "low"}, "kwh"),
		"min above max":          dash(WidgetGauge, opts{"min": 5, "max": 1}, "temp"),
		"charted attribute":      dash(WidgetChart, nil, "attr:site"),
		"attribute key":          dash(WidgetValue, nil, "attr:a b"),
		"gauge without data":     dash(WidgetGauge, nil),
		"wind without direction": dash(WidgetGauge, opts{"style": "wind"}, "wind_speed"),
		"half a position":        dash(WidgetMap, opts{"lat": "lat"}),
		"overview not yes or no": dash(WidgetMap, opts{"overview": "yes"}),
		"no loop":                dash(WidgetLoop, nil),
		"loop without setpoint":  dash(WidgetLoop, loop(opts{"value": "level"})),
		"loop range":             dash(WidgetLoop, loop(opts{"value": "level", "setpoint": "sp", "min": 200})),
		"output without mode":    dash(WidgetLoop, loop(opts{"value": "level", "setpoint": "sp", "output": "valve", "change": []any{"output"}})),
		"two modes":              dash(WidgetLoop, loop(opts{"value": "level", "setpoint": "sp", "auto": "a", "manual": "m"})),
		"loop on an attribute":   dash(WidgetLoop, loop(opts{"value": "attr:level", "setpoint": "sp"})),
		"name not a text":        dash(WidgetTable, opts{"names": opts{"a": 1}}),
		"names not by reading":   dash(WidgetValue, opts{"names": []any{"a"}}),
		"no controls":            dash(WidgetControl, nil),
		"command name":           dash(WidgetControl, control(opts{"kind": "button", "name": "a b"})),
		"params not object":      dash(WidgetControl, control(opts{"kind": "button", "name": "go", "params": []any{1}})),
		"button without value":   dash(WidgetControl, control(opts{"kind": "button", "target": "attribute", "name": "fan"})),
		"step":                   dash(WidgetControl, control(opts{"kind": "number", "name": "set", "step": 0})),
	}
	for name, s := range bad {
		if err := s.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for r, ok := range map[string]bool{"24h": true, "this-week": true, "last-month": true, "forever": false} {
		if err := (&DashboardSpec{Range: r}).Validate(); (err == nil) != ok {
			t.Errorf("range %s: %v", r, err)
		}
	}
	for tz, ok := range map[string]bool{"America/Halifax": true, "UTC": true, "Local": false, "Mars/Base": false} {
		if err := (&DashboardSpec{Timezone: tz}).Validate(); (err == nil) != ok {
			t.Errorf("time zone %s: %v", tz, err)
		}
	}
}
