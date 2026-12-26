package edge

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/ntcip"
)

// NTCIPDevice is one roadside device that speaks NTCIP, mapped to one
// SignalsMesh device. The standard says what such a device holds, so there
// are no points to list: kind decides which streams it reports.
type NTCIPDevice struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`    // sign (NTCIP 1203), detector (1209), weather (1204), signal (1202) or signal-master (1210)
	Address string `json:"address"` // host or host:port (default 161)
	Token   string `json:"token"`
	// Every is how often it is read. Default 30s, 1s for signals and 10s for their masters. Read detectors at least
	// once per sample period, or samples are missed.
	Every   Duration `json:"every"`
	Timeout Duration `json:"timeout"` // per request, default 3s
	// Version of SNMP: 1 (default), 2c or 3.
	Version string `json:"version"`
	// Community (default public) and WriteCommunity (default the same) are
	// for versions 1 and 2c. They and the passwords may be written as
	// ${ENV_NAME} to read them from the environment.
	Community      string `json:"community"`
	WriteCommunity string `json:"writeCommunity"`
	Username       string `json:"username"` // version 3, with the rest
	AuthProtocol   string `json:"authProtocol"`
	AuthPassword   string `json:"authPassword"`
	PrivProtocol   string `json:"privProtocol"`
	PrivPassword   string `json:"privPassword"`
	// Zones limits a detector to these detection zones. Default all.
	Zones []int `json:"zones"`
	// Outputs are the detector's outputs to read, every OutputsEvery (1s).
	// An output must stay on for longer than that to be seen.
	Outputs      []int    `json:"outputs"`
	OutputsEvery Duration `json:"outputsEvery"`
	// Writable lets the server put messages on a sign, with a write command
	// on the stream message, and fonts and graphics, with one on font or
	// graphic. On a signal controller it allows the stream pattern, a timing
	// plan to run for a while, and priority, a request for a green; on a
	// field master pattern, for one of its sections.
	Writable bool `json:"writable"`
	// AllowFlash lets the server put a writable signal in flash too.
	AllowFlash bool `json:"allowFlash"`
	// Slot is the changeable message number on the sign that messages are
	// stored in; what is there is overwritten. Default the sign's last one,
	// if it is free.
	Slot int `json:"slot"`
}

func (d *NTCIPDevice) options() ntcip.Options {
	return ntcip.Options{Address: d.Address, Version: d.Version, Community: d.Community, WriteCommunity: d.WriteCommunity,
		Username: d.Username, AuthProtocol: d.AuthProtocol, AuthPassword: d.AuthPassword,
		PrivProtocol: d.PrivProtocol, PrivPassword: d.PrivPassword, Timeout: time.Duration(d.Timeout)}
}

func (d *NTCIPDevice) outputsEvery() time.Duration { return d.OutputsEvery.or(time.Second) }

func (c *Config) checkNTCIP(names map[string]bool) error {
	for i := range c.NTCIP {
		d := &c.NTCIP[i]
		where := fmt.Sprintf("ntcip[%d] %s", i, d.Name)
		if d.Name == "" || names[d.Name] {
			return fmt.Errorf("%s: each device needs a unique name", where)
		}
		names[d.Name] = true
		if d.Address == "" || d.Token == "" {
			return fmt.Errorf("%s: address and token are required", where)
		}
		switch d.Kind {
		case "sign", "detector", "weather", "signal", "signal-master":
		default:
			return fmt.Errorf("%s: kind must be sign, detector, weather, signal or signal-master", where)
		}
		for _, s := range []*string{&d.Community, &d.WriteCommunity, &d.AuthPassword, &d.PrivPassword} {
			if m := envRef.FindStringSubmatch(*s); m != nil {
				if *s = os.Getenv(m[1]); *s == "" {
					return fmt.Errorf("%s: the environment has no %s", where, m[1])
				}
			}
		}
		if err := d.options().Check(); err != nil {
			return fmt.Errorf("%s: %v", where, err)
		}
		signals := d.Kind == "signal" || d.Kind == "signal-master"
		if d.Writable && d.Kind != "sign" && !signals {
			return fmt.Errorf("%s: writable is for signs and signals", where)
		}
		if d.Slot != 0 && d.Kind != "sign" {
			return fmt.Errorf("%s: slot is for signs", where)
		}
		if d.AllowFlash && (!signals || !d.Writable) {
			return fmt.Errorf("%s: allowFlash is for writable signals", where)
		}
		if d.Slot < 0 || d.Slot > 65535 {
			return fmt.Errorf("%s: slot must be 1 to 65535", where)
		}
		if d.Kind != "detector" && len(d.Zones) > 0 {
			return fmt.Errorf("%s: zones are for detectors", where)
		}
		if d.Kind != "detector" && len(d.Outputs) > 0 {
			return fmt.Errorf("%s: outputs are for detectors", where)
		}
		for _, n := range d.Outputs {
			if n < 1 || n > 255 {
				return fmt.Errorf("%s: outputs are numbered 1 to 255", where)
			}
		}
		for _, z := range d.Zones {
			if z < 1 || z > 255 {
				return fmt.Errorf("%s: zones are numbered 1 to 255", where)
			}
		}
	}
	return nil
}

type ntcipSource struct {
	dev    *NTCIPDevice
	client *ntcip.Client
}

// OpenSign connects to a sign by its name in the config file.
func OpenSign(cfg *Config, name string) (*ntcip.Client, error) {
	for i := range cfg.NTCIP {
		if d := &cfg.NTCIP[i]; d.Name == name && d.Kind == "sign" {
			return ntcip.NewClient(d.options()), nil
		}
	}
	return nil, fmt.Errorf("the config file has no sign named %q", name)
}

func (s *ntcipSource) Kind() string    { return "ntcip " + s.dev.Kind }
func (s *ntcipSource) Name() string    { return s.dev.Name }
func (s *ntcipSource) Address() string { return ntcip.WithPort(s.dev.Address) }
func (s *ntcipSource) Token() string   { return s.dev.Token }
func (s *ntcipSource) Close()          { s.client.Close() }

func (s *ntcipSource) Every() time.Duration {
	switch s.dev.Kind {
	case "signal":
		return s.dev.Every.or(time.Second)
	case "signal-master":
		return s.dev.Every.or(10 * time.Second)
	}
	return s.dev.Every.or(30 * time.Second)
}

func (s *ntcipSource) Read() (map[string]any, []error) {
	switch s.dev.Kind {
	case "sign":
		return s.client.ReadSign()
	case "detector":
		values, errs := s.client.ReadDetector(s.dev.Zones)
		if len(s.dev.Outputs) > 0 {
			outputs, oerrs := s.client.ReadOutputs(s.dev.Outputs)
			if values == nil {
				values = outputs
			} else {
				maps.Copy(values, outputs)
			}
			errs = append(errs, oerrs...)
		}
		return values, errs
	case "signal":
		return s.client.ReadSignal()
	case "signal-master":
		return s.client.ReadMaster()
	}
	return s.client.ReadWeather()
}

func (s *ntcipSource) OutputsEvery() time.Duration {
	if len(s.dev.Outputs) == 0 {
		return 0
	}
	return s.dev.outputsEvery()
}

func (s *ntcipSource) ReadOutputs() (map[string]any, []error) {
	return s.client.ReadOutputs(s.dev.Outputs)
}

// Describe says what a sign can show, for the form that messages are
// written in, or how an intersection is programmed.
func (s *ntcipSource) Describe() (map[string]any, error) {
	if s.dev.Kind == "signal" {
		info := s.client.SignalAttributes()
		if info == nil {
			return nil, nil
		}
		return map[string]any{"signal": struct {
			*ntcip.SignalInfo
			Writable   bool `json:"writable"`
			AllowFlash bool `json:"allowFlash"`
		}{info, s.dev.Writable, s.dev.AllowFlash}}, nil
	}
	if s.dev.Kind == "signal-master" {
		info := s.client.MasterAttributes()
		if info == nil {
			return nil, nil
		}
		return map[string]any{"signalMaster": struct {
			*ntcip.MasterInfo
			Writable   bool `json:"writable"`
			AllowFlash bool `json:"allowFlash"`
		}{info, s.dev.Writable, s.dev.AllowFlash}}, nil
	}
	if s.dev.Kind != "sign" {
		return nil, nil
	}
	out, err := s.client.SignAttributes()
	if info, ok := out["sign"].(ntcip.SignInfo); ok {
		out["sign"] = struct {
			ntcip.SignInfo
			Writable bool `json:"writable"`
		}{info, s.dev.Writable}
	}
	return out, err
}

// Write puts a message on a sign, and returns once the sign says it shows
// it. It also stores fonts and graphics there. For a signal controller see
// writeSignal.
func (s *ntcipSource) Write(stream string, value json.RawMessage) error {
	if s.dev.Kind == "signal" || s.dev.Kind == "signal-master" {
		return s.writeSignal(stream, value)
	}
	if s.dev.Kind != "sign" || !slices.Contains([]string{"message", "font", "graphic"}, stream) {
		return fmt.Errorf("%q is not writable on %s", stream, s.dev.Name)
	}
	if !s.dev.Writable {
		return errors.New("this sign is read-only: set writable in the edge node's configuration to allow messages")
	}
	switch stream {
	case "font":
		f, err := ntcip.ParseFont(value)
		if err != nil {
			return err
		}
		return s.client.UploadFont(f)
	case "graphic":
		g, err := ntcip.ParseGraphic(value)
		if err != nil {
			return err
		}
		return s.client.UploadGraphic(g)
	}
	m, err := ntcip.ParseMessage(value)
	if err != nil {
		return err
	}
	return s.client.ShowMessage(m, s.dev.Slot)
}

// writeSignal has a signal controller, or a section of a field master, run a timing plan for a while, or
// passes on a request for priority. Nothing else can be written: no single
// phases, no preempts and no timings.
func (s *ntcipSource) writeSignal(stream string, value json.RawMessage) error {
	master := s.dev.Kind == "signal-master"
	if stream != "pattern" && (stream != "priority" || master) {
		return fmt.Errorf("%q is not writable on %s", stream, s.dev.Name)
	}
	if !s.dev.Writable {
		return errors.New("this signal is read-only: set writable in the edge node's configuration to allow timing plans")
	}
	if stream == "priority" {
		q, err := ntcip.ParsePriority(value)
		if err != nil {
			return err
		}
		return s.client.RequestPriority(q)
	}
	var section int
	var p ntcip.PatternCommand
	var err error
	if master {
		section, p, err = ntcip.ParseSection(value)
	} else {
		p, err = ntcip.ParsePattern(value)
	}
	if err != nil {
		return err
	}
	if p.Pattern == ntcip.PatternFlash && !s.dev.AllowFlash {
		return errors.New("flash is not allowed for this signal: set allowFlash in the edge node's configuration")
	}
	if master {
		return s.client.HoldSection(section, p, s.Every())
	}
	return s.client.HoldPattern(p, s.Every())
}
