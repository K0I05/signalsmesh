package edge

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Devices can be set up in the web app instead of in the configuration file.
// The server checks such a setup with CheckDevice before it takes it, and the
// edge node checks it again, because only that knows its own computer.

// Sections are the parts of the configuration file whose devices can be set
// up in the app.
var Sections = []string{"modbus", "plc", "dnp3", "opcua", "bacnet", "ntcip", "sensors", "beacons", "cameras"}

var sectionTypes = map[string]reflect.Type{
	"modbus": reflect.TypeFor[ModbusDevice](), "plc": reflect.TypeFor[PLCDevice](), "dnp3": reflect.TypeFor[DNP3Device](),
	"opcua": reflect.TypeFor[OPCUADevice](), "bacnet": reflect.TypeFor[BACnetDevice](), "ntcip": reflect.TypeFor[NTCIPDevice](),
	"sensors": reflect.TypeFor[Sensor](), "beacons": reflect.TypeFor[Beacon](), "cameras": reflect.TypeFor[Camera](),
}

const (
	// EnvPrefix starts the names of the environment variables that a setup
	// from the app may use. Others are nobody's business there.
	EnvPrefix = "SMEDGE_"

	maxPoints    = 2000
	shortestTime = 100 * time.Millisecond
	longestTime  = 7 * 24 * time.Hour
)

// AppSettings are for devices that are set up in the web app.
type AppSettings struct {
	// AllowWrites lets those devices be written to, where their setup says so.
	// It is only decided here, on the edge node's own computer.
	AllowWrites bool `json:"allowWrites"`
	// CertDir holds the certificates that their setup may name. Default certs
	// in dataDir.
	CertDir string `json:"certDir"`
}

// SetupDevice is a device as the server hands it to the edge node.
type SetupDevice struct {
	ID      string          `json:"id"` // of the SignalsMesh device
	Section string          `json:"section"`
	Name    string          `json:"name"`
	Spec    json.RawMessage `json:"spec"`            // as in the configuration file, without name and token
	Error   string          `json:"error,omitempty"` // why the server can't give its settings
	File    string          `json:"file,omitempty"`  // the key of the device of the file that it was taken over from
}

// standIn is used for a text that only the edge node knows. SNMPv3 takes no
// password that is shorter.
const standIn = "xxxxxxxx"

// CheckDevice checks the setup of a device without the edge node's own
// environment. Messages are for the person who wrote it.
func CheckDevice(section, name string, spec json.RawMessage) error {
	// The environment is the edge node's. It says itself when something is
	// missing there.
	filled, err := eachText(spec, func(_ string, s string) (string, error) { return envInside.ReplaceAllString(s, standIn), nil })
	if err != nil {
		return err
	}
	if err := checkSetup(section, spec); err != nil {
		return err
	}
	_, err = oneDevice(&Config{Server: "http://server"}, section, name, "token", filled)
	return err
}

// Writable names what the server may write to on a device, by its setup.
func Writable(section, name string, spec json.RawMessage) []string {
	filled, _ := eachText(spec, func(_ string, s string) (string, error) { return envInside.ReplaceAllString(s, standIn), nil })
	c, err := oneDevice(&Config{Server: "http://server"}, section, name, "token", filled)
	if err != nil {
		return nil
	}
	return c.lock()
}

// checkSetup checks what the configuration file is free to do and the app is
// not.
func checkSetup(section string, spec json.RawMessage) error {
	t := sectionTypes[section]
	if t == nil {
		return fmt.Errorf("protocol must be one of %s", strings.Join(Sections, ", "))
	}
	var v map[string]any
	if err := json.Unmarshal(spec, &v); err != nil || v == nil {
		return errors.New("the settings must be an object")
	}
	for _, k := range []string{"name", "token"} {
		if _, ok := v[k]; ok {
			return fmt.Errorf("leave out %s: the app fills it in", k)
		}
	}
	if err := checkKeys(t, v, ""); err != nil {
		return err
	}
	if p, _ := v["points"].([]any); len(p) > maxPoints {
		return fmt.Errorf("a device has at most %d points", maxPoints)
	}
	// Only passwords can be in the file. A header has any name, so ask by path.
	bare, err := EachSecret(spec, func(_, s string) string {
		if s == InFile {
			return "x"
		}
		return s
	})
	if err != nil {
		return err
	}
	_, err = eachText(bare, func(key, s string) (string, error) {
		if strings.Contains(s, "\x00") {
			return "", fmt.Errorf("%s has a character that can't be used", key)
		}
		for _, m := range envInside.FindAllStringSubmatch(s, -1) {
			if !strings.HasPrefix(m[1], EnvPrefix) {
				return "", fmt.Errorf("${%s}: only names that start with %s can be used here", m[1], EnvPrefix)
			}
		}
		switch key {
		case "certFile", "keyFile":
			if s != "" && !plainFile.MatchString(s) {
				return "", fmt.Errorf("%s is the name of a file in the folder for certificates on the edge node, without a path", key)
			}
		case "url", "onvif":
			if u, err := url.Parse(s); err == nil && u.User != nil || key == "onvif" && strings.Contains(s, "@") {
				return "", errors.New("give username and password on their own, not in the address")
			}
		}
		return s, nil
	})
	return err
}

