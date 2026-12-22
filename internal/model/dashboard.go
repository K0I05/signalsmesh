package model

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Widget types a dashboard can hold.
const (
	WidgetValue  = "value"  // latest value of one or more streams of one device
	WidgetChart  = "chart"  // history of streams, one device or a few matching labels
	WidgetTable  = "table"  // latest values of every device matching labels
	WidgetAlarms = "alarms" // open alarms of the dashboard's workspace
	WidgetText   = "text"   // a note
	// WidgetDiagram is a SCADA-style picture: an SVG whose elements show
	// live values, change colour, fill like a tank, spin, or send a command
	// when clicked.
	WidgetDiagram = "diagram"
	WidgetGauge   = "gauge"   // latest numbers of one device on a dial or bar
	WidgetStatus  = "status"  // a light and a word per device, by rules
	WidgetMap     = "map"     // devices at their coordinates, optionally with trails
	WidgetControl = "control" // buttons, switches and setpoints for one device
)

var widgetTypes = []string{WidgetValue, WidgetChart, WidgetTable, WidgetAlarms, WidgetText, WidgetDiagram,
	WidgetGauge, WidgetStatus, WidgetMap, WidgetControl}

// AttrPrefix marks an attribute where a tile lists streams: "attr:site"
// is the attribute "site".
const AttrPrefix = "attr:"

// calendarRanges are the named time ranges, next to rolling ones like 24h.
var calendarRanges = []string{"today", "yesterday", "this-week", "last-week", "this-month", "last-month", "this-year"}

var (
	varName    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	streamName = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)
	rangeRe    = regexp.MustCompile(`^[1-9][0-9]{0,3}(m|h|d)$`)
)

// DashboardVariable lets a viewer pick a device from those matching labels,
// so one dashboard serves every device of a kind instead of one copy each.
type DashboardVariable struct {
	Name   string            `json:"name"`
	Title  string            `json:"title,omitempty"`
	Labels map[string]string `json:"labels"`
}

// WidgetSource says which devices a widget reads: a fixed device, the
// device picked in a variable, or (for tables and charts) labels.
type WidgetSource struct {
	DeviceID string            `json:"deviceId,omitempty"`
	Variable string            `json:"variable,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
}

// Widget is one tile on the 12-column grid.
type Widget struct {
	ID      string         `json:"id"`
	Type    string         `json:"type"`
	Title   string         `json:"title,omitempty"`
	X       int            `json:"x"`
	Y       int            `json:"y"`
	W       int            `json:"w"`
	H       int            `json:"h"`
	Source  WidgetSource   `json:"source"`
	Streams []string       `json:"streams,omitempty"`
	Options map[string]any `json:"options,omitempty"`
}

// DashboardSpec is a dashboard's layout.
type DashboardSpec struct {
	Range     string              `json:"range,omitempty"`    // default time range, like 24h, 7d or this-week
	Timezone  string              `json:"timezone,omitempty"` // IANA name; empty shows each viewer their own
	Variables []DashboardVariable `json:"variables,omitempty"`
	Widgets   []Widget            `json:"widgets"`
}

// Dashboard is a resource of kind dashboard plus its layout.
type Dashboard struct {
	Resource
	Spec      DashboardSpec `json:"spec"`
	UpdatedAt time.Time     `json:"updatedAt"`
}

// Validate checks a layout and fills defaults.
func (s *DashboardSpec) Validate() error {
	if s.Range == "" {
		s.Range = "24h"
	}
	if !rangeRe.MatchString(s.Range) && !slices.Contains(calendarRanges, s.Range) {
		return fmt.Errorf("range looks like 30m, 24h or 7d, or is one of %v", calendarRanges)
	}
	if s.Timezone != "" {
		if _, err := LoadTimezone(s.Timezone); err != nil {
			return err
		}
	}
	if len(s.Variables) > 5 {
		return errors.New("at most 5 variables")
	}
	vars := map[string]bool{}
	for _, v := range s.Variables {
		if !varName.MatchString(v.Name) {
			return fmt.Errorf("variable name %q: use lowercase letters, digits and _", v.Name)
		}
		if vars[v.Name] {
			return fmt.Errorf("variable %q is defined twice", v.Name)
		}
		if len(v.Labels) == 0 {
			return fmt.Errorf("variable %q needs labels to pick devices from", v.Name)
		}
		vars[v.Name] = true
	}
	if s.Widgets == nil {
		s.Widgets = []Widget{}
	}
	if len(s.Widgets) > 100 {
		return errors.New("at most 100 widgets")
	}
	ids := map[string]bool{}
	for i := range s.Widgets {
		w := &s.Widgets[i]
		if w.ID == "" || len(w.ID) > 40 || ids[w.ID] {
			return fmt.Errorf("widget %d needs a unique id", i+1)
		}
		ids[w.ID] = true
		if !slices.Contains(widgetTypes, w.Type) {
			return fmt.Errorf("widget %s: type must be one of %v", w.ID, widgetTypes)
		}
		if len(w.Title) > 200 {
			return fmt.Errorf("widget %s: title is too long", w.ID)
		}
		if w.W < 1 || w.W > 12 || w.X < 0 || w.X+w.W > 12 || w.H < 1 || w.H > 20 || w.Y < 0 || w.Y > 1000 {
			return fmt.Errorf("widget %s: position must fit the 12-column grid (h 1 to 20)", w.ID)
		}
		if len(w.Streams) > 10 {
			return fmt.Errorf("widget %s: at most 10 streams", w.ID)
		}
		for _, st := range w.Streams {
			if !validReading(st) {
				return fmt.Errorf("widget %s: invalid stream %q", w.ID, st)
			}
			if w.Type == WidgetChart && strings.HasPrefix(st, AttrPrefix) {
				return fmt.Errorf("widget %s: attributes have no history to chart", w.ID)
			}
		}
		src := w.Source
		set := 0
		for _, ok := range []bool{src.DeviceID != "", src.Variable != "", len(src.Labels) > 0} {
			if ok {
				set++
			}
		}
		if src.Variable != "" && !vars[src.Variable] {
			return fmt.Errorf("widget %s: unknown variable %q", w.ID, src.Variable)
		}
		switch w.Type {
		case WidgetValue, WidgetChart, WidgetGauge, WidgetStatus:
			if set != 1 || ((w.Type == WidgetValue || w.Type == WidgetGauge) && len(src.Labels) > 0) {
				return fmt.Errorf("widget %s: pick a device or a variable", w.ID)
			}
			if len(w.Streams) == 0 {
				return fmt.Errorf("widget %s: pick at least one stream", w.ID)
			}
		case WidgetTable:
			if set != 1 || src.DeviceID != "" || src.Variable != "" {
				return fmt.Errorf("widget %s: a table lists devices by labels", w.ID)
			}
		case WidgetMap:
			if set != 1 {
				return fmt.Errorf("widget %s: pick a device, a variable or labels", w.ID)
			}
		case WidgetControl:
			if set != 1 || len(src.Labels) > 0 {
				return fmt.Errorf("widget %s: pick a device or a variable", w.ID)
			}
		case WidgetDiagram:
			if set != 1 || len(src.Labels) > 0 {
				return fmt.Errorf("widget %s: pick a device or a variable", w.ID)
			}
			if err := validateDiagram(w.Options); err != nil {
				return fmt.Errorf("widget %s: %w", w.ID, err)
			}
		case WidgetAlarms, WidgetText:
			if set != 0 {
				return fmt.Errorf("widget %s: this widget has no data source", w.ID)
			}
		}
		if err := validateOptions(w.Type, w.Options); err != nil {
			return fmt.Errorf("widget %s: %w", w.ID, err)
		}
		if t, ok := w.Options["text"].(string); ok && len(t) > 5000 {
			return fmt.Errorf("widget %s: text is too long", w.ID)
		}
	}
	return nil
}

// MaxDiagramSVG is the largest diagram picture, in bytes.
const MaxDiagramSVG = 512 << 10

var (
	elementID  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.:\-]{0,99}$`)
	unsafeSVG  = regexp.MustCompile(`(?i)<\s*(script|foreignobject|iframe|object|embed)|javascript:|\son[a-z]+\s*=`)
	bindingOps = []string{"text", "fill", "stroke", "visible", "level", "spin"}
)

