package edge

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/K0I05/signalsmesh/internal/ntcip"
)

// NTCIPDevice is one roadside device that speaks NTCIP, mapped to one
// SignalsMesh device. The standard says what such a device holds, so there
// are no points to list: kind decides which streams it reports.
type NTCIPDevice struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`    // sign (NTCIP 1203), detector (1209), weather (1204), counter (1206), ramp (1207), lighting (1213), rsu (1218), signal (1202) or signal-master (1210)
	Address string `json:"address"` // host or host:port (default 161)
	Token   string `json:"token"`
	// Every is how often it is read. Default 30s, for lighting 60s, for a
	// counter 5m, for signals 1s and for their masters 10s. Read
	// detectors at least once per sample period, or samples are missed.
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
	// Luminaires limits a lighting controller's streams to these lights.
	// Default all. Counts and faults are always about all of them.
	Luminaires []int `json:"luminaires"`
	// Outputs are the detector's outputs to read, every OutputsEvery (1s).
	// An output must stay on for longer than that to be seen.
	Outputs      []int    `json:"outputs"`
	OutputsEvery Duration `json:"outputsEvery"`
	// Events keeps a log of a signal's lights and detectors for the charts
	// of signal performance, by reading them every EventsEvery (200ms).
	Events      bool     `json:"events"`
	EventsEvery Duration `json:"eventsEvery"`
	// Writable lets the server put messages on a sign, with a write command
	// on the stream message, and fonts and graphics, with one on font or
	// graphic. On a weather station it lets the server run the road sprayer,
	// with one on sprayer_mode (off, manual or automatic) or spray (true). It
	// lets it switch and dim lights, with one on lights or a stream such as
	// zone1.on, and command a roadside unit, with one on mode, reboot or a
	// stream such as radio1.enabled. On a ramp meter it allows commands on
	// the stream meter. On a signal controller it allows the stream pattern,
	// a timing plan to run for a while, and priority, a request for a green;
	// on a field master pattern, for one of its sections.
	Writable bool `json:"writable"`
	// AllowFlash lets the server put a writable signal in flash too.
	AllowFlash bool `json:"allowFlash"`
	// Slot is the changeable message number on the sign that messages are
	// stored in; what is there is overwritten. Default the sign's last one,
	// if it is free.
	Slot int `json:"slot"`
	// The FTP server that a counter gives its data files out on: a user
	// (default anonymous), a password, which may be ${ENV_NAME}, and a port
	// (default 21).
	FTPUsername string `json:"ftpUsername"`
	FTPPassword string `json:"ftpPassword"`
	FTPPort     int    `json:"ftpPort"`
}

func (d *NTCIPDevice) files() ntcip.FileAccess {
	host, _, _ := net.SplitHostPort(ntcip.WithPort(d.Address))
	return ntcip.FileAccess{Address: net.JoinHostPort(host, strconv.Itoa(cmp.Or(d.FTPPort, 21))), Username: d.FTPUsername, Password: d.FTPPassword}
}

func (d *NTCIPDevice) options() ntcip.Options {
	return ntcip.Options{Address: d.Address, Version: d.Version, Community: d.Community, WriteCommunity: d.WriteCommunity,
		Username: d.Username, AuthProtocol: d.AuthProtocol, AuthPassword: d.AuthPassword,
		PrivProtocol: d.PrivProtocol, PrivPassword: d.PrivPassword, Timeout: time.Duration(d.Timeout)}
}

func (d *NTCIPDevice) outputsEvery() time.Duration { return d.OutputsEvery.or(time.Second) }

func (d *NTCIPDevice) eventsEvery() time.Duration { return d.EventsEvery.or(200 * time.Millisecond) }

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
		case "sign", "detector", "weather", "counter", "ramp", "lighting", "rsu", "signal", "signal-master":
		default:
			return fmt.Errorf("%s: kind must be sign, detector, weather, counter, ramp, lighting, rsu, signal or signal-master", where)
		}
		for _, s := range []*string{&d.Community, &d.WriteCommunity, &d.AuthPassword, &d.PrivPassword, &d.FTPPassword} {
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
		if d.AllowFlash && (!signals || !d.Writable) {
			return fmt.Errorf("%s: allowFlash is for writable signals", where)
		}
		if d.Kind != "signal" && (d.Events || d.EventsEvery != 0) {
			return fmt.Errorf("%s: events and eventsEvery are for signals", where)
		}
		if every := d.eventsEvery(); every < 100*time.Millisecond || every > time.Second {
			return fmt.Errorf("%s: eventsEvery must be 100ms to 1s", where)
		}
		if d.Kind != "sign" && d.Slot != 0 {
			return fmt.Errorf("%s: slot is for signs", where)
		}
		if (d.Kind == "detector" || d.Kind == "counter") && d.Writable {
			return fmt.Errorf("%s: writable is not for detectors and counters", where)
		}
		if d.Kind != "counter" && (d.FTPUsername != "" || d.FTPPassword != "" || d.FTPPort != 0) {
			return fmt.Errorf("%s: ftpUsername, ftpPassword and ftpPort are for counters", where)
		}
		if d.FTPPort < 0 || d.FTPPort > 65535 {
			return fmt.Errorf("%s: ftpPort must be 1 to 65535", where)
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
		if d.Kind != "lighting" && len(d.Luminaires) > 0 {
			return fmt.Errorf("%s: luminaires are for lighting", where)
		}
		for _, n := range d.Luminaires {
			if n < 1 || n > 65535 {
				return fmt.Errorf("%s: luminaires are numbered 1 to 65535", where)
			}
		}
	}
	return nil
}

type ntcipSource struct {
	dev    *NTCIPDevice
	client *ntcip.Client
	meters *meterHolds // of a ramp meter
}

func newNTCIPSource(d *NTCIPDevice) *ntcipSource {
	c := ntcip.NewClient(d.options())
	return &ntcipSource{dev: d, client: c, meters: &meterHolds{client: c, lanes: map[int]*meterHold{}}}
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

func (s *ntcipSource) Close() {
	s.meters.close()
	s.client.Close()
}

func (s *ntcipSource) Every() time.Duration {
	switch s.dev.Kind {
	case "counter":
		return s.dev.Every.or(5 * time.Minute)
	case "signal":
		return s.dev.Every.or(time.Second)
	case "signal-master":
		return s.dev.Every.or(10 * time.Second)
	case "lighting":
		return s.dev.Every.or(time.Minute)
	}
	return s.dev.Every.or(30 * time.Second)
}

// firstBacklog is how far back the counts of a new counter are taken.
const firstBacklog = 24 * time.Hour

// Backlog reads the data files of a counter.
func (s *ntcipSource) Backlog(state json.RawMessage) ([]Reading, json.RawMessage, bool, []error) {
	if s.dev.Kind != "counter" {
		return nil, nil, false, nil
	}
	var old ntcip.StationState
	json.Unmarshal(state, &old) // a broken one is as good as none
	counts, next, more, errs := s.client.ReadCounts(s.dev.files(), old, firstBacklog)
	var out []Reading
	for _, c := range counts {
		out = append(out, Reading(c))
	}
	b, _ := json.Marshal(next)
	return out, b, more, errs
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
	case "counter":
		return s.client.ReadStation()
	case "ramp":
		values, errs := s.client.ReadRamp()
		return values, append(errs, s.meters.report(values)...)
	case "lighting":
		return s.client.ReadLights(s.dev.Luminaires)
	case "rsu":
		return s.client.ReadRoadside()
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
// written in, or what another device is.
func (s *ntcipSource) Describe() (map[string]any, error) {
	switch s.dev.Kind {
	case "sign":
	case "signal", "signal-master":
		return s.describeSignal()
	case "detector":
		return s.client.DetectorAttributes()
	case "counter":
		return s.client.StationAttributes()
	case "weather":
		out, err := s.client.WeatherAttributes()
		if info, ok := out["station"].(ntcip.WeatherInfo); ok {
			out["station"] = struct {
				ntcip.WeatherInfo
				Writable bool `json:"writable"`
			}{info, s.dev.Writable}
		}
		return out, err
	case "ramp":
		out, err := s.client.RampAttributes()
		if info, ok := out["ramp"].(ntcip.RampInfo); ok {
			out["ramp"] = struct {
				ntcip.RampInfo
				Writable bool `json:"writable"`
			}{info, s.dev.Writable}
		}
		return out, err
	case "lighting":
		out, err := s.client.LightingAttributes()
		if info, ok := out["lighting"].(ntcip.LightingInfo); ok {
			out["lighting"] = struct {
				ntcip.LightingInfo
				Writable bool `json:"writable"`
			}{info, s.dev.Writable}
		}
		return out, err
	case "rsu":
		out, err := s.client.RoadsideAttributes()
		if info, ok := out["rsu"].(ntcip.RoadsideInfo); ok {
			out["rsu"] = struct {
				ntcip.RoadsideInfo
				Writable bool `json:"writable"`
			}{info, s.dev.Writable}
		}
		return out, err
	default:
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
// it. It also stores fonts and graphics there, runs the sprayer of a weather
// station, switches lights and commands ramp meters and roadside units. For
// signals see writeSignal.
func (s *ntcipSource) Write(stream string, value json.RawMessage) error {
	readOnly := errors.New("this device is read-only: set writable in the edge node's configuration to allow commands")
	switch s.dev.Kind {
	case "signal", "signal-master":
		return s.writeSignal(stream, value)
	case "weather":
		if stream == "spray" || stream == "sprayer_mode" {
			return s.writeSprayer(stream, value)
		}
	case "ramp":
		if stream != "meter" {
			break
		}
		if !s.dev.Writable {
			return readOnly
		}
		return s.meters.command(value)
	case "lighting":
		o, err := ntcip.ParseLights(stream, value)
		if err != nil {
			return err
		}
		if !s.dev.Writable {
			return readOnly
		}
		return s.client.SetLights(o)
	case "rsu":
		o, err := ntcip.ParseRoadside(stream, value)
		if err != nil {
			return err
		}
		if !s.dev.Writable {
			return readOnly
		}
		return s.client.CommandRoadside(o)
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

func (s *ntcipSource) writeSprayer(stream string, value json.RawMessage) error {
	if !s.dev.Writable {
		return errors.New("this station is read-only: set writable in the edge node's configuration to allow road treatment")
	}
	if stream == "sprayer_mode" {
		var mode string
		if json.Unmarshal(value, &mode) != nil {
			return errors.New("the mode must be off, manual or automatic")
		}
		return s.client.SetSprayerMode(mode)
	}
	if string(value) != "true" {
		return errors.New("spray takes only true: it stops by itself")
	}
	return s.client.Spray()
}
