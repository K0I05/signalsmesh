package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// LoadTimezone resolves an IANA time zone name such as America/Halifax.
func LoadTimezone(name string) (*time.Location, error) {
	if name == "" || strings.EqualFold(name, "local") {
		return nil, errors.New("time zone is a name like America/Halifax or UTC")
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("unknown time zone %q", name)
	}
	return loc, nil
}

// validReading reports whether s names a stream or, as attr:<key>, an
// attribute.
func validReading(s string) bool {
	if key, ok := strings.CutPrefix(s, AttrPrefix); ok {
		return ValidAttributeKey(key)
	}
	return streamName.MatchString(s)
}

// ChartThreshold is a reference line across a chart.
type ChartThreshold struct {
	Value *float64 `json:"value"`
	Label string   `json:"label"`
	Color string   `json:"color"`
}

// Control is one button, switch or number field of a control tile. It sends
// a command, or sets a shared attribute when Target is "attribute".
type Control struct {
	Label   string          `json:"label"`
	Kind    string          `json:"kind"`   // button, switch or number
	Target  string          `json:"target"` // command (default) or attribute
	Name    string          `json:"name"`   // command name or attribute key
	Params  json.RawMessage `json:"params"` // button: command params or the attribute's value; otherwise extra command params
	Param   string          `json:"param"`  // the command param that carries a switch's or number's value (default "value")
	Reading string          `json:"stream"` // where the present state is read
	Min     *float64        `json:"min"`
	Max     *float64        `json:"max"`
	Step    *float64        `json:"step"`
	Unit    string          `json:"unit"`
	Confirm bool            `json:"confirm"`
	Reason  bool            `json:"reason"` // ask why, for the operator log
	TTL     string          `json:"ttl"`    // how long the device has to collect the command, 1h unless given
}

type widgetOptions struct {
	Style      string           `json:"style"`
	Bucket     string           `json:"bucket"`
	Compare    string           `json:"compare"`
	Right      []string         `json:"right"`
	Thresholds []ChartThreshold `json:"thresholds"`
	Min        *float64         `json:"min"`
	Max        *float64         `json:"max"`
	Rules      string           `json:"rules"`
	Lat        string           `json:"lat"`
	Lon        string           `json:"lon"`
	Controls   []Control        `json:"controls"`
	GroupBy    string           `json:"groupBy"` // table: one row per value of this label
	Fn         string           `json:"fn"`
	Assets     bool             `json:"assets"`    // map: also show assets with the labels
	Incidents  bool             `json:"incidents"` // map: also show open incidents
	Radar      bool             `json:"radar"`     // map: the weather radar on top
	Overview   bool             `json:"overview"`  // map: also on the Overview page of the workspace
	Live       bool             `json:"live"`      // camera: live video rather than the newest picture
}

var (
	bucketRe = regexp.MustCompile(`^[1-9][0-9]{0,4}(s|m|h)$`)
	colorRe  = regexp.MustCompile(`^(#[0-9A-Fa-f]{3,8}|[A-Za-z]{1,30})$`)
)

