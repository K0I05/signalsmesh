package edge

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/dnp3"
)

// DNP3Device is one RTU or relay that speaks DNP3 over TCP, mapped to one
// SignalsMesh device.
type DNP3Device struct {
	Name    string `json:"name"`
	Address string `json:"address"` // host or host:port, default 20000
	// Outstation and Master are the DNP3 addresses of the RTU and of the
	// edge node, as set up in the RTU.
	Outstation *int     `json:"outstation"`
	Master     *int     `json:"master"` // default 1
	Token      string   `json:"token"`
	Every      Duration `json:"every"`   // default 10s
	Timeout    Duration `json:"timeout"` // for each answer, default 5s
	// Events says whether to fetch events, which makes the RTU forget them.
	// Turn it off if another master needs them. Default true.
	Events *bool `json:"events"`
	// SetClock says whether to set the RTU's clock when it asks. Default true.
	SetClock *bool `json:"setClock"`
	// Direct operates without a select before it, for RTUs that can't.
	Direct bool        `json:"direct"`
	Points []DNP3Point `json:"points"`
}

// DNP3Point maps a point of the RTU to a stream.
type DNP3Point struct {
	Stream string `json:"stream"`
	Point  string `json:"point"` // like analog-input:3 or ai:3
	// Control is how a binary output is operated: latch (default), pulse,
	// which only takes true, or trip-close.
	Control string   `json:"control"`
	Pulse   Duration `json:"pulse"` // how long for pulse and trip-close, default 1s
	// Type is how an analog output is sent: float (default), double, int32
	// or int16.
	Type     string  `json:"type"`
	Scale    float64 `json:"scale"`
	Offset   float64 `json:"offset"`
	Writable bool    `json:"writable"`
	Limits
	Measure

	point dnp3.Point
}

func (c *Config) checkDNP3(names map[string]bool) error {
	for i := range c.DNP3 {
		d := &c.DNP3[i]
		where := fmt.Sprintf("dnp3[%d] %s", i, d.Name)
		if d.Name == "" || names[d.Name] {
			return fmt.Errorf("%s: each device needs a unique name", where)
		}
		names[d.Name] = true
		if d.Address == "" || d.Token == "" {
			return fmt.Errorf("%s: address and token are required", where)
		}
		if _, _, err := net.SplitHostPort(d.Address); err != nil {
			d.Address = net.JoinHostPort(d.Address, "20000")
		}
		if d.Outstation == nil {
			return fmt.Errorf("%s: outstation is required, the DNP3 address of the RTU", where)
		}
		if d.Master == nil {
			one := 1
			d.Master = &one
		}
		// The addresses above are reserved, some to speak to all at once.
		if *d.Outstation < 0 || *d.Outstation > 65519 || *d.Master < 0 || *d.Master > 65519 || *d.Outstation == *d.Master {
			return fmt.Errorf("%s: outstation and master must be two different numbers from 0 to 65519", where)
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
			if err := p.check(streams); err != nil {
				return fmt.Errorf("%s: %w", pw, err)
			}
		}
	}
	return nil
}

func (p *DNP3Point) check(streams map[string]bool) error {
	var err error
	if p.point, err = dnp3.ParsePoint(p.Point); err != nil {
		return err
	}
	relay, setpoint := p.point.Kind == dnp3.BinaryOutput, p.point.Kind == dnp3.AnalogOutput
	number := !relay && p.point.Kind != dnp3.BinaryInput && p.point.Kind != dnp3.DoubleBit
	if p.Writable && !relay && !setpoint {
		return errors.New("only a binary-output or an analog-output can be writable")
	}
	if (p.Control != "" || p.Pulse != 0) && !(relay && p.Writable) {
		return errors.New("control and pulse are for a writable binary-output")
	}
	if relay && p.Writable {
		switch p.Control {
		case "":
			p.Control = "latch"
		case "latch", "pulse", "trip-close":
		default:
			return errors.New("control must be latch, pulse or trip-close")
		}
		if p.Control == "latch" && p.Pulse != 0 {
			return errors.New("pulse is not for control latch")
		}
		if p.Pulse < 0 || time.Duration(p.Pulse) > time.Hour {
			return errors.New("pulse must be at most 1h")
		}
	}
	if p.Type != "" && !(setpoint && p.Writable) {
		return errors.New("type is for a writable analog-output")
	}
	if p.Type == "" {
		p.Type = "float"
	}
	if dnp3.Numbers[p.Type] == 0 {
		return errors.New("type must be float, double, int32 or int16")
	}
	if !number && (p.Scale != 0 || p.Offset != 0 || p.Min != nil || p.Max != nil || p.Signal != nil || p.Cutoff != 0 || p.Lookup != nil || p.Total != nil) {
		return errors.New("scale, offset, min, max, signal, cutoff, lookup and total are for numbers")
	}
	if err := p.Measure.check(p.Stream, streams, p.Scale != 0 || p.Offset != 0, p.Writable); err != nil {
		return err
	}
	if p.Scale == 0 {
		p.Scale = 1
	}
	return p.Limits.check(p.Writable)
}