var plainFile = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_. -]*$`)

var durationType = reflect.TypeFor[Duration]()

// checkKeys refuses keys that t does not have in exactly that spelling: the
// decoder would take others, such as Password, and they would pass by what
// looks for password. It keeps durations within reason too.
func checkKeys(t reflect.Type, v any, at string) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == durationType {
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf(`%s must be a time such as "10s"`, at)
		}
		if d, err := time.ParseDuration(s); err != nil {
			return fmt.Errorf(`%s must be a time such as "10s"`, at)
		} else if d < shortestTime || d > longestTime {
			return fmt.Errorf("%s must be %s to %s", at, Duration(shortestTime), Duration(longestTime))
		}
		return nil
	}
	switch x := v.(type) {
	case map[string]any:
		if t.Kind() == reflect.Map {
			for k, v := range x {
				if err := checkKeys(t.Elem(), v, under(at, k)); err != nil {
					return err
				}
			}
			return nil
		}
		if t.Kind() != reflect.Struct {
			return fmt.Errorf("%s can't be an object", at)
		}
		fields := map[string]reflect.Type{}
		for _, f := range reflect.VisibleFields(t) {
			if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" && name != "-" && f.IsExported() {
				fields[name] = f.Type
			}
		}
		for k, v := range x {
			f, ok := fields[k]
			if !ok {
				return fmt.Errorf("there is no setting %s", under(at, k))
			}
			if v == nil {
				continue
			}
			if err := checkKeys(f, v, under(at, k)); err != nil {
				return err
			}
		}
	case []any:
		if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
			for i, v := range x {
				if err := checkKeys(t.Elem(), v, fmt.Sprintf("%s[%d]", at, i+1)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func under(at, k string) string {
	if at == "" {
		return k
	}
	return at + "." + k
}

// eachText runs fn over every text in a JSON document, with the key that it
// is under, and returns the document with what fn made of them.
func eachText(doc json.RawMessage, fn func(key, s string) (string, error)) (json.RawMessage, error) {
	dec := json.NewDecoder(strings.NewReader(string(doc)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, errors.New("the settings are not valid JSON")
	}
	var walk func(key string, v any) (any, error)
	walk = func(key string, v any) (any, error) {
		var err error
		switch x := v.(type) {
		case string:
			return fn(key, x)
		case map[string]any:
			for k := range x {
				if x[k], err = walk(k, x[k]); err != nil {
					return nil, err
				}
			}
		case []any:
			for i := range x {
				if x[i], err = walk(key, x[i]); err != nil {
					return nil, err
				}
			}
		}
		return v, nil
	}
	v, err := walk("", v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

var secretKeys = []string{"password", "community", "writeCommunity", "authPassword", "privPassword", "ftpPassword"}

// EachSecret runs fn over the passwords in a setup, by where they are, and
// returns the setup with what fn made of them.
func EachSecret(spec json.RawMessage, fn func(path, s string) string) (json.RawMessage, error) {
	var v map[string]any
	dec := json.NewDecoder(strings.NewReader(string(spec)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, errors.New("the settings must be an object")
	}
	var walk func(at string, v map[string]any, all bool)
	walk = func(at string, m map[string]any, all bool) {
		for k, v := range m {
			switch x := v.(type) {
			case string:
				if x != "" && (all || slices.Contains(secretKeys, k)) {
					m[k] = fn(under(at, k), x)
				}
			case map[string]any:
				walk(under(at, k), x, k == "headers")
			}
		}
	}
	walk("", v, false)
	return json.Marshal(v)
}

// Destinations are the hosts that a setup connects to, and so sends its
// passwords to.
func Destinations(spec json.RawMessage) []string {
	var out []string
	_, _ = eachText(spec, func(key, s string) (string, error) {
		switch key {
		case "address", "endpoint", "onvif", "url":
			if u, err := url.Parse(s); err == nil && u.Host != "" {
				s = u.Host
			}
			out = append(out, s)
		}
		return s, nil
	})
	slices.Sort(out)
	return slices.Compact(out)
}

// oneDevice makes the configuration of one device, with the general settings
// of base.
func oneDevice(base *Config, section, name, token string, spec json.RawMessage) (*Config, error) {
	var d map[string]json.RawMessage
	if err := json.Unmarshal(spec, &d); err != nil || d == nil {
		return nil, errors.New("the settings must be an object")
	}
	d["name"], _ = json.Marshal(name)
	d["token"], _ = json.Marshal(token)
	b, err := json.Marshal(map[string]any{"server": base.Server, "dataDir": base.DataDir, section: []any{d}})
	if err != nil {
		return nil, err
	}
	c, err := ParseConfig(b)
	if err != nil {
		// It says "plc[0] tank-1 point level: ..." for the file.
		text := strings.TrimPrefix(err.Error(), fmt.Sprintf("%s[0] %s", section, name))
		return nil, errors.New(strings.TrimLeft(text, ": "))
	}
	return c, nil
}

// build makes the configuration of all devices that can be used, and says
// what is wrong with the others, by their ID. One that is wrong does not keep
// the rest from working.
func (c *Config) build(devices []SetupDevice) (*Config, map[string]string) {
	out := &Config{Server: c.Server, DataDir: filepath.Join(c.DataDir, "app"), MaxBufferMB: c.MaxBufferMB, MaxImageBufferMB: c.MaxImageBufferMB,
		ForwardEvery: c.ForwardEvery, CommandsEvery: c.CommandsEvery, fromApp: true}
	problems, names := map[string]string{}, map[string]bool{}
	for _, d := range devices {
		one, err := c.device(d)
		if err == nil && names[d.Name] {
			err = errors.New("another device has the same name")
		}
		if err != nil {
			problems[d.ID] = err.Error()
			continue
		}
		names[d.Name] = true
		out.Modbus = append(out.Modbus, one.Modbus...)
		out.PLC = append(out.PLC, one.PLC...)
		out.DNP3 = append(out.DNP3, one.DNP3...)
		out.OPCUA = append(out.OPCUA, one.OPCUA...)
		out.BACnet = append(out.BACnet, one.BACnet...)
		out.NTCIP = append(out.NTCIP, one.NTCIP...)
		out.Sensors = append(out.Sensors, one.Sensors...)
		out.Beacons = append(out.Beacons, one.Beacons...)
		out.Cameras = append(out.Cameras, one.Cameras...)
	}
	return out, problems
}

// device makes the configuration of one device from the app.
func (c *Config) device(d SetupDevice) (*Config, error) {
	if d.Error != "" {
		return nil, errors.New(d.Error)
	}
	if err := checkSetup(d.Section, d.Spec); err != nil {
		return nil, err
	}
	var file *FileDevice
	if d.File != "" {
		if file = c.byKey(d.File); file != nil {
			if rules := c.rulesOf(file); len(rules) > 0 {
				return nil, fmt.Errorf("%s in the configuration file, so it is still read as the file says", UsedBy(rules))
			}
		}
	}
	if err := CheckInFile(d.Section, d.Spec, file); err != nil {
		return nil, err
	}
	dir := c.certDir()
	spec, err := eachText(d.Spec, func(key, s string) (string, error) {
		if (key == "certFile" || key == "keyFile") && s != "" {
			return filepath.Join(dir, s), nil
		}
		if s == InFile {
			return s, nil
		}
		err := expandEnv(&s)
		return s, err
	})
	if err != nil {
		return nil, err
	}
	if spec, err = file.fromFile(spec); err != nil {
		return nil, err
	}
	one, err := oneDevice(&Config{Server: c.Server, DataDir: c.DataDir}, d.Section, d.Name, deviceToken(c.Token, d.ID), spec)
	if err != nil {
		return nil, err
	}
	if !c.App.AllowWrites {
		one.lock()
		for i := range one.DNP3 {
			one.DNP3[i].SetClock = new(bool) // that is writing too
		}
	}
	return one, nil
}

// lock makes everything read-only, and names what was not.
func (c *Config) lock() []string {
	var had []string
	shut := func(writable *bool, what string) {
		if *writable {
			had = append(had, what)
		}
		*writable = false
	}
	for i := range c.Modbus {
		for j := range c.Modbus[i].Points {
			shut(&c.Modbus[i].Points[j].Writable, c.Modbus[i].Points[j].Stream)
		}
	}
	for i := range c.PLC {
		for j := range c.PLC[i].Points {
			shut(&c.PLC[i].Points[j].Writable, c.PLC[i].Points[j].Stream)
		}
	}
	for i := range c.DNP3 {
		for j := range c.DNP3[i].Points {
			shut(&c.DNP3[i].Points[j].Writable, c.DNP3[i].Points[j].Stream)
		}
	}
	for i := range c.OPCUA {
		for j := range c.OPCUA[i].Points {
			shut(&c.OPCUA[i].Points[j].Writable, c.OPCUA[i].Points[j].Stream)
		}
	}
	for i := range c.BACnet {
		for j := range c.BACnet[i].Points {
			shut(&c.BACnet[i].Points[j].Writable, c.BACnet[i].Points[j].Stream)
		}
	}
	for i := range c.NTCIP {
		shut(&c.NTCIP[i].Writable, c.NTCIP[i].Kind)
		c.NTCIP[i].AllowFlash = false
	}
	for i := range c.Beacons {
		shut(&c.Beacons[i].Writable, beaconStream)
	}
	return had
}

// tokenJoin stands between the edge node's own token and the ID of a device
// that it reads for the app. Tokens have no such character.
const tokenJoin = "~"

// deviceToken signs in as a device that was set up in the app: with the edge
// node's own token, so that there is only one to look after.
func deviceToken(node, id string) string { return node + tokenJoin + id }

// IsReference reports whether a text only names a variable of the edge node.
func IsReference(s string) bool { return envRef.MatchString(s) }