// validateOptions checks the options of the tile types that have
// structured ones. Unknown options are kept as they are.
func validateOptions(kind string, opts map[string]any) error {
	if v, set := opts["staleAfter"]; set && v != nil {
		if age, ok := v.(string); !ok || (age != "" && !bucketRe.MatchString(age)) {
			return errors.New("staleAfter looks like 90s, 15m or 24h")
		}
	}
	switch kind {
	case WidgetChart, WidgetGauge, WidgetStatus, WidgetMap, WidgetControl, WidgetTable, WidgetCamera:
	default:
		return nil
	}
	raw, err := json.Marshal(opts)
	if err != nil {
		return err
	}
	var o widgetOptions
	if err := json.Unmarshal(raw, &o); err != nil {
		return fmt.Errorf("options: %w", err)
	}
	if o.Min != nil && o.Max != nil && *o.Min >= *o.Max {
		return errors.New("min must be below max")
	}
	if len(o.Rules) > 1000 {
		return errors.New("rules are too long")
	}
	switch kind {
	case WidgetChart:
		if !slices.Contains([]string{"", "line", "area", "bar"}, o.Style) {
			return errors.New("chart style is line, area or bar")
		}
		if o.Bucket != "" && !bucketRe.MatchString(o.Bucket) {
			return errors.New("bucket looks like 30s, 15m or 24h")
		}
		if !slices.Contains([]string{"", "previous", "day", "week", "month", "year"}, o.Compare) {
			return errors.New("compare is previous, day, week, month or year")
		}
		if len(o.Thresholds) > 10 {
			return errors.New("at most 10 thresholds")
		}
		for i, t := range o.Thresholds {
			if t.Value == nil {
				return fmt.Errorf("threshold %d needs a value", i+1)
			}
			if len(t.Label) > 100 || (t.Color != "" && !colorRe.MatchString(t.Color)) {
				return fmt.Errorf("threshold %d: label is at most 100 characters and color looks like #e12d39 or red", i+1)
			}
		}
	case WidgetTable:
		if o.GroupBy != "" && !labelKey.MatchString(o.GroupBy) {
			return fmt.Errorf("%q is not a label key", o.GroupBy)
		}
		if o.GroupBy != "" && !slices.Contains([]string{"", "avg", "min", "max", "sum"}, o.Fn) {
			return errors.New("a grouped table shows avg, min, max or sum")
		}
	case WidgetGauge:
		if !slices.Contains([]string{"", "dial", "bar"}, o.Style) {
			return errors.New("gauge style is dial or bar")
		}
	case WidgetMap:
		for _, s := range []string{o.Lat, o.Lon} {
			if s != "" && !validReading(s) {
				return fmt.Errorf("invalid stream %q", s)
			}
		}
		if (o.Lat == "") != (o.Lon == "") {
			return errors.New("give both the latitude and the longitude stream, or neither")
		}
	case WidgetControl:
		if len(o.Controls) == 0 || len(o.Controls) > 12 {
			return errors.New("a control tile has 1 to 12 controls")
		}
		for i, c := range o.Controls {
			if err := c.validate(); err != nil {
				return fmt.Errorf("control %d: %w", i+1, err)
			}
		}
	}
	return nil
}

func (c Control) validate() error {
	if !slices.Contains([]string{"button", "switch", "number"}, c.Kind) {
		return errors.New("kind is button, switch or number")
	}
	if len(c.Label) > 100 || len(c.Unit) > 20 || len(c.Param) > 64 || len(c.Params) > 4096 {
		return errors.New("a label, unit or params value is too long")
	}
	if c.Reading != "" && !validReading(c.Reading) {
		return fmt.Errorf("invalid stream %q", c.Reading)
	}
	if c.Min != nil && c.Max != nil && *c.Min >= *c.Max {
		return errors.New("min must be below max")
	}
	if c.Step != nil && *c.Step <= 0 {
		return errors.New("step must be above zero")
	}
	if err := validTTL(c.TTL); err != nil {
		return err
	}
	hasParams := len(c.Params) > 0 && string(c.Params) != "null"
	switch c.Target {
	case "", "command":
		if !ValidCommandName(c.Name) {
			return errors.New("invalid command name")
		}
		var obj map[string]any
		if hasParams && json.Unmarshal(c.Params, &obj) != nil {
			return errors.New("params must be an object")
		}
	case "attribute":
		if !ValidAttributeKey(c.Name) {
			return errors.New("invalid attribute key")
		}
		if c.Kind == "button" && !hasParams {
			return errors.New("give the value the button sets")
		}
	default:
		return errors.New("target is command or attribute")
	}
	return nil
}

// validTTL checks how long a tile's command may wait for the device.
func validTTL(s string) error {
	if s == "" {
		return nil
	}
	if d, err := time.ParseDuration(s); err != nil || d < 10*time.Second || d > 7*24*time.Hour {
		return errors.New("ttl is a duration from 10s to 168h")
	}
	return nil
}
