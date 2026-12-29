package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// ValueType is the type of a stream or attribute value.
type ValueType string

const (
	TypeNumber ValueType = "number"
	TypeBool   ValueType = "bool"
	TypeString ValueType = "string"
	TypeJSON   ValueType = "json"
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)

// StreamSpec declares one stream of a device type.
type StreamSpec struct {
	Name        string    `json:"name"`
	Type        ValueType `json:"type"`
	Unit        string    `json:"unit,omitempty"`
	Description string    `json:"description,omitempty"`
}

// AttributeSpec declares a configuration value kept on each device.
type AttributeSpec struct {
	Name    string    `json:"name"`
	Type    ValueType `json:"type"`
	Default any       `json:"default,omitempty"`
}

// ParamSpec is one parameter of a command.
type ParamSpec struct {
	Name string    `json:"name"`
	Type ValueType `json:"type"`
}

// CommandSpec declares a command a device accepts.
type CommandSpec struct {
	Name   string      `json:"name"`
	Params []ParamSpec `json:"params,omitempty"`
	// Interlocks must all allow the command for it to be sent.
	Interlocks []Interlock `json:"interlocks,omitempty"`
}

// DeviceTypeSpec is what a device type declares. With Strict set, devices of
// the type may only send declared streams with matching value types.
type DeviceTypeSpec struct {
	Streams    []StreamSpec    `json:"streams"`
	Attributes []AttributeSpec `json:"attributes,omitempty"`
	Commands   []CommandSpec   `json:"commands,omitempty"`
	Strict     bool            `json:"strict"`
	// Connection is how devices of the type connect, as far as that is the
	// same for all of them.
	Connection *ConnectionProfile `json:"connection,omitempty"`
}

// ConnectionProfile is what the connections of many devices have in common.
// It has no addresses, keys or passwords: each device has its own.
type ConnectionProfile struct {
	Edge    *EdgeProfile `json:"edge,omitempty"`    // read by an edge node
	LoRaWAN *LoRaProfile `json:"lorawan,omitempty"` // sending over LoRaWAN
	// How often such a device sends, as in the labels quiet_after and
	// report_every.
	QuietAfter  string `json:"quietAfter,omitempty"`
	ReportEvery string `json:"reportEvery,omitempty"`
}

// EdgeProfile is how an edge node reads a kind of device, such as its
// registers.
type EdgeProfile struct {
	Section string          `json:"section"`
	Spec    json.RawMessage `json:"spec"`
}

// LoRaProfile is how a kind of LoRaWAN device behaves.
type LoRaProfile struct {
	Class string          `json:"class"`
	Codec json.RawMessage `json:"codec"`
}

// DeviceType is a template shared by many devices. Changing it changes every
// device of the type, because devices read their streams from it.
type DeviceType struct {
	ID          string         `json:"id"`
	WorkspaceID string         `json:"workspaceId"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Spec        DeviceTypeSpec `json:"spec"`
	CreatedAt   time.Time      `json:"createdAt"`
	UpdatedAt   time.Time      `json:"updatedAt"`
}

func validType(t ValueType) bool {
	return t == TypeNumber || t == TypeBool || t == TypeString || t == TypeJSON
}

// Validate checks names are well formed, unique and typed.
func (s DeviceTypeSpec) Validate() error {
	if len(s.Streams) > 500 || len(s.Attributes) > 500 || len(s.Commands) > 200 {
		return errors.New("too many streams, attributes or commands")
	}
	seen := map[string]bool{}
	for _, st := range s.Streams {
		if !nameRe.MatchString(st.Name) {
			return fmt.Errorf("invalid stream name %q", st.Name)
		}
		if seen[st.Name] {
			return fmt.Errorf("stream %q declared twice", st.Name)
		}
		seen[st.Name] = true
		if !validType(st.Type) {
			return fmt.Errorf("stream %q: type must be number, bool, string or json", st.Name)
		}
		if len(st.Unit) > 32 || len(st.Description) > 500 {
			return fmt.Errorf("stream %q: unit or description too long", st.Name)
		}
	}
	seen = map[string]bool{}
	for _, a := range s.Attributes {
		if !nameRe.MatchString(a.Name) || seen[a.Name] || !validType(a.Type) {
			return fmt.Errorf("invalid or duplicate attribute %q", a.Name)
		}
		seen[a.Name] = true
	}
	seen = map[string]bool{}
	for _, c := range s.Commands {
		if !nameRe.MatchString(c.Name) || seen[c.Name] {
			return fmt.Errorf("invalid or duplicate command %q", c.Name)
		}
		seen[c.Name] = true
		for _, p := range c.Params {
			if !nameRe.MatchString(p.Name) || !validType(p.Type) {
				return fmt.Errorf("command %q: invalid parameter %q", c.Name, p.Name)
			}
		}
		if len(c.Interlocks) > 20 {
			return fmt.Errorf("command %q: at most 20 interlocks", c.Name)
		}
		for i, l := range c.Interlocks {
			if err := l.Validate(); err != nil {
				return fmt.Errorf("command %q, interlock %d: %w", c.Name, i+1, err)
			}
		}
	}
	return nil
}

// Stream returns the declared stream with the given name.
func (s DeviceTypeSpec) Stream(name string) (StreamSpec, bool) {
	for _, st := range s.Streams {
		if st.Name == name {
			return st, true
		}
	}
	return StreamSpec{}, false
}

// CheckValues rejects undeclared streams and mismatched types when the type
// is strict. Values come from ingest: float64, bool, string or JSON.
func (s DeviceTypeSpec) CheckValues(values map[string]any) error {
	if !s.Strict {
		return nil
	}
	for name, v := range values {
		st, ok := s.Stream(name)
		if !ok {
			return fmt.Errorf("stream %q is not declared by the device type", name)
		}
		var got ValueType
		switch v.(type) {
		case float64:
			got = TypeNumber
		case bool:
			got = TypeBool
		case string:
			got = TypeString
		default:
			got = TypeJSON
		}
		if st.Type != TypeJSON && st.Type != got {
			return fmt.Errorf("stream %q expects %s, got %s", name, st.Type, got)
		}
	}
	return nil
}

var commandNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.\-]{0,63}$`)

// ValidCommandName reports whether name can name a command.
func ValidCommandName(name string) bool { return commandNameRe.MatchString(name) }
