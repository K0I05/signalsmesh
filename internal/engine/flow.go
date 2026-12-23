package engine

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"
)

var streamName = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)

// Duration is a time.Duration written as text in JSON, such as "10m".
type Duration time.Duration

// MarshalText writes the duration as text.
func (d Duration) MarshalText() ([]byte, error) { return []byte(time.Duration(d).String()), nil }

// UnmarshalText reads text such as "90s", "10m" or "1h".
func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil {
		return fmt.Errorf("invalid duration %q", b)
	}
	*d = Duration(v)
	return nil
}

// D returns the time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// FlowSource picks the input: one device, or every device matching labels,
// in the flow's workspace and its child workspaces. With Shared, devices
// that other workspaces share with this one (with read_data on the stream)
// are read too; their results can only go to a group output.
type FlowSource struct {
	DeviceID string            `json:"deviceId,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
	Stream   string            `json:"stream"`
	// DirectionStream is the wind direction in degrees, for the wind
	// function; Stream is then the wind speed.
	DirectionStream string `json:"directionStream,omitempty"`
	Shared          bool   `json:"shared,omitempty"`
}

// streams lists the streams the source reads.
func (s FlowSource) streams() []string {
	if s.DirectionStream == "" {
		return []string{s.Stream}
	}
	return []string{s.Stream, s.DirectionStream}
}

// FlowAggregate is the aggregation step.
type FlowAggregate struct {
	Fn     Fn       `json:"fn"`
	Window Duration `json:"window,omitempty"`
	// Calendar replaces Window with "day", "week", "month", "quarter" or
	// "year" in Timezone (UTC when empty).
	Calendar string `json:"calendar,omitempty"`
	Timezone string `json:"timezone,omitempty"`
	// Partial also writes a result for the window in progress, refreshed
	// until the window closes.
	Partial bool `json:"partial,omitempty"`
	// Across is "device" (one result per device, written back to it) or
	// "group" (one result for all devices, written to Output.ResourceID).
	Across string `json:"across"`
	// Grace waits for late data before a window is final; windows inside
	// the grace period are recomputed on every run.
	Grace Duration `json:"grace,omitempty"`
	// State is the value counted by time_in_state.
	State any `json:"state,omitempty"`
}

// FlowOutput says where results go.
type FlowOutput struct {
	Stream     string `json:"stream"`
	ResourceID string `json:"resourceId,omitempty"`
}

// FlowSpec is a flow's definition.
type FlowSpec struct {
	Source    FlowSource    `json:"source"`
	Aggregate FlowAggregate `json:"aggregate"`
	Output    FlowOutput    `json:"output"`
	Detect    *FlowDetect   `json:"detect,omitempty"`
}

// Validate checks a spec before it is saved.
func (s *FlowSpec) Validate() error {
	src, agg, out := s.Source, &s.Aggregate, s.Output
	if (src.DeviceID == "") == (len(src.Labels) == 0) {
		return errors.New("source needs either deviceId or labels")
	}
	if !streamName.MatchString(src.Stream) || !streamName.MatchString(out.Stream) {
		return errors.New("source and output streams use letters, digits, _ . - (max 64)")
	}
	if !slices.Contains(Fns, agg.Fn) {
		return fmt.Errorf("unknown function %q", agg.Fn)
	}
	if err := s.validateWind(); err != nil {
		return err
	}
	if err := s.validateWindow(); err != nil {
		return err
	}
	if agg.Grace.D() < 0 || agg.Grace.D() > 24*time.Hour {
		return errors.New("grace must be between 0 and 24h")
	}
	if agg.Grace == 0 {
		agg.Grace = Duration(time.Minute)
		if agg.Calendar == "" {
			agg.Grace = min(agg.Window, agg.Grace)
		}
	}
	switch agg.Across {
	case "", "device":
		agg.Across = "device"
		if out.ResourceID != "" {
			return errors.New("per-device results are written back to each device; leave output.resourceId empty")
		}
		if out.Stream == src.Stream {
			return errors.New("output stream must differ from the source stream")
		}
		if src.Shared {
			return errors.New("shared devices belong to other workspaces: use across \"group\" with an output resource of your own")
		}
	case "group":
		if out.ResourceID == "" {
			return errors.New("group results need output.resourceId (an asset or device)")
		}
	default:
		return errors.New(`across must be "device" or "group"`)
	}
	if s.Detect != nil {
		if err := s.Detect.validate(agg.Window.D(), out.Stream); err != nil {
			return err
		}
	}
	if agg.Fn == FnTimeInState {
		switch agg.State.(type) {
		case string, float64, bool:
		default:
			return errors.New("time_in_state needs a state (text, number or true/false)")
		}
	}
	return nil
}

func (s *FlowSpec) validateWind() error {
	src, out := s.Source, s.Output.Stream
	if s.Aggregate.Fn != FnWind {
		if src.DirectionStream != "" {
			return errors.New("source.directionStream is only for the wind function")
		}
		return nil
	}
	if !streamName.MatchString(src.DirectionStream) {
		return errors.New("wind needs source.directionStream, the wind direction in degrees")
	}
	if src.DirectionStream == src.Stream {
		return errors.New("wind speed and direction must be different streams")
	}
	if out == src.DirectionStream {
		return errors.New("output stream must differ from the direction stream")
	}
	for _, suffix := range windSuffixes {
		name := out + suffix
		if !streamName.MatchString(name) {
			return fmt.Errorf("output stream name is too long to add %s", suffix)
		}
		if name == src.Stream || name == src.DirectionStream {
			return fmt.Errorf("wind also writes %s, which is a source stream; pick another output name", name)
		}
	}
	return nil
}
