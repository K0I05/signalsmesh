package edge

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/plc"
)

// PLCDevice is one PLC, or a part of what it runs, mapped to one SignalsMesh
// device.
type PLCDevice struct {
	Name string `json:"name"`
	// Kind is s7, logix, micro800, melsec, melsec-fx, omron-fins or omron-nj.
	Kind    string `json:"kind"`
	Address string `json:"address"` // host or host:port
	// Rack and Slot say where the CPU is: for s7 rack 0 and slot 1 unless
	// given, for logix slot 0.
	Rack    *int       `json:"rack"`
	Slot    *int       `json:"slot"`
	Token   string     `json:"token"`
	Every   Duration   `json:"every"`   // default 5s
	Timeout Duration   `json:"timeout"` // for each answer, default 3s
	Points  []PLCPoint `json:"points"`

	options plc.Options
}

// PLCPoint maps a value in the PLC to a stream.
type PLCPoint struct {
	Stream  string `json:"stream"`
	Address string `json:"address"` // as in the PLC's own programming tool
	// Type is like real, int, dint or bcd16. EtherNet/IP says it by itself.
	Type     string  `json:"type"`
	WordSwap bool    `json:"wordSwap"`
	Scale    float64 `json:"scale"`
	Offset   float64 `json:"offset"`
	Writable bool    `json:"writable"`
	Limits
	Measure

	tag *plc.Tag
}

// Limits are the lowest and highest number that may be written to a point, in
// the units of its stream. The edge node keeps to them whoever sends it.
type Limits struct {
	Min *float64 `json:"min"`
	Max *float64 `json:"max"`
}

func (l Limits) check(writable bool) error {
	if (l.Min != nil || l.Max != nil) && !writable {
		return errors.New("min and max are for writable points")
	}
	if l.Min != nil && l.Max != nil && *l.Min > *l.Max {
		return errors.New("min is above max")
	}
	return nil
}

func (l Limits) allow(v float64) error {
	if l.Min != nil && v < *l.Min {
		return fmt.Errorf("%v is below the lowest that may be written, %v", v, *l.Min)
	}
	if l.Max != nil && v > *l.Max {
		return fmt.Errorf("%v is above the highest that may be written, %v", v, *l.Max)
	}
	return nil
}

func (c *Config) checkPLC(names map[string]bool) error {
	for i := range c.PLC {
		d := &c.PLC[i]
		where := fmt.Sprintf("plc[%d] %s", i, d.Name)
		if d.Name == "" || names[d.Name] {
			return fmt.Errorf("%s: each device needs a unique name", where)
		}
		names[d.Name] = true
		if d.Address == "" || d.Token == "" {
			return fmt.Errorf("%s: address and token are required", where)
		}
		if !slices.Contains(plc.Kinds, d.Kind) {
			return fmt.Errorf("%s: kind must be one of %s", where, strings.Join(plc.Kinds, ", "))
		}
		if _, _, err := net.SplitHostPort(d.Address); err != nil {
			port := plc.DefaultPort(d.Kind)
			if port == "" {
				return fmt.Errorf("%s: give the port that is set up in the PLC, like %s:5007", where, d.Address)
			}
			d.Address = net.JoinHostPort(d.Address, port)
		}
		if err := d.place(); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		if len(d.Points) == 0 {
			return fmt.Errorf("%s: no points", where)
		}
		streams := map[string]bool{}
		for j := range d.Points {
			p := &d.Points[j]
			pw := fmt.Sprintf("%s point %s", where, p.Stream)
			if !uniqueStream(streams, p.Stream) {
				return fmt.Errorf("%s: each point needs a unique, valid stream name", pw)
			}
			tag, err := plc.Parse(d.Kind, p.Address, p.Type, p.WordSwap)
			if err != nil {
				return fmt.Errorf("%s, address %q: %w", pw, p.Address, err)
			}
			p.tag = tag
			if err := p.Measure.check(p.Stream, streams, p.Scale != 0 || p.Offset != 0, p.Writable); err != nil {
				return fmt.Errorf("%s: %w", pw, err)
			}
			if p.Scale == 0 {
				p.Scale = 1
			}
			if p.Writable {
				if err := tag.CanWrite(); err != nil {
					return fmt.Errorf("%s: %w", pw, err)
				}
			}
			if err := p.Limits.check(p.Writable); err != nil {
				return fmt.Errorf("%s: %w", pw, err)
			}
			if tag.Type == plc.Bool && (p.Min != nil || p.Max != nil) {
				return fmt.Errorf("%s: a bit has no min or max", pw)
			}
		}
	}
	return nil
}

