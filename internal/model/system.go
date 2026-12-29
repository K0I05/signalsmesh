package model

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/warning"
)

// SystemDesign says what systems of one sort are made of and how their state
// is told. It belongs to a template, or to a single system without one.
type SystemDesign struct {
	Type     string          `json:"type"` // what it is, like "High wind warning"; the map filters by it
	About    string          `json:"about,omitempty"`
	By       string          `json:"by,omitempty"` // in a template: the label that tells its sites apart
	Parts    []SystemPart    `json:"parts"`
	State    *SystemState    `json:"state,omitempty"` // without it, alarms and silent devices tell the state
	Settings []SystemSetting `json:"settings,omitempty"`
	// Warning is the logic that works out a level of warning from readings and
	// says what the equipment does then. It tells the state instead of State.
	Warning *warning.Spec `json:"warning,omitempty"`
}

// SystemPart is one sort of equipment in a system, such as its signs.
type SystemPart struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	// Labels are what equipment for this part has, see SystemSpec.Site.
	Labels  map[string]string `json:"labels,omitempty"`
	Streams []string          `json:"streams,omitempty"` // readings to show of each
	Open    string            `json:"open,omitempty"`    // the tab of the device page that controls it
	// Follows has the assets of this part, such as the road that a warning is
	// for, show the state of the system. They need no reading of their own.
	Follows bool `json:"follows,omitempty"`
}

// Levels of a system's state, the least urgent first.
const (
	LevelNormal   = "normal"
	LevelAdvisory = "advisory"
	LevelFault    = "fault"
	LevelWarning  = "warning"
)

// StateLevels lists them.
var StateLevels = []string{LevelNormal, LevelAdvisory, LevelFault, LevelWarning}

// SystemState tells the state from one reading of the devices or assets of a
// parts. The worst of them counts.
type SystemState struct {
	Parts  []string    `json:"parts"`
	Stream string      `json:"stream"`
	Rules  []StateRule `json:"rules"`            // the first that fits counts; none is normal
	MaxAge string      `json:"maxAge,omitempty"` // an older reading says nothing, default 30m
}

// StateRule gives a value a meaning.
type StateRule struct {
	Op    string `json:"op"` // eq, ne, gt, gte, lt, lte
	Value any    `json:"value"`
	Level string `json:"level"`
	Label string `json:"label"`
}

var ruleOps = []string{"eq", "ne", "gt", "gte", "lt", "lte"}

const defaultStateAge = 30 * time.Minute

// Age is MaxAge as a duration.
func (s SystemState) Age() time.Duration {
	if d, err := time.ParseDuration(s.MaxAge); err == nil && s.MaxAge != "" {
		return d
	}
	return defaultStateAge
}

// Fits reports whether a reading meets the rule. Switches are 0 and 1.
func (r StateRule) Fits(v any) bool {
	a, okA := asNumber(v)
	b, okB := asNumber(r.Value)
	if !okA || !okB {
		x, isText := v.(string)
		y, alsoText := r.Value.(string)
		same := isText && alsoText && x == y
		return r.Op == "eq" && same || r.Op == "ne" && !same
	}
	switch r.Op {
	case "eq":
		return a == b
	case "ne":
		return a != b
	case "gt":
		return a > b
	case "gte":
		return a >= b
	case "lt":
		return a < b
	default:
		return a <= b
	}
}

func asNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// SystemSetting is a limit of a system that people change in one place, for
// the devices of a part. It is kept as a server attribute that calculations
// and automations read, or sent to the device as a command.
type SystemSetting struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Part    string   `json:"part"`
	Unit    string   `json:"unit,omitempty"`
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	Default *float64 `json:"default,omitempty"`
	// Stream is what a write command sets, as {Key: value}. Empty keeps the
	// setting as the attribute Key.
	Stream string `json:"stream,omitempty"`
	// Shown is the attribute that has the value in use, with dots into it,
	// like wind.settings.threshold. For an attribute it is the attribute.
	Shown string `json:"shown,omitempty"`
}

