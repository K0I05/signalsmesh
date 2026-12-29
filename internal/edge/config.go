// Package edge is the SignalsMesh edge node: it reads local equipment
// (PLCs, Modbus TCP, DNP3, OPC UA, BACnet/IP and NTCIP), accepts readings from local devices, buffers
// everything on disk while the server is unreachable, forwards it in order
// when the link comes back, and carries out write commands from the server.
package edge

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/gopcua/opcua/ua"

	"github.com/K0I05/signalsmesh/internal/bacnet"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/modbus"
)

// Config is smedge's YAML file.
type Config struct {
	// Server is the SignalsMesh base URL, like https://iot.example.com.
	Server string `json:"server"`
	// DataDir holds the buffer. Default ./smedge-data.
	DataDir string `json:"dataDir"`
	// MaxBufferMB caps the buffer; past it the oldest data is dropped. Default 512.
	MaxBufferMB int `json:"maxBufferMB"`
	// ForwardEvery is how often buffered data is sent. Default 5s.
	ForwardEvery Duration `json:"forwardEvery"`
	// CommandsEvery is how often the server is asked for write commands. Default 5s.
	CommandsEvery Duration `json:"commandsEvery"`
	// Listen, if set, serves local ingest (POST /api/v1/ingest with a device
	// token, same as the server) and GET /status. Use a LAN address.
	Listen string `json:"listen"`
	// Token, if set, is a device token for the edge node itself; it reports
	// edge.backlog_bytes and edge.forward_errors.
	Token string `json:"token"`
	// App, if there, has the edge node also read the devices that are set up
	// for it in the web app. It needs Token.
	App     *AppSettings `json:"app"`
	fromApp bool         // these are those devices
	file    []FileDevice // with App: the devices of the file, as the app shows them
	// Modbus lists the Modbus TCP devices to poll.
	Modbus []ModbusDevice `json:"modbus"`
	// PLC lists the PLCs to read in their maker's own protocol.
	PLC []PLCDevice `json:"plc"`
	// DNP3 lists the RTUs and relays to read over DNP3.
	DNP3 []DNP3Device `json:"dnp3"`
	// OPCUA lists the OPC UA servers to read.
	OPCUA []OPCUADevice `json:"opcua"`
	// BACnet lists the BACnet/IP devices to read.
	BACnet []BACnetDevice `json:"bacnet"`
	// NTCIP lists the message signs, vehicle detectors, traffic counters,
	// ramp meters, road weather stations, lighting controllers and roadside
	// units to read.
	NTCIP []NTCIPDevice `json:"ntcip"`
	// QueueWarnings, StoppedVehicles and WrongWay list rules that put
	// warnings on message signs, run by the edge node itself.
	QueueWarnings   []QueueWarning   `json:"queueWarnings"`
	StoppedVehicles []StoppedVehicle `json:"stoppedVehicles"`
	WrongWay        []WrongWay       `json:"wrongWay"`
	// WindWarnings show the gusts of weather stations on signs and flash
	// beacons in high wind.
	WindWarnings []WindWarning              `json:"windWarnings"`
	windFile     []WindWarning              // as written, without defaults
	windTaken    map[string]string          // signs of the other rules, and which rule
	windUses     func() map[string][]string // devices of the wind warnings as they run, and which rules
	// Beacons lists flashing beacons that are switched with HTTP requests.
	Beacons []Beacon `json:"beacons"`
	// Sensors lists instruments that send text over a serial line.
	Sensors []Sensor `json:"sensors"`
	// Cameras lists network cameras to take pictures with.
	Cameras []Camera `json:"cameras"`
	// MaxImageBufferMB caps the pictures waiting to be sent. Default 512.
	MaxImageBufferMB int `json:"maxImageBufferMB"`
}

// OPCUADevice is one OPC UA server (or part of one) mapped to one
// SignalsMesh device.
type OPCUADevice struct {
	Name     string   `json:"name"`
	Endpoint string   `json:"endpoint"` // opc.tcp://host:4840/path
	Token    string   `json:"token"`
	Every    Duration `json:"every"` // default 10s
	// Security is none (default), sign or encrypt. sign and encrypt need
	// certFile and keyFile (the edge node's own certificate, which the
	// server must trust).
	Security string `json:"security"`
	Policy   string `json:"policy"` // default Basic256Sha256
	CertFile string `json:"certFile"`
	KeyFile  string `json:"keyFile"`
	Username string `json:"username"`
	// Password may be written as ${ENV_NAME} to read it from the environment.
	Password string `json:"password"`
	// Subscribe has the server report changes as they happen (an OPC UA
	// subscription) instead of being read every "every".
	Subscribe bool `json:"subscribe"`
	// PublishInterval is how often the server sends changes when
	// subscribed. Default 1s.
	PublishInterval Duration     `json:"publishInterval"`
	Points          []OPCUAPoint `json:"points"`
}