type dnp3Source struct {
	dev    *DNP3Device
	client *dnp3.Client
	points []dnp3.Point
}

func newDNP3Source(d *DNP3Device) *dnp3Source {
	s := &dnp3Source{dev: d, client: dnp3.NewClient(d.Address, dnp3.Options{
		Outstation: uint16(*d.Outstation), Master: uint16(*d.Master), Timeout: d.Timeout.or(5 * time.Second),
		KeepClock: d.SetClock != nil && !*d.SetClock, Direct: d.Direct,
	})}
	for i := range d.Points {
		s.points = append(s.points, d.Points[i].point)
	}
	return s
}

func (s *dnp3Source) Kind() string         { return "dnp3" }
func (s *dnp3Source) Name() string         { return s.dev.Name }
func (s *dnp3Source) Address() string      { return s.dev.Address }
func (s *dnp3Source) Token() string        { return s.dev.Token }
func (s *dnp3Source) Every() time.Duration { return s.dev.Every.or(10 * time.Second) }
func (s *dnp3Source) totals() map[string]*Total {
	return totalsOf(s.dev.Points, func(p *DNP3Point) (string, *Total) { return p.Stream, p.Total })
}
func (s *dnp3Source) Close() { s.client.Close() }

func (s *dnp3Source) Read() (map[string]any, []error) {
	got, err := s.client.Read(s.points)
	if err != nil {
		return nil, []error{fmt.Errorf("%s: %w", s.dev.Name, err)}
	}
	out := map[string]any{}
	var errs []error
	for i := range s.dev.Points {
		p := &s.dev.Points[i]
		v, ok := got[p.point]
		if !ok {
			v.Bad = "the RTU has no such point"
		}
		if v.Bad != "" {
			errs = append(errs, fmt.Errorf("%s (%s): %s", p.Stream, p.Point, v.Bad))
			continue
		}
		p.put(out, p.Stream, v.Value, p.Scale, p.Offset)
	}
	return out, errs
}

// Events fetches what the RTU has kept since the last time.
func (s *dnp3Source) Events(now time.Time, keep func([]Reading) error) error {
	if s.dev.Events != nil && !*s.dev.Events {
		return nil
	}
	return s.client.Events(func(values []dnp3.Value) error {
		var out []Reading
		for _, v := range values {
			// An RTU whose clock was never set, or runs ahead, does not know
			// when it was.
			if v.Time.IsZero() || v.Time.Year() < 2000 || v.Time.After(now.Add(time.Minute)) {
				v.Time = now
			}
			if v.Bad != "" {
				continue
			}
			streams := map[string]any{}
			for i := range s.dev.Points {
				if p := &s.dev.Points[i]; p.point == v.Point {
					p.put(streams, p.Stream, v.Value, p.Scale, p.Offset)
				}
			}
			if len(streams) > 0 {
				out = append(out, Reading{Time: v.Time, Values: streams})
			}
		}
		return keep(out)
	})
}

func (s *dnp3Source) Write(stream string, value json.RawMessage) error {
	i := slices.IndexFunc(s.dev.Points, func(p DNP3Point) bool { return p.Stream == stream })
	if i < 0 || !s.dev.Points[i].Writable {
		return fmt.Errorf("%q is not a writable point on %s", stream, s.dev.Name)
	}
	p := &s.dev.Points[i]
	if p.point.Kind == dnp3.AnalogOutput {
		var f *float64
		if json.Unmarshal(value, &f) != nil || f == nil {
			return errors.New("value must be a number")
		}
		if err := p.Limits.allow(*f); err != nil {
			return err
		}
		return s.client.Set(p.point.Index, (*f-p.Offset)/p.Scale, dnp3.Numbers[p.Type])
	}
	var on *bool
	if json.Unmarshal(value, &on) != nil || on == nil {
		return errors.New("value must be true or false")
	}
	r := dnp3.Relay{On: p.Pulse.or(time.Second)}
	switch {
	case p.Control == "latch" && *on:
		r = dnp3.Relay{Code: dnp3.LatchOn}
	case p.Control == "latch":
		r = dnp3.Relay{Code: dnp3.LatchOff}
	case p.Control == "trip-close" && *on:
		r.Code = dnp3.Close
	case p.Control == "trip-close":
		r.Code = dnp3.Trip
	case *on:
		r.Code = dnp3.PulseOn
	default:
		return errors.New("this point gives a pulse, so it only takes true")
	}
	return s.client.Operate(p.point.Index, r)
}