// SystemSpec is what is stored of a system.
type SystemSpec struct {
	Design *SystemDesign `json:"design,omitempty"` // nil when a template has it
	// Site are labels that all equipment of the system has, such as
	// site=km-12. What has them joins by itself, now and later, in the part
	// whose own labels it has too. A part without labels takes the rest.
	Site     map[string]string   `json:"site,omitempty"`
	Whole    bool                `json:"whole,omitempty"`    // instead: everything in the workspace, and in those inside it
	Members  map[string][]string `json:"members,omitempty"`  // picked by hand: devices and assets by the key of the part
	Position []float64           `json:"position,omitempty"` // empty: in the middle of its equipment
	// Warning is the system's own logic, in place of that of its design.
	Warning     *warning.Spec `json:"warning,omitempty"`
	WarningMode string        `json:"warningMode,omitempty"`
}

// What the warning of a system may do.
const (
	WarningOff   = ""      // nothing is worked out
	WarningWatch = "watch" // the level is worked out, and nothing is sent
	WarningOn    = "on"
)

// WarningOf returns the logic that a system with this design follows, nil if
// there is none.
func (s *SystemSpec) WarningOf(d SystemDesign) *warning.Spec {
	if s.Warning != nil {
		return s.Warning
	}
	return d.Warning
}

