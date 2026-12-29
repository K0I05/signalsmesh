package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/expr"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/quality"
	"github.com/K0I05/signalsmesh/internal/store"
)

// Calculation kinds.
const (
	CalcExpression = "expression" // values from expressions, per device or asset
	CalcRollup     = "rollup"     // latest values of many devices combined into one
	CalcGeofence   = "geofence"   // inside or outside named zones
	CalcLevels     = "levels"     // how severe a value is, with a delay before it changes
	// CalcQuality marks readings good, suspect or bad. It does not follow new
	// values like the others: the store checks them before anyone sees them.
	CalcQuality = store.QualityKind
)

// Limits on one calculation or automation.
const (
	maxInputs       = 20
	maxOutputs      = 20
	maxWindowPoints = 1000
	maxInputWindow  = 366 * 24 * time.Hour
)

var varName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// reserved variables are filled in by the engine.
var reserved = []string{"ts", "device", "event", "true", "false", "null", "and", "or", "not"}

// Selector picks what a calculation or automation runs on: one device or
// asset, or all of a kind with matching labels, in the workspace and its
// child workspaces.
type Selector struct {
	ResourceID string            `json:"resourceId,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	Kind       string            `json:"kind,omitempty"` // device (default), asset or system
}

func checkKind(k *string, def string) error {
	if *k == "" {
		*k = def
	}
	if *k != string(model.KindDevice) && *k != string(model.KindAsset) {
		return errors.New(`kind must be "device" or "asset"`)
	}
	return nil
}

func (s *Selector) validate() error {
	if (s.ResourceID == "") == (len(s.Labels) == 0) {
		return errors.New("source needs either resourceId or labels")
	}
	if s.Kind == string(model.KindSystem) {
		return nil // the readings of its warning
	}
	return checkKind(&s.Kind, string(model.KindDevice))
}

func (s Selector) matches(r model.Resource) bool {
	if s.ResourceID != "" {
		return r.ID == s.ResourceID
	}
	return string(r.Kind) == s.Kind && labelsMatch(r.Labels, s.Labels)
}

// Target points at other devices or assets: one by ID, or those of a kind
// whose value of a label equals the source's. With label "site", a device
// labelled site=north reaches the assets labelled site=north.
type Target struct {
	ResourceID string `json:"resourceId,omitempty"`
	// ResourceIDs are the devices that a response of a system's warning goes
	// to. The engine keeps them up to date.
	ResourceIDs []string          `json:"resourceIds,omitempty"`
	Label       string            `json:"label,omitempty"`
	Kind        string            `json:"kind,omitempty"`   // asset (default) or device
	Labels      map[string]string `json:"labels,omitempty"` // must match too
}

func (t *Target) validate() error {
	if t == nil {
		return nil
	}
	if len(t.ResourceIDs) > 0 {
		if t.ResourceID != "" || t.Label != "" {
			return errors.New("give resourceIds alone")
		}
		return checkKind(&t.Kind, string(model.KindDevice))
	}
	if (t.ResourceID == "") == (t.Label == "") {
		return errors.New("a target needs either resourceId or label")
	}
	return checkKind(&t.Kind, string(model.KindAsset))
}

// Input is a value an expression can use: the stream's or attribute's value
// when the new data was measured, or the stream's recent values.
type Input struct {
	Stream    string   `json:"stream,omitempty"`
	Attribute string   `json:"attribute,omitempty"`
	Scope     string   `json:"scope,omitempty"`  // of an attribute, default server
	From      *Target  `json:"from,omitempty"`   // read another device or asset; the first by name when several match
	Window    Duration `json:"window,omitempty"` // a list of the stream's values this far back
	Max       int      `json:"max,omitempty"`    // most values in the list, default and limit 1000
	MaxAge    Duration `json:"maxAge,omitempty"` // older values count as missing
	Default   any      `json:"default,omitempty"`
}

func checkScopeName(scope *string) error {
	if *scope == "" {
		*scope = store.ScopeServer
	}
	if !slices.Contains([]string{store.ScopeServer, store.ScopeShared, store.ScopeClient}, *scope) {
		return errors.New("scope must be server, shared or client")
	}
	return nil
}

func (in *Input) validate() error {
	if (in.Stream == "") == (in.Attribute == "") {
		return errors.New("needs either stream or attribute")
	}
	if !streamName.MatchString(in.Stream + in.Attribute) {
		return errors.New("stream and attribute names use letters, digits, _ . - (max 64)")
	}
	if in.Attribute != "" {
		if in.Window != 0 || in.MaxAge != 0 {
			return errors.New("window and maxAge are for streams")
		}
		if err := checkScopeName(&in.Scope); err != nil {
			return err
		}
	}
	if in.Window.D() < 0 || in.Window.D() > maxInputWindow || in.MaxAge.D() < 0 {
		return errors.New("window must be at most 8784h (366 days)")
	}
	if in.Max < 0 || in.Max > maxWindowPoints {
		return fmt.Errorf("max must be at most %d", maxWindowPoints)
	}
	switch in.Default.(type) {
	case nil, float64, bool, string:
	default:
		return errors.New("default must be a number, text or true/false")
	}
	return in.From.validate()
}

// Output is one result.
type Output struct {
	Stream    string `json:"stream,omitempty"`
	Attribute string `json:"attribute,omitempty"`
	Scope     string `json:"scope,omitempty"` // of an attribute: server (default) or shared
	Expr      string `json:"expr"`
	// Fn combines the members' values in a rollup: avg, min, max, sum,
	// count, distinct, median or stddev.
	Fn string `json:"fn,omitempty"`
}

func (o Output) name() string { return o.Stream + o.Attribute }

func (o *Output) validate() error {
	if (o.Stream == "") == (o.Attribute == "") {
		return errors.New("needs either stream or attribute")
	}
	if !streamName.MatchString(o.name()) {
		return errors.New("stream and attribute names use letters, digits, _ . - (max 64)")
	}
	if o.Attribute != "" {
		if err := checkScopeName(&o.Scope); err != nil {
			return err
		}
		if o.Scope == store.ScopeClient {
			return errors.New("client attributes are reported by the device; write server or shared ones")
		}
	}
	return nil
}

// Position names the streams that hold a device's location.
type Position struct {
	Lat string `json:"lat"`
	Lon string `json:"lon"`
}

// Zone is a named area made of one or more shapes. The shapes are given
// here, or read from an attribute so that each site can hold its own.
type Zone struct {
	Name      string  `json:"name"`
	Shapes    []Shape `json:"shapes,omitempty"`
	Attribute string  `json:"attribute,omitempty"` // a server attribute holding a shape or a list of shapes
	From      *Target `json:"from,omitempty"`      // whose attribute; default the device itself. All matches count
}

// CalcSpec defines a calculation.
type CalcSpec struct {
	Kind   string           `json:"kind"`
	Source Selector         `json:"source"`
	Inputs map[string]Input `json:"inputs,omitempty"`
	// When skips the calculation, or leaves a member out of a rollup,
	// unless it is true.
	When    string   `json:"when,omitempty"`
	Outputs []Output `json:"outputs,omitempty"`
	// To writes the results elsewhere instead of on the source itself.
	// Rollups need it.
	To    *Target  `json:"to,omitempty"`
	Every Duration `json:"every,omitempty"` // rollups: least time between results, default 10s

	Position *Position `json:"position,omitempty"`
	Zones    []Zone    `json:"zones,omitempty"`

	Levels *Levels `json:"levels,omitempty"`

	Quality *quality.Spec `json:"quality,omitempty"`
}

var rollupFns = []string{"avg", "min", "max", "sum", "count", "distinct", "median", "stddev"}

// parseUsing parses an expression and gives every variable it mentions an
// input. A name that is not declared is the source's stream of that name,
// so "temperature > 30" needs no declarations.
func parseUsing(src string, inputs map[string]Input, known ...string) (*expr.Program, error) {
	p, err := expr.Parse(src)
	if err != nil {
		return nil, err
	}
	return p, declare(p.Vars(), inputs, known)
}

func declare(vars []string, inputs map[string]Input, known []string) error {
	for _, v := range vars {
		if _, ok := inputs[v]; ok || slices.Contains(reserved, v) || slices.Contains(known, v) {
			continue
		}
		if !varName.MatchString(v) {
			return fmt.Errorf("bad variable name %q", v)
		}
		inputs[v] = Input{Stream: v}
	}
	if len(inputs) > maxInputs {
		return fmt.Errorf("at most %d inputs", maxInputs)
	}
	return nil
}

func checkInputs(inputs map[string]Input) (map[string]Input, error) {
	out := map[string]Input{}
	for name, in := range inputs {
		if !varName.MatchString(name) || slices.Contains(reserved, name) {
			return nil, fmt.Errorf("input %q: names use letters, digits and _, and cannot be %v", name, reserved[:3])
		}
		if err := in.validate(); err != nil {
			return nil, fmt.Errorf("input %q: %w", name, err)
		}
		inputs[name] = in // with defaults
		out[name] = in
	}
	return out, nil
}

// calculation is a stored calculation ready to run.
type calculation struct {
	store.Processor
	spec    CalcSpec
	inputs  map[string]Input // declared and implied
	when    *expr.Program
	outputs []*expr.Program // matching spec.Outputs
	value   *expr.Program   // of spec.Levels
}

// CompileCalc parses and validates a spec, filling defaults.
func CompileCalc(raw json.RawMessage) (*calculation, error) {
	c := &calculation{}
	s := &c.spec
	if err := json.Unmarshal(raw, s); err != nil {
		return nil, fmt.Errorf("invalid calculation spec: %w", err)
	}
	if s.Kind == "" {
		s.Kind = CalcExpression
	}
	if err := s.Source.validate(); err != nil {
		return nil, err
	}
	if err := s.To.validate(); err != nil {
		return nil, fmt.Errorf("to: %w", err)
	}
	var err error
	if c.inputs, err = checkInputs(s.Inputs); err != nil {
		return nil, err
	}
	if s.Levels != nil && s.Kind != CalcLevels {
		return nil, errors.New("levels are for calculations of that kind")
	}
	if s.Quality != nil && s.Kind != CalcQuality {
		return nil, errors.New("quality is for calculations of that kind")
	}
	switch s.Kind {
	case CalcExpression, CalcRollup:
		if s.Position != nil || len(s.Zones) > 0 {
			return nil, errors.New("position and zones are for geofence calculations")
		}
		err = c.compileOutputs()
	case CalcGeofence:
		if len(s.Inputs) > 0 || len(s.Outputs) > 0 || s.When != "" || s.To != nil || s.Every != 0 {
			return nil, errors.New("a geofence only takes source, position and zones")
		}
		err = c.compileZones()
	case CalcLevels:
		if s.Position != nil || len(s.Zones) > 0 || len(s.Outputs) > 0 || s.When != "" || s.To != nil || s.Every != 0 {
			return nil, errors.New("a levels calculation only takes source, inputs and levels")
		}
		err = c.compileLevels()
	case CalcQuality:
		if s.Position != nil || len(s.Zones) > 0 || len(s.Inputs) > 0 || len(s.Outputs) > 0 || s.When != "" || s.To != nil || s.Every != 0 {
			return nil, errors.New("quality checks only take source and quality")
		}
		if s.Quality == nil {
			return nil, errors.New("quality checks need quality, with the limits of each stream")
		}
		err = s.Quality.Compile()
	default:
		err = fmt.Errorf("kind must be %s, %s, %s, %s or %s", CalcExpression, CalcRollup, CalcGeofence, CalcLevels, CalcQuality)
	}
	return c, err
}

// Spec returns the normalized spec.
func (c *calculation) Spec() CalcSpec { return c.spec }

func (c *calculation) compileOutputs() error {
	s := &c.spec
	rollup := s.Kind == CalcRollup
	if len(s.Outputs) == 0 || len(s.Outputs) > maxOutputs {
		return fmt.Errorf("give 1 to %d outputs", maxOutputs)
	}
	if rollup {
		if s.To == nil {
			return errors.New("a rollup needs to: the asset or device that gets the result")
		}
		if s.Every == 0 {
			s.Every = Duration(10 * time.Second)
		}
		if s.Every.D() < 10*time.Second || s.Every.D() > 24*time.Hour {
			return errors.New("every must be between 10s and 24h")
		}
	} else if s.Every != 0 {
		return errors.New("every is for rollups")
	}
	var err error
	if s.When != "" {
		if c.when, err = parseUsing(s.When, c.inputs); err != nil {
			return fmt.Errorf("when: %w", err)
		}
	}
	var earlier []string // results usable by later outputs
	seen := map[string]bool{}
	for i := range s.Outputs {
		o := &s.Outputs[i]
		if err := o.validate(); err != nil {
			return fmt.Errorf("output %d: %w", i+1, err)
		}
		key := o.Scope + "/" + o.name()
		if seen[key] {
			return fmt.Errorf("output %q is given twice", o.name())
		}
		seen[key] = true
		if rollup != (o.Fn != "") {
			if rollup {
				return fmt.Errorf("output %q: fn must be one of %v", o.name(), rollupFns)
			}
			return errors.New("fn is for rollups")
		}
		if rollup && !slices.Contains(rollupFns, o.Fn) {
			return fmt.Errorf("output %q: fn must be one of %v", o.name(), rollupFns)
		}
		p, err := parseUsing(o.Expr, c.inputs, earlier...)
		if err != nil {
			return fmt.Errorf("output %q: %w", o.name(), err)
		}
		c.outputs = append(c.outputs, p)
		if !rollup && varName.MatchString(o.name()) && !slices.Contains(reserved, o.name()) {
			if _, taken := c.inputs[o.name()]; !taken {
				earlier = append(earlier, o.name())
			}
		}
	}
	for name, in := range c.inputs {
		if rollup && (in.From != nil || in.Window != 0) {
			return fmt.Errorf("input %q: rollups use latest values; from and window are not available", name)
		}
		if s.To != nil || in.From != nil {
			continue
		}
		for _, o := range s.Outputs {
			if o.Stream == in.Stream && o.Attribute == in.Attribute && o.Scope == in.Scope {
				return fmt.Errorf("output %q is also an input; pick another name", o.name())
			}
		}
	}
	if len(c.triggers("data")) == 0 && len(c.triggers("attributes")) == 0 {
		return errors.New("nothing starts this calculation: use at least one stream or attribute of the source itself")
	}
	return nil
}

func (c *calculation) compileLevels() error {
	l := c.spec.Levels
	if l == nil {
		return errors.New("a levels calculation needs levels")
	}
	if err := l.validate(); err != nil {
		return err
	}
	var err error
	if c.value, err = parseUsing(l.Value, c.inputs); err != nil {
		return fmt.Errorf("value: %w", err)
	}
	for name, in := range c.inputs {
		if in.From == nil && (in.Stream == l.Stream || in.Stream == l.Stream+levelName) {
			return fmt.Errorf("input %q is the result itself; pick another name for the result", name)
		}
	}
	if len(c.triggers("data")) == 0 {
		return errors.New("nothing starts this calculation: use at least one stream of the source itself")
	}
	return nil
}

// triggers lists the source's own streams ("data"), or attributes as
// scope/key, whose changes start the calculation.
func (c *calculation) triggers(kind string) []string {
	if p := c.spec.Position; p != nil {
		if kind == "data" {
			return []string{p.Lat, p.Lon}
		}
		return nil
	}
	return ownInputs(c.inputs, kind)
}

func ownInputs(inputs map[string]Input, kind string) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(inputs)) {
		in := inputs[name]
		switch {
		case in.From != nil:
		case kind == "data" && in.Stream != "":
			out = append(out, in.Stream)
		case kind == "attributes" && in.Attribute != "":
			out = append(out, in.Scope+"/"+in.Attribute)
		}
	}
	return out
}

// refs lists the resource IDs a spec mentions, which must belong to the
// workspace.
func (c *calculation) refs() []string {
	ids := append(inputRefs(c.spec.Inputs), c.spec.Source.ResourceID)
	if c.spec.To != nil {
		ids = append(ids, c.spec.To.ResourceID)
	}
	for _, z := range c.spec.Zones {
		if z.From != nil {
			ids = append(ids, z.From.ResourceID)
		}
	}
	return ids
}

func inputRefs(inputs map[string]Input) []string {
	var ids []string
	for _, in := range inputs {
		if in.From != nil {
			ids = append(ids, in.From.ResourceID)
		}
	}
	return ids
}
