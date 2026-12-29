package edge

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"time"
)

// Sensor is one instrument that sends its readings as text over a serial
// line, mapped to one SignalsMesh device.
type Sensor struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"` // cs125
	Token string `json:"token"`
	// Port is a serial port of this computer, like /dev/ttyUSB0 or COM3, with
	// the speed of the line in Baud. Address is that of a converter from
	// serial to the network instead, as host:port. The line has 8 data bits,
	// no parity and 1 stop bit.
	Port    string `json:"port"`
	Baud    int    `json:"baud"` // default 38400
	Address string `json:"address"`
	// ID tells the sensors on one line apart, 0 to 9.
	ID      int      `json:"id"`
	Every   Duration `json:"every"`   // default 30s
	Timeout Duration `json:"timeout"` // default 3s
	// Listen only takes what the sensor sends by itself, and never asks.
	Listen bool `json:"listen"`
}

const kindCS125 = "cs125"

var bauds = []int{1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200}

func (c *Config) checkSensors(names map[string]bool) error {
	used := map[string]lineKey{}
	ids := map[string]bool{}
	for i := range c.Sensors {
		d := &c.Sensors[i]
		where := fmt.Sprintf("sensors[%d] %s", i, d.Name)
		if d.Name == "" || names[d.Name] {
			return fmt.Errorf("%s: each device needs a unique name", where)
		}
		names[d.Name] = true
		if d.Token == "" {
			return fmt.Errorf("%s: token is required", where)
		}
		if d.Kind != kindCS125 {
			return fmt.Errorf("%s: kind must be cs125", where)
		}
		switch {
		case (d.Port == "") == (d.Address == ""):
			return fmt.Errorf("%s: needs port, a serial port of this computer, or address, host:port of a converter", where)
		case d.Port != "" && !serialPort.MatchString(d.Port):
			return fmt.Errorf("%s: port must be like /dev/ttyUSB0, /dev/serial/by-id/... or COM3", where)
		case d.Address != "" && d.Baud != 0:
			return fmt.Errorf("%s: baud only applies with port; the converter has a speed of its own", where)
		}
		if d.Address != "" {
			if host, port, err := net.SplitHostPort(d.Address); err != nil || host == "" || port == "" {
				return fmt.Errorf("%s: address must be host:port", where)
			}
		} else if d.Baud == 0 {
			d.Baud = 38400
		} else if !slices.Contains(bauds, d.Baud) {
			return fmt.Errorf("%s: baud must be one of %v", where, bauds)
		}
		if d.ID < 0 || d.ID > 9 {
			return fmt.Errorf("%s: id must be 0 to 9", where)
		}
		key := lineOf(d.Port, d.Address, d.Baud)
		if before, ok := used[key.at]; ok && before != key {
			return fmt.Errorf("%s: another sensor uses %s at another speed", where, key.at)
		}
		used[key.at] = key
		if id := fmt.Sprint(key.at, " ", d.ID); ids[id] {
			return fmt.Errorf("%s: another sensor on %s has the id %d too", where, key.at, d.ID)
		} else {
			ids[id] = true
		}
	}
	return nil
}

type sensorSource struct {
	dev   *Sensor
	line  *lineConn
	since time.Time // of the last message that was used, or of the start
	quiet time.Time // since when nothing has come
}

func (s *sensorSource) Kind() string { return "sensor " + s.dev.Kind }
func (s *sensorSource) Name() string { return s.dev.Name }
func (s *sensorSource) Address() string {
	if s.dev.Port != "" {
		return s.dev.Port
	}
	return s.dev.Address
}
func (s *sensorSource) Token() string        { return s.dev.Token }
func (s *sensorSource) Every() time.Duration { return s.dev.Every.or(30 * time.Second) }
func (s *sensorSource) Close() {
	if s.line != nil {
		s.line.release()
		s.line = nil
	}
}

// longQuiet is how long a sensor that is only listened to may say nothing.
const longQuiet = 5 * time.Minute

func (s *sensorSource) Read() (map[string]any, []error) {
	fail := func(err error) (map[string]any, []error) {
		return nil, []error{fmt.Errorf("%s: %w", s.dev.Name, err)}
	}
	if s.line == nil {
		l, err := openLine(lineOf(s.dev.Port, s.dev.Address, s.dev.Baud))
		if err != nil {
			return fail(err)
		}
		s.line, s.since = l, time.Now()
		s.quiet = s.since
	}
	question := cs125Poll(s.dev.ID)
	if s.dev.Listen {
		question = ""
	}
	m, err := s.line.get(s.dev.ID, question, s.since, s.dev.Timeout.or(3*time.Second))
	if errors.Is(err, errSilent) {
		if s.dev.Listen && time.Since(s.quiet) < longQuiet {
			return nil, nil // it is not its time yet
		}
		return fail(fmt.Errorf("%w with the ID %d at %s", err, s.dev.ID, s.Address()))
	}
	if err != nil {
		return fail(err)
	}
	s.since, s.quiet = m.at, m.at
	values, err := parseCS125(m.text)
	if err != nil {
		return fail(err)
	}
	return values, nil
}

func (s *sensorSource) Write(string, json.RawMessage) error {
	return fmt.Errorf("%s can only be read", s.dev.Name)
}