// validateDiagram checks a diagram's picture and bindings. The browser
// also sanitizes the SVG before showing it; refusing obvious script here
// keeps it out of storage and exports.
func validateDiagram(opts map[string]any) error {
	svg, _ := opts["svg"].(string)
	if svg == "" {
		return errors.New("a diagram needs an SVG picture")
	}
	if len(svg) > MaxDiagramSVG {
		return fmt.Errorf("the SVG is larger than %d KB", MaxDiagramSVG>>10)
	}
	if unsafeSVG.MatchString(svg) {
		return errors.New("the SVG contains script or embedded content; remove it")
	}
	list := func(key string, max int) ([]map[string]any, error) {
		raw, ok := opts[key]
		if !ok || raw == nil {
			return nil, nil
		}
		xs, ok := raw.([]any)
		if !ok || len(xs) > max {
			return nil, fmt.Errorf("%s must be a list of at most %d entries", key, max)
		}
		out := make([]map[string]any, len(xs))
		for i, x := range xs {
			m, ok := x.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s %d must be an object", key, i+1)
			}
			if id, _ := m["element"].(string); !elementID.MatchString(id) {
				return nil, fmt.Errorf("%s %d: element must be an SVG element id", key, i+1)
			}
			out[i] = m
		}
		return out, nil
	}
	bindings, err := list("bindings", 200)
	if err != nil {
		return err
	}
	for i, b := range bindings {
		if st, _ := b["stream"].(string); !validReading(st) {
			return fmt.Errorf("binding %d: invalid stream", i+1)
		}
		if a, _ := b["action"].(string); !slices.Contains(bindingOps, a) {
			return fmt.Errorf("binding %d: action must be one of %v", i+1, bindingOps)
		}
		if r, ok := b["rules"].(string); ok && len(r) > 500 {
			return fmt.Errorf("binding %d: rules are too long", i+1)
		}
	}
	clicks, err := list("clicks", 50)
	if err != nil {
		return err
	}
	for i, c := range clicks {
		if name, _ := c["command"].(string); !ValidCommandName(name) {
			return fmt.Errorf("click %d: invalid command name", i+1)
		}
		if p, ok := c["params"]; ok && p != nil {
			if _, ok := p.(map[string]any); !ok {
				return fmt.Errorf("click %d: params must be an object", i+1)
			}
		}
	}
	return nil
}