// place works out where the CPU is.
func (d *PLCDevice) place() error {
	d.options.Timeout = d.Timeout.or(3 * time.Second)
	if d.Kind == plc.S7 {
		d.options.Slot = 1
	}
	if d.Rack != nil {
		if d.Kind != plc.S7 || *d.Rack < 0 || *d.Rack > 7 {
			return errors.New("rack is 0 to 7, and only for kind s7")
		}
		d.options.Rack = *d.Rack
	}
	if d.Slot != nil {
		most := map[string]int{plc.S7: 31, plc.Logix: 255}[d.Kind]
		if most == 0 {
			return errors.New("slot is only for the kinds s7 and logix")
		}
		if *d.Slot < 0 || *d.Slot > most {
			return fmt.Errorf("slot is 0 to %d", most)
		}
		d.options.Slot = *d.Slot
	}
	return nil
}

type plcSource struct {
	dev    *PLCDevice
	client plc.Client
	tags   []*plc.Tag
}

func newPLCSource(d *PLCDevice) *plcSource {
	s := &plcSource{dev: d}
	s.client, _ = plc.New(d.Kind, d.Address, d.options) // the kind was checked with the config
	for i := range d.Points {
		s.tags = append(s.tags, d.Points[i].tag)
	}
	return s
}

func (s *plcSource) Kind() string         { return s.dev.Kind }
func (s *plcSource) Name() string         { return s.dev.Name }
func (s *plcSource) Address() string      { return s.dev.Address }
func (s *plcSource) Token() string        { return s.dev.Token }
func (s *plcSource) Every() time.Duration { return s.dev.Every.or(5 * time.Second) }
func (s *plcSource) totals() map[string]*Total {
	return totalsOf(s.dev.Points, func(p *PLCPoint) (string, *Total) { return p.Stream, p.Total })
}
func (s *plcSource) Close() { s.client.Close() }

func (s *plcSource) Read() (map[string]any, []error) {
	results, err := s.client.Read(s.tags)
	if err != nil {
		return nil, []error{fmt.Errorf("%s: %w", s.dev.Name, err)}
	}
	values := map[string]any{}
	var errs []error
	for i, r := range results {
		p := &s.dev.Points[i]
		if r.Err != nil {
			errs = append(errs, fmt.Errorf("%s (%s): %w", p.Stream, p.Address, r.Err))
			continue
		}
		p.put(values, p.Stream, r.Value, p.Scale, p.Offset)
	}
	return values, errs
}

func (s *plcSource) Write(stream string, value json.RawMessage) error {
	i := slices.IndexFunc(s.dev.Points, func(p PLCPoint) bool { return p.Stream == stream })
	if i < 0 || !s.dev.Points[i].Writable {
		return fmt.Errorf("%q is not a writable point on %s", stream, s.dev.Name)
	}
	p := &s.dev.Points[i]
	var v any
	if err := json.Unmarshal(value, &v); err != nil {
		return errors.New("value must be JSON")
	}
	if f, ok := v.(float64); ok {
		if err := p.Limits.allow(f); err != nil {
			return err
		}
		v = (f - p.Offset) / p.Scale
	}
	return s.client.Write(p.tag, v)
}