// System is a resource of kind system. Design is that of its template, if it
// follows one.
type System struct {
	Resource
	TemplateID *string    `json:"templateId,omitempty"`
	Spec       SystemSpec `json:"spec"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

// SystemTemplate is a resource of kind template.
type SystemTemplate struct {
	Resource
	Design    SystemDesign `json:"design"`
	UpdatedAt time.Time    `json:"updatedAt"`
	Systems   int          `json:"systems"` // how many follow it
}

// Limits of a system.
const (
	maxParts       = 12
	maxPartDevices = 500
)

var partKey = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
var openTab = regexp.MustCompile(`^[a-z]{0,20}$`)

// Validate checks a design and fills defaults.
func (d *SystemDesign) Validate() error {
	d.Type = strings.TrimSpace(d.Type)
	if d.Type == "" || len(d.Type) > 100 {
		return errors.New("type says what the system is, in at most 100 characters")
	}
	if len(d.About) > 2000 {
		return errors.New("about is at most 2000 characters")
	}
	if d.By != "" && !labelKey.MatchString(d.By) {
		return errors.New("by is a label")
	}
	if len(d.Parts) == 0 || len(d.Parts) > maxParts {
		return fmt.Errorf("a system has 1 to %d parts", maxParts)
	}
	keys := map[string]bool{}
	for i := range d.Parts {
		p := &d.Parts[i]
		if !partKey.MatchString(p.Key) || keys[p.Key] {
			return fmt.Errorf("part %d needs a key of its own: a small letter, then small letters, digits, - or _", i+1)
		}
		keys[p.Key] = true
		if p.Name = strings.TrimSpace(p.Name); p.Name == "" || len(p.Name) > 100 {
			return fmt.Errorf("part %s needs a name of at most 100 characters", p.Key)
		}
		if len(p.Streams) > 8 {
			return fmt.Errorf("part %s: at most 8 readings", p.Key)
		}
		for _, s := range p.Streams {
			if !validReading(s) {
				return fmt.Errorf("part %s: invalid reading %q", p.Key, s)
			}
		}
		if !openTab.MatchString(p.Open) {
			return fmt.Errorf("part %s: open is the name of a tab", p.Key)
		}
		if p.Follows && d.State != nil && slices.Contains(d.State.Parts, p.Key) {
			return fmt.Errorf("part %s: only a part that does not tell the state can follow it", p.Key)
		}
	}
	if s := d.State; s != nil {
		if len(s.Parts) == 0 {
			return errors.New("state: needs the parts that tell it")
		}
		for _, p := range s.Parts {
			if !keys[p] {
				return fmt.Errorf("state: there is no part %q", p)
			}
		}
		if !streamName.MatchString(s.Stream) {
			return errors.New("state: needs the stream that tells it")
		}
		if s.MaxAge != "" {
			if a, err := time.ParseDuration(s.MaxAge); err != nil || a < time.Minute || a > 7*24*time.Hour {
				return errors.New("state: maxAge looks like 15m or 24h, from 1m to 168h")
			}
		}
		if len(s.Rules) == 0 || len(s.Rules) > 20 {
			return errors.New("state: needs 1 to 20 rules")
		}
		for i, r := range s.Rules {
			_, isNumber := asNumber(r.Value)
			text, isText := r.Value.(string)
			switch {
			case !slices.Contains(ruleOps, r.Op):
				return fmt.Errorf("state rule %d: op is one of %v", i+1, ruleOps)
			case !isNumber && (!isText || len(text) > 200):
				return fmt.Errorf("state rule %d: value is a number, a text or true/false", i+1)
			case isText && r.Op != "eq" && r.Op != "ne":
				return fmt.Errorf("state rule %d: a text can only be equal or not", i+1)
			case !slices.Contains(StateLevels, r.Level):
				return fmt.Errorf("state rule %d: level is one of %v", i+1, StateLevels)
			case strings.TrimSpace(r.Label) == "" || len(r.Label) > 60:
				return fmt.Errorf("state rule %d: needs a label of at most 60 characters", i+1)
			}
		}
	}
	if d.Warning != nil {
		if err := d.Warning.Validate(d.keys(), true); err != nil {
			return err
		}
	}
	if len(d.Settings) > 20 {
		return errors.New("at most 20 settings")
	}
	named := map[string]bool{}
	for i, s := range d.Settings {
		switch {
		case !attrKey.MatchString(s.Key) || named[s.Key]:
			return fmt.Errorf("setting %d needs a key of its own", i+1)
		case strings.TrimSpace(s.Name) == "" || len(s.Name) > 100 || len(s.Unit) > 20:
			return fmt.Errorf("setting %s needs a name of at most 100 characters, and a unit of at most 20", s.Key)
		case !keys[s.Part]:
			return fmt.Errorf("setting %s: there is no part %q", s.Key, s.Part)
		case s.Stream != "" && !streamName.MatchString(s.Stream):
			return fmt.Errorf("setting %s: invalid stream", s.Key)
		case len(s.Shown) > 200:
			return fmt.Errorf("setting %s: shown is too long", s.Key)
		case s.Min != nil && s.Max != nil && *s.Min > *s.Max:
			return fmt.Errorf("setting %s: min is above max", s.Key)
		}
		named[s.Key] = true
	}
	return nil
}

func (d SystemDesign) keys() []string {
	out := make([]string, len(d.Parts))
	for i, p := range d.Parts {
		out[i] = p.Key
	}
	return out
}

// Validate checks what a system says for itself, against its design.
func (s *SystemSpec) Validate(d SystemDesign) error {
	if s.Warning != nil {
		if err := s.Warning.Validate(d.keys(), false); err != nil {
			return err
		}
	}
	switch s.WarningMode {
	case WarningOff:
	case WarningWatch, WarningOn:
		if s.WarningOf(d) == nil {
			return errors.New("there is no warning to switch on")
		}
	default:
		return errors.New("warningMode is empty, watch or on")
	}
	if s.Whole && len(s.Site) > 0 {
		return errors.New("give either site or whole")
	}
	for key, ids := range s.Members {
		if !slices.ContainsFunc(d.Parts, func(p SystemPart) bool { return p.Key == key }) {
			return fmt.Errorf("there is no part %q", key)
		}
		if len(ids) > maxPartDevices {
			return fmt.Errorf("part %s: at most %d devices by hand; use labels for more", key, maxPartDevices)
		}
	}
	if n := len(s.Position); n != 0 && (n != 2 || !OnEarth(s.Position[0], s.Position[1])) {
		return errors.New("position is [latitude, longitude]")
	}
	return nil
}

// OnEarth reports whether a latitude and longitude can be shown on a map.
func OnEarth(lat, lon float64) bool {
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}