// OPCUAPoint maps one node's value to a stream.
type OPCUAPoint struct {
	Stream   string  `json:"stream"`
	Node     string  `json:"node"` // like ns=2;s=Boiler1.Temperature or ns=3;i=1001
	Scale    float64 `json:"scale"`
	Offset   float64 `json:"offset"`
	Writable bool    `json:"writable"`
	Limits
	Measure
	// Deadband skips changes smaller than this (in the stream's units)
	// when subscribed.
	Deadband float64 `json:"deadband"`

	node *ua.NodeID
}

// BACnetDevice is one BACnet device mapped to one SignalsMesh device.
type BACnetDevice struct {
	Name    string `json:"name"`
	Address string `json:"address"` // host or host:port (default 47808)
	// Network and MAC reach a device behind a BACnet router (an MS/TP
	// controller, say): the remote network number and the device's MAC
	// address there, in hex ("0a" for MS/TP station 10).
	Network int           `json:"network"`
	MAC     string        `json:"mac"`
	Token   string        `json:"token"`
	Every   Duration      `json:"every"`   // default 30s
	Timeout Duration      `json:"timeout"` // per request, default 3s
	Points  []BACnetPoint `json:"points"`
}

// BACnetPoint maps one property to a stream.
type BACnetPoint struct {
	Stream   string  `json:"stream"`
	Object   string  `json:"object"`   // like analog-input:1 or ai:1
	Property string  `json:"property"` // default present-value
	Scale    float64 `json:"scale"`
	Offset   float64 `json:"offset"`
	Writable bool    `json:"writable"`
	Limits
	Measure
	Priority int `json:"priority"` // write priority 1-16, default 16

	object   bacnet.ObjectID
	property uint32
}

// ModbusDevice is one Modbus unit mapped to one SignalsMesh device.
type ModbusDevice struct {
	Name    string        `json:"name"`
	Address string        `json:"address"` // host:port
	Unit    int           `json:"unit"`    // unit (slave) ID, default 1
	Token   string        `json:"token"`   // the SignalsMesh device's token
	Every   Duration      `json:"every"`   // poll interval, default 10s
	Points  []ModbusPoint `json:"points"`
}

// ModbusPoint maps registers or bits to a stream.
type ModbusPoint struct {
	Stream   string  `json:"stream"`
	Table    string  `json:"table"` // holding, input, coil or discrete
	Address  int     `json:"address"`
	Type     string  `json:"type"` // for registers: uint16 (default), int16, uint32, int32, float32, uint64, int64, float64
	WordSwap bool    `json:"wordSwap"`
	Scale    float64 `json:"scale"` // value = raw * scale + offset; scale defaults to 1
	Offset   float64 `json:"offset"`
	Writable bool    `json:"writable"` // the server may set it with a write command
	Limits
	Measure
}

// Duration is a time.Duration written as "10s" in YAML.
type Duration time.Duration

func (d *Duration) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("bad duration %s", b)
	}
	*d = Duration(v)
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// String leaves out what is 0: 5m, not 5m0s.
func (d Duration) String() string {
	s := time.Duration(d).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func (d Duration) or(def time.Duration) time.Duration {
	if d <= 0 {
		return def
	}
	return time.Duration(d)
}

// LoadConfig reads and checks a config file.
func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseConfig(b)
}

// ParseConfig parses and checks YAML (or JSON) config text.
func ParseConfig(b []byte) (*Config, error) {
	var c Config
	if err := yaml.UnmarshalStrict(b, &c); err != nil {
		return nil, err
	}
	if err := c.check(); err != nil {
		return &c, err
	}
	if c.App != nil {
		return &c, c.readDevices(b)
	}
	return &c, nil
}

