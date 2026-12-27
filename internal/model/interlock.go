package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/expr"
)

// Interlock is a condition for sending a command to a device. It is checked
// on the server when the command is sent, whoever or whatever sends it. It
// helps against mistakes; it does not replace protection in the equipment.
type Interlock struct {
	// Allow must be true for the command to be sent, like
	// "level > 20 && valve_open". Names are the device's own readings, and
	// params are the command's.
	Allow string `json:"allow"`
	// When says for which params it counts, like "params.stream == 'pump'".
	When string `json:"when,omitempty"`
	// Message tells the operator why not.
	Message string `json:"message,omitempty"`
	// Inputs names readings that cannot be written in an expression, such as
	// {"flow": "mainline.flow"} or {"mode": "attr:mode"}.
	Inputs map[string]string `json:"inputs,omitempty"`
	// MaxAge is how old a reading may be, 5m unless given. An older one
	// says nothing about now, so the command is refused.
	MaxAge string `json:"maxAge,omitempty"`
}

const (
	defaultInterlockAge = 5 * time.Minute
	paramsVar           = "params"
)

// Age is MaxAge as a duration.
func (i Interlock) Age() time.Duration {
	if d, err := time.ParseDuration(i.MaxAge); err == nil && i.MaxAge != "" {
		return d
	}
	return defaultInterlockAge
}

func (i Interlock) parse() (allow, when *expr.Program, err error) {
	if allow, err = expr.Parse(i.Allow); err != nil {
		return nil, nil, fmt.Errorf("allow: %w", err)
	}
	if i.When != "" {
		if when, err = expr.Parse(i.When); err != nil {
			return nil, nil, fmt.Errorf("when: %w", err)
		}
	}
	return allow, when, nil
}

// Validate checks an interlock.
func (i Interlock) Validate() error {
	allow, when, err := i.parse()
	if err != nil {
		return err
	}
	if len(i.Message) > 300 {
		return errors.New("message is at most 300 characters")
	}
	if i.MaxAge != "" {
		if d, err := time.ParseDuration(i.MaxAge); err != nil || d < 10*time.Second || d > 7*24*time.Hour {
			return errors.New("maxAge is a duration from 10s to 168h")
		}
	}
	for name, reading := range i.Inputs {
		if name == paramsVar || !(allow.Uses(name) || when != nil && when.Uses(name)) {
			return fmt.Errorf("input %q is not used", name)
		}
		if !validReading(reading) {
			return fmt.Errorf("input %q: invalid stream %q", name, reading)
		}
	}
	return nil
}

// Readings are the streams and attributes (as attr:<key>) it looks at.
func (i Interlock) Readings() []string {
	allow, when, err := i.parse()
	if err != nil {
		return nil
	}
	vars := allow.Vars()
	if when != nil {
		vars = append(vars, when.Vars()...)
	}
	var out []string
	for _, v := range vars {
		if r := i.reading(v); v != paramsVar && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	slices.Sort(out)
	return out
}

func (i Interlock) reading(name string) string {
	if r := i.Inputs[name]; r != "" {
		return r
	}
	return name
}

// Reading is a value and when it was taken.
type Reading struct {
	Value any
	TS    time.Time
}

// NeedsParams reports whether the outcome depends on the command's params.
func (i Interlock) NeedsParams() bool {
	allow, when, err := i.parse()
	return err == nil && (allow.Uses(paramsVar) || when != nil && when.Uses(paramsVar))
}

// Refuses says why a command with these params may not be sent now, or "".
// Whatever cannot be known counts against sending.
func (i Interlock) Refuses(params any, have map[string]Reading, now time.Time) string {
	allow, when, err := i.parse()
	if err != nil {
		return "an interlock cannot be read: " + err.Error()
	}
	env := map[string]any{paramsVar: params}
	fill := func(p *expr.Program) (missing string) {
		vars := p.Vars()
		slices.Sort(vars)
		for _, v := range vars {
			if v == paramsVar {
				continue
			}
			name := i.reading(v)
			r, ok := have[name]
			shown := strings.TrimPrefix(name, AttrPrefix)
			switch {
			case !ok || r.Value == nil:
				missing = shown + " is not known"
			case !strings.HasPrefix(name, AttrPrefix) && now.Sub(r.TS) > i.Age():
				missing = fmt.Sprintf("the last reading of %s is older than %s", shown, short(i.Age()))
			default:
				env[v] = r.Value
			}
		}
		return missing
	}
	if when != nil && fill(when) == "" {
		if v, err := when.Eval(env); err == nil && !expr.Truthy(v) {
			return ""
		}
	}
	missing := fill(allow)
	if missing == "" {
		v, err := allow.Eval(env)
		if err == nil && expr.Truthy(v) {
			return ""
		}
	}
	why := i.Message
	if why == "" {
		why = "it needs " + i.Allow
	}
	if missing != "" {
		why += " (" + missing + ")"
	}
	return why
}

// short writes a duration without its zero parts: 5m, not 5m0s.
func short(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
