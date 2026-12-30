package model

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/images"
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
	WidgetMap     = "map"     // devices at their coordinates, optionally with trails, and assets as points or lines
	WidgetLoop    = "loop"    // one control loop: measured value, setpoint, output and mode
	WidgetControl = "control" // buttons, switches and setpoints for one device
	// WidgetApprovals lists what waits for a person's approval in the
	// dashboard's workspace. Public links do not show it.
	WidgetApprovals = "approvals"
	// WidgetIncidents lists the open incidents of the dashboard's workspace.
	// Visitors of a public link see none.
	WidgetIncidents = "incidents"
	WidgetCamera    = "camera" // newest picture of one camera or of several
)

var widgetTypes = []string{WidgetValue, WidgetChart, WidgetTable, WidgetAlarms, WidgetText, WidgetDiagram,
	WidgetGauge, WidgetStatus, WidgetMap, WidgetControl, WidgetLoop, WidgetCamera, WidgetApprovals, WidgetIncidents}

// AttrPrefix marks an attribute where a tile lists streams: "attr:site"
// is the attribute "site".
const AttrPrefix = "attr:"

// calendarRanges are the named time ranges, next to rolling ones like 24h.
var calendarRanges = []string{"today", "yesterday", "this-week", "last-week", "this-month", "last-month", "this-year"}

var (
	varName    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	streamName = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)
	labelKey   = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)
	pageID     = regexp.MustCompile(`^[A-Za-z0-9_\-]{1,40}$`)
	rangeRe    = regexp.MustCompile(`^[1-9][0-9]{0,3}(m|h|d)$`)
)

// DashboardVariable lets a viewer pick a device from those matching labels,
// so one dashboard serves every device of a kind instead of one copy each.
// With By it picks one value of that label (a building, say) instead, which
// the labels of tiles and later variables use by writing $name.
type DashboardVariable struct {
	Name   string            `json:"name"`
	Title  string            `json:"title,omitempty"`
	Labels map[string]string `json:"labels"`
	By     string            `json:"by,omitempty"`
}

// DashboardPage is one of a dashboard's pages. A hidden page is only
// reached by clicking through from another one.
type DashboardPage struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Hidden bool   `json:"hidden,omitempty"`
}

// PageLink opens a page when a tile is clicked. The device that was clicked
// goes along; Set picks label values by variable name.
type PageLink struct {
	Page string            `json:"page"`
	Set  map[string]string `json:"set,omitempty"`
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
	Page    string         `json:"page,omitempty"` // page ID; only when the dashboard has pages
	Title   string         `json:"title,omitempty"`
	X       int            `json:"x"`
	Y       int            `json:"y"`
	W       int            `json:"w"`
	H       int            `json:"h"`
	Source  WidgetSource   `json:"source"`
	Streams []string       `json:"streams,omitempty"`
	Options map[string]any `json:"options,omitempty"`
	Open    *PageLink      `json:"open,omitempty"`
}