func (c *Config) check() error {
	u, err := url.Parse(c.Server)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("server must be an http(s) URL")
	}
	c.Server = strings.TrimRight(c.Server, "/")
	if c.DataDir == "" {
		c.DataDir = "smedge-data"
	}
	if c.MaxBufferMB <= 0 {
		c.MaxBufferMB = 512
	}
	if c.MaxImageBufferMB <= 0 {
		c.MaxImageBufferMB = 512
	}
	if c.App != nil && c.Token == "" {
		return errors.New("app needs token, the edge node's own: Edge nodes in the app shows it once")
	}
	names := map[string]bool{}
	if err := c.checkModbus(names); err != nil {
		return err
	}
	if err := c.checkPLC(names); err != nil {
		return err
	}
	if err := c.checkDNP3(names); err != nil {
		return err
	}
	if err := c.checkOPCUA(names); err != nil {
		return err
	}
	if err := c.checkBACnet(names); err != nil {
		return err
	}
	if err := c.checkNTCIP(names); err != nil {
		return err
	}
	if err := c.checkBeacons(names); err != nil {
		return err
	}
	if err := c.checkSensors(names); err != nil {
		return err
	}
	if err := c.checkCameras(names); err != nil {
		return err
	}
	return c.checkRules()
}

// uniqueStream checks a point's stream name.
func uniqueStream(streams map[string]bool, s string) bool {
	if !ingest.ValidStream(s) || streams[s] {
		return false
	}
	streams[s] = true
	return true
}

var nodeForm = regexp.MustCompile(`^(ns=\d+;)?[isgb]=.+$`)

var envRef = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)

func (c *Config) checkOPCUA(names map[string]bool) error {
	for i := range c.OPCUA {
		d := &c.OPCUA[i]
		where := fmt.Sprintf("opcua[%d] %s", i, d.Name)
		if d.Name == "" || names[d.Name] {
			return fmt.Errorf("%s: each device needs a unique name", where)
		}
		names[d.Name] = true
		if !strings.HasPrefix(d.Endpoint, "opc.tcp://") || d.Token == "" {
			return fmt.Errorf("%s: endpoint (opc.tcp://...) and token are required", where)
		}
		if d.Security == "" {
			d.Security = "none"
		}
		if _, ok := securityModes[d.Security]; !ok {
			return fmt.Errorf("%s: security must be none, sign or encrypt", where)
		}
		if d.Policy == "" {
			d.Policy = "Basic256Sha256"
		}
		if d.Security != "none" && (d.CertFile == "" || d.KeyFile == "") {
			return fmt.Errorf("%s: security %s needs certFile and keyFile", where, d.Security)
		}
		if (d.CertFile == "") != (d.KeyFile == "") {
			return fmt.Errorf("%s: give both certFile and keyFile", where)
		}
		if m := envRef.FindStringSubmatch(d.Password); m != nil {
			d.Password = os.Getenv(m[1])
		}
		if len(d.Points) == 0 {
			return fmt.Errorf("%s: no points", where)
		}
		streams := map[string]bool{}
		for j := range d.Points {
			p := &d.Points[j]
			if !uniqueStream(streams, p.Stream) {
				return fmt.Errorf("%s point %s: each point needs a unique, valid stream name", where, p.Stream)
			}
			id, err := ua.ParseNodeID(p.Node)
			if err != nil || !nodeForm.MatchString(p.Node) {
				return fmt.Errorf("%s point %s: bad node id %q", where, p.Stream, p.Node)
			}
			p.node = id
			if err := p.Measure.check(p.Stream, streams, p.Scale != 0 || p.Offset != 0, p.Writable); err != nil {
				return fmt.Errorf("%s point %s: %w", where, p.Stream, err)
			}
			if p.Total != nil && d.Subscribe {
				return fmt.Errorf("%s point %s: a total needs regular readings, so leave out subscribe", where, p.Stream)
			}
			if p.Scale == 0 {
				p.Scale = 1
			}
			if err := p.Limits.check(p.Writable); err != nil {
				return fmt.Errorf("%s point %s: %w", where, p.Stream, err)
			}
			if p.Deadband < 0 {
				return fmt.Errorf("%s point %s: deadband can't be negative", where, p.Stream)
			}
		}
	}
	return nil
}

