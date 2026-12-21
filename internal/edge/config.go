// Package edge is the SignalsMesh edge node: it reads local equipment
// (Modbus TCP today), accepts readings from local devices, buffers
// everything on disk while the server is unreachable, forwards it in order
// when the link comes back, and carries out write commands from the server.
package edge

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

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
	// Modbus lists the Modbus TCP devices to poll.
	Modbus []ModbusDevice `json:"modbus"`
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
	Writable bool    `json:"writable"` // the server may set it with a modbus_write command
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
	return &c, c.check()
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
	names := map[string]bool{}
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
			if p.Scale == 0 {
				p.Scale = 1
			}
			if p.Writable && p.Table != "holding" && p.Table != "coil" {
				return fmt.Errorf("%s: only holding registers and coils can be written", pw)
			}
		}
	}
	return nil
}