// DashboardSpec is a dashboard's layout.
type DashboardSpec struct {
	Range    string `json:"range,omitempty"`    // default time range, like 24h, 7d or this-week
	Timezone string `json:"timezone,omitempty"` // IANA name; empty shows each viewer their own
	// StaleAfter is how old a reading may be before tiles show it as old.
	// A tile's own staleAfter wins; empty means never.
	StaleAfter string              `json:"staleAfter,omitempty"`
	Pages      []DashboardPage     `json:"pages,omitempty"` // none means a single page
	Variables  []DashboardVariable `json:"variables,omitempty"`
	Widgets    []Widget            `json:"widgets"`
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
	if s.StaleAfter != "" && !bucketRe.MatchString(s.StaleAfter) {
		return errors.New("staleAfter looks like 90s, 15m or 24h")
	}
	if len(s.Variables) > 5 {
		return errors.New("at most 5 variables")
	}
	vars := map[string]bool{} // name -> picks a label value
	for _, v := range s.Variables {
		if !varName.MatchString(v.Name) {
			return fmt.Errorf("variable name %q: use lowercase letters, digits and _", v.Name)
		}
		if _, dup := vars[v.Name]; dup {
			return fmt.Errorf("variable %q is defined twice", v.Name)
		}
		if len(v.Labels) == 0 {
			return fmt.Errorf("variable %q needs labels to pick devices from", v.Name)
		}
		if v.By != "" && !labelKey.MatchString(v.By) {
			return fmt.Errorf("variable %q: %q is not a label key", v.Name, v.By)
		}
		for _, ref := range LabelRefs(v.Labels, s.Variables) {
			if !vars[ref] {
				return fmt.Errorf("variable %q can only use $%s if that variable comes before it", v.Name, ref)
			}
		}
		vars[v.Name] = v.By != ""
	}
	pages, err := s.validatePages()
	if err != nil {
		return err
	}
	checkLink := func(l PageLink) error {
		if !pages[l.Page] {
			return fmt.Errorf("it opens the unknown page %q", l.Page)
		}
		for name, v := range l.Set {
			if !vars[name] {
				return fmt.Errorf("a click can only set variables that pick a label value, not %q", name)
			}
			if len(v) > 200 {
				return errors.New("a label value is too long")
			}
		}
		return nil
	}
	if s.Widgets == nil {
		s.Widgets = []Widget{}
	}
	if len(s.Widgets) > 300 {
		return errors.New("at most 300 widgets")
	}
	ids, onPage := map[string]bool{}, map[string]int{}
	for i := range s.Widgets {
		w := &s.Widgets[i]
		if w.ID == "" || len(w.ID) > 40 || ids[w.ID] {
			return fmt.Errorf("widget %d needs a unique id", i+1)
		}
		ids[w.ID] = true
		if !slices.Contains(widgetTypes, w.Type) {
			return fmt.Errorf("widget %s: type must be one of %v", w.ID, widgetTypes)
		}
		if len(s.Pages) > 0 && w.Page == "" {
			w.Page = s.Pages[0].ID
		}
		if w.Page != "" && !pages[w.Page] {
			return fmt.Errorf("widget %s: unknown page %q", w.ID, w.Page)
		}
		if onPage[w.Page]++; onPage[w.Page] > 100 {
			return errors.New("at most 100 widgets on a page")
		}
		if w.Open != nil {
			if err := checkLink(*w.Open); err != nil {
				return fmt.Errorf("widget %s: %w", w.ID, err)
			}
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
		if picksLabel, ok := vars[src.Variable]; src.Variable != "" && (!ok || picksLabel) {
			return fmt.Errorf("widget %s: %q is not a variable that picks a device", w.ID, src.Variable)
		}
		switch w.Type {
		case WidgetValue, WidgetChart, WidgetGauge, WidgetStatus:
			if set != 1 || ((w.Type == WidgetValue || w.Type == WidgetGauge) && len(src.Labels) > 0) {
				return fmt.Errorf("widget %s: pick a device or a variable", w.ID)
			}
			if len(w.Streams) == 0 {
				return fmt.Errorf("widget %s: pick at least one stream", w.ID)
			}
			if w.Type == WidgetGauge && w.Options["style"] == "wind" && (len(w.Streams) < 2 || len(w.Streams) > 3) {
				return fmt.Errorf("widget %s: a wind dial has the streams of the speed, the direction and, if there is one, the gust", w.ID)
			}
		case WidgetTable:
			if set != 1 || src.DeviceID != "" || src.Variable != "" {
				return fmt.Errorf("widget %s: a table lists devices by labels", w.ID)
			}
		case WidgetMap, WidgetCamera:
			if set != 1 {
				return fmt.Errorf("widget %s: pick a device, a variable or labels", w.ID)
			}
		case WidgetControl, WidgetLoop:
			if set != 1 || len(src.Labels) > 0 {
				return fmt.Errorf("widget %s: pick a device or a variable", w.ID)
			}
		case WidgetDiagram:
			if set != 1 || len(src.Labels) > 0 {
				return fmt.Errorf("widget %s: pick a device or a variable", w.ID)
			}
			if err := validateDiagram(w.Options, checkLink); err != nil {
				return fmt.Errorf("widget %s: %w", w.ID, err)
			}
		case WidgetAlarms, WidgetApprovals, WidgetIncidents, WidgetText:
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

// validatePages checks the pages and returns their IDs.
func (s *DashboardSpec) validatePages() (map[string]bool, error) {
	if len(s.Pages) > 20 {
		return nil, errors.New("at most 20 pages")
	}
	pages, shown := map[string]bool{}, false
	for i := range s.Pages {
		p := &s.Pages[i]
		p.Name = strings.TrimSpace(p.Name)
		if !pageID.MatchString(p.ID) || pages[p.ID] {
			return nil, fmt.Errorf("page %d needs a unique id of letters, digits, - and _", i+1)
		}
		if p.Name == "" || len(p.Name) > 100 {
			return nil, fmt.Errorf("page %q needs a name of at most 100 characters", p.ID)
		}
		pages[p.ID] = true
		shown = shown || !p.Hidden
	}
	if len(s.Pages) > 0 && !shown {
		return nil, errors.New("at least one page must not be hidden")
	}
	return pages, nil
}

// LabelRefs returns the label-picking variables that labels refer to, as in
// {"building": "$building"}. A value that names no such variable is taken
// as it is written.
func LabelRefs(labels map[string]string, vars []DashboardVariable) []string {
	var out []string
	for _, value := range labels {
		name, ok := strings.CutPrefix(value, "$")
		if ok && slices.ContainsFunc(vars, func(v DashboardVariable) bool { return v.By != "" && v.Name == name }) {
			out = append(out, name)
		}
	}
	return out
}

// positionStreams are the pairs a map looks for when none is set. The web
// app's MapWidget has the same list.
var positionStreams = []string{"latitude", "longitude", "lat", "lon", "lng",
	"attr:latitude", "attr:longitude", "attr:lat", "attr:lon", "attr:lng"}

// IsPosition reports whether an attribute says where something is. There, what
// people set counts before what a device reports.
func IsPosition(key string) bool { return slices.Contains(positionStreams, AttrPrefix+key) }

// PathAttribute holds the line an asset is drawn as on a map, such as a
// stretch of road: a list of [latitude, longitude] corners.
const PathAttribute = "path"

// AreaAttribute holds the corners of an area that an asset is drawn as on a
// map, such as a field, as a list of [latitude, longitude].
const AreaAttribute = "area"

// Readings returns the streams and attributes (as attr:<key>) the tile
// shows of its devices. all means every stream, but no attributes.
func (w Widget) Readings() (names []string, all bool) {
	switch w.Type {
	case WidgetValue, WidgetChart, WidgetGauge, WidgetStatus:
		return w.Streams, false
	case WidgetLoop:
		l, _ := w.Options["loop"].(map[string]any)
		for _, k := range []string{"value", "setpoint", "output", "auto", "manual"} {
			if st, _ := l[k].(string); st != "" {
				names = append(names, st)
			}
		}
		return names, false
	case WidgetCamera:
		return []string{images.Stream}, false
	case WidgetTable:
		return w.Streams, len(w.Streams) == 0
	case WidgetMap:
		names = slices.Clone(w.Streams)
		if on, _ := w.Options["assets"].(bool); on {
			names = append(names, AttrPrefix+PathAttribute, AttrPrefix+AreaAttribute)
		}
		lat, _ := w.Options["lat"].(string)
		lon, _ := w.Options["lon"].(string)
		if lat != "" && lon != "" {
			return append(names, lat, lon), false
		}
		return append(names, positionStreams...), false
	case WidgetDiagram:
		bindings, _ := w.Options["bindings"].([]any)
		for _, b := range bindings {
			if m, ok := b.(map[string]any); ok {
				if st, _ := m["stream"].(string); st != "" {
					names = append(names, st)
				}
			}
		}
	}
	return names, false
}

// MaxDiagramSVG is the largest diagram picture, in bytes.
const MaxDiagramSVG = 512 << 10

var (
	elementID  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.:\-]{0,99}$`)
	unsafeSVG  = regexp.MustCompile(`(?i)<\s*(script|foreignobject|iframe|object|embed)|javascript:|\son[a-z]+\s*=`)
	bindingOps = []string{"text", "fill", "stroke", "visible", "level", "spin", "flow"}
)

// validateDiagram checks a diagram's picture and bindings. The browser
// also sanitizes the SVG before showing it; refusing obvious script here
// keeps it out of storage and exports.
func validateDiagram(opts map[string]any, checkLink func(PageLink) error) error {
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
		if page, _ := c["page"].(string); page != "" { // opens a page instead
			l := PageLink{Page: page}
			if set, ok := c["set"].(map[string]any); ok {
				l.Set = map[string]string{}
				for k, v := range set {
					s, ok := v.(string)
					if !ok {
						return fmt.Errorf("click %d: label values are text", i+1)
					}
					l.Set[k] = s
				}
			} else if c["set"] != nil {
				return fmt.Errorf("click %d: set must be an object", i+1)
			}
			if err := checkLink(l); err != nil {
				return fmt.Errorf("click %d: %w", i+1, err)
			}
			continue
		}
		if name, _ := c["command"].(string); !ValidCommandName(name) {
			return fmt.Errorf("click %d: invalid command name", i+1)
		}
		if v, set := c["ttl"]; set && v != nil {
			ttl, ok := v.(string)
			if !ok || validTTL(ttl) != nil {
				return fmt.Errorf("click %d: ttl is a duration from 10s to 168h", i+1)
			}
		}
		if p, ok := c["params"]; ok && p != nil {
			if _, ok := p.(map[string]any); !ok {
				return fmt.Errorf("click %d: params must be an object", i+1)
			}
		}
	}
	return nil
}