func (c *Config) checkBACnet(names map[string]bool) error {
	for i := range c.BACnet {
		d := &c.BACnet[i]
		where := fmt.Sprintf("bacnet[%d] %s", i, d.Name)
		if d.Name == "" || names[d.Name] {
			return fmt.Errorf("%s: each device needs a unique name", where)
		}
		names[d.Name] = true
		if d.Address == "" || d.Token == "" {
			return fmt.Errorf("%s: address and token are required", where)
		}
		if d.Network < 0 || d.Network > 65534 {
			return fmt.Errorf("%s: network must be 1 to 65534", where)
		}
		if d.Network > 0 {
			if mac, err := hex.DecodeString(d.MAC); err != nil || len(mac) == 0 || len(mac) > 7 {
				return fmt.Errorf("%s: a routed device needs its mac in hex, like 0a", where)
			}
		} else if d.MAC != "" {
			return fmt.Errorf("%s: mac only applies with network", where)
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
			o, err := bacnet.ParseObject(p.Object)
			if err != nil {
				return fmt.Errorf("%s: %v", pw, err)
			}
			prop, err := bacnet.ParseProperty(p.Property)
			if err != nil {
				return fmt.Errorf("%s: %v", pw, err)
			}
			p.object, p.property = o, prop
			if err := p.Measure.check(p.Stream, streams, p.Scale != 0 || p.Offset != 0, p.Writable); err != nil {
				return fmt.Errorf("%s: %w", pw, err)
			}
			if p.Scale == 0 {
				p.Scale = 1
			}
			if err := p.Limits.check(p.Writable); err != nil {
				return fmt.Errorf("%s: %w", pw, err)
			}
			if p.Priority == 0 {
				p.Priority = 16
			}
			if p.Priority < 1 || p.Priority > 16 {
				return fmt.Errorf("%s: priority must be 1 to 16", pw)
			}
		}
	}
	return nil
}

func (c *Config) checkModbus(names map[string]bool) error {
	for i := range c.Modbus {
		d := &c.Modbus[i]
		where := fmt.Sprintf("modbus[%d] %s", i, d.Name)
		if d.Name == "" || names[d.Name] {
			return fmt.Errorf("%s: each Modbus device needs a unique name", where)
		}
		names[d.Name] = true
		if d.Address == "" || d.Token == "" {
			return fmt.Errorf("%s: address and token are required", where)
		}
		if d.Unit == 0 {
			d.Unit = 1
		}
		if d.Unit < 0 || d.Unit > 255 {
			return fmt.Errorf("%s: unit must be 0 to 255", where)
		}
		if len(d.Points) == 0 {
			return fmt.Errorf("%s: no points", where)
		}
		streams := map[string]bool{}
		for j := range d.Points {
			p := &d.Points[j]
			pw := fmt.Sprintf("%s point %s", where, p.Stream)
			if !ingest.ValidStream(p.Stream) || streams[p.Stream] {
				return fmt.Errorf("%s: each point needs a unique, valid stream name", pw)
			}
			streams[p.Stream] = true
			if p.Address < 0 || p.Address > 65535 {
				return fmt.Errorf("%s: address must be 0 to 65535", pw)
			}
			switch p.Table {
			case "holding", "input":
				if p.Type == "" {
					p.Type = "uint16"
				}
				if modbus.Registers(p.Type) == 0 {
					return fmt.Errorf("%s: unknown type %q", pw, p.Type)
				}
				if p.Address+modbus.Registers(p.Type) > 65536 {
					return fmt.Errorf("%s: runs past register 65535", pw)
				}
			case "coil", "discrete":
				if p.Type != "" && p.Type != "bool" {
					return fmt.Errorf("%s: coils and discrete inputs are bool", pw)
				}
				p.Type = "bool"
			default:
				return fmt.Errorf("%s: table must be holding, input, coil or discrete", pw)
			}
			if err := p.Measure.check(p.Stream, streams, p.Scale != 0 || p.Offset != 0, p.Writable); err != nil {
				return fmt.Errorf("%s: %w", pw, err)
			}
			if p.Scale == 0 {
				p.Scale = 1
			}
			if err := p.Limits.check(p.Writable); err != nil {
				return fmt.Errorf("%s: %w", pw, err)
			}
			if p.Writable && p.Table != "holding" && p.Table != "coil" {
				return fmt.Errorf("%s: only holding registers and coils can be written", pw)
			}
		}
	}
	return nil
}
