package edge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"
)

// With app in the configuration file, the server gets to see what the file
// has, so that people find it in the app and can take it over there. The file
// itself is never changed: it keeps what was taken over, and the edge node
// leaves that part of it alone.

// InFile stands for a password that is in the configuration file. The server
// never gets it: the edge node fills it in, and only for the address that the
// file has it for.
const InFile = "${FILE}"

// FileDevice is a device of the configuration file, as the server sees it.
type FileDevice struct {
	Section string `json:"section"`
	Name    string `json:"name"`
	// Key says which device it is without giving its token away: the hash that
	// the server knows the token by.
	Key  string          `json:"key"`
	Spec json.RawMessage `json:"spec"`
	// Reason is why it can't be set up in the app, and Rules the warning rules
	// of the file that use it.
	Reason string   `json:"reason,omitempty"`
	Rules  []string `json:"rules,omitempty"`

	secrets map[string]string // as they are in the file, by path
}

func tokenKey(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// readDevices describes the devices of a configuration file that has been
// found good.
func (c *Config) readDevices(b []byte) error {
	var file map[string]json.RawMessage
	if err := yaml.Unmarshal(b, &file); err != nil {
		return err
	}
	rules := c.usedByRules()
	for _, section := range Sections {
		for key, list := range file {
			if !strings.EqualFold(key, section) {
				continue
			}
			var devices []map[string]any
			dec := json.NewDecoder(strings.NewReader(string(list)))
			dec.UseNumber()
			if err := dec.Decode(&devices); err != nil {
				return err
			}
			for _, d := range devices {
				f, err := c.fileDevice(section, d)
				if err != nil {
					return err
				}
				f.Rules = rules[f.Name]
				c.file = append(c.file, f)
			}
		}
	}
	return nil
}

func (c *Config) fileDevice(section string, d map[string]any) (FileDevice, error) {
	d, _ = spelled(sectionTypes[section], d).(map[string]any)
	f := FileDevice{Section: section, secrets: map[string]string{}}
	f.Name, _ = d["name"].(string)
	token, _ := d["token"].(string)
	f.Key = tokenKey(token)
	delete(d, "name")
	delete(d, "token")
	for _, k := range []string{"certFile", "keyFile"} {
		if s, _ := d[k].(string); s != "" && filepath.Dir(s) == filepath.Clean(c.certDir()) {
			d[k] = filepath.Base(s)
		}
	}
	spec, err := json.Marshal(d)
	if err != nil {
		return f, err
	}
	if spec, err = EachSecret(spec, func(path, s string) string { f.secrets[path] = s; return InFile }); err != nil {
		return f, err
	}
	hidden := false
	shown, err := eachText(spec, func(key, s string) (string, error) {
		out := hidePasswords(key, s)
		hidden = hidden || out != s
		return out, nil
	})
	if err != nil {
		return f, err
	}
	f.Spec = shown
	if hidden {
		f.Reason = "there is a password in an address or a request"
	} else if err := CheckDevice(section, f.Name, spec); err != nil {
		f.Reason = err.Error()
	}
	return f, nil
}

func (c *Config) certDir() string {
	if c.App != nil && c.App.CertDir != "" {
		return c.App.CertDir
	}
	return filepath.Join(c.DataDir, "certs")
}

// spelled gives settings the names that the app uses. The file may have them
// in other cases. What is empty goes.
func spelled(t reflect.Type, v any) any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, v := range x {
			if v == nil {
				continue
			}
			if t.Kind() == reflect.Map {
				out[k] = spelled(t.Elem(), v)
			}
			if t.Kind() != reflect.Struct {
				continue
			}
			for _, f := range reflect.VisibleFields(t) {
				if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" && f.IsExported() && strings.EqualFold(name, k) {
					out[name] = spelled(f.Type, v)
				}
			}
		}
		return out
	case []any:
		if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
			for i := range x {
				x[i] = spelled(t.Elem(), x[i])
			}
		}
	}
	return v
}

var (
	signInPart = regexp.MustCompile(`(^|//)[^/@\s]*@`)
	secretPart = regexp.MustCompile(`(?i)((?:^|[?&;\s])(?:pass|passwd|password|passwort|pwd|psw|token|access_token|secret|key|api_?key|auth|sig|signature)=)([^&;\s]+)`)
	secretJSON = regexp.MustCompile(`(?i)("(?:pass|passwd|password|pwd|psw|token|access_token|secret|key|api_?key|auth)"\s*:\s*")([^"]+)`)
)

// hidePasswords leaves out what looks like a password inside an address or
// the text of a request.
func hidePasswords(key, s string) string {
	switch key {
	case "url", "onvif", "address", "endpoint":
		s = signInPart.ReplaceAllString(s, "$1***@")
	case "body":
	default:
		return s
	}
	for _, re := range []*regexp.Regexp{secretPart, secretJSON} {
		s = re.ReplaceAllStringFunc(s, func(m string) string {
			part := re.FindStringSubmatch(m)
			if envRef.MatchString(part[2]) {
				return m
			}
			return part[1] + "***"
		})
	}
	return s
}

// usedByRules has the names of the rules that use each device. Rules run in
// the edge node with the devices of the file, so those stay there.
func (c *Config) usedByRules() map[string][]string {
	out := map[string][]string{}
	add := func(name string, rule any) {
		b, _ := json.Marshal(rule)
		var v map[string]any
		_ = json.Unmarshal(b, &v)
		delete(v, "name")
		b, _ = json.Marshal(v)
		_, _ = eachText(b, func(_, s string) (string, error) {
			if !slices.Contains(out[s], name) {
				out[s] = append(out[s], name)
			}
			return s, nil
		})
	}
	for _, r := range c.QueueWarnings {
		add(r.Name, r)
	}
	for _, r := range c.StoppedVehicles {
		add(r.Name, r)
	}
	for _, r := range c.WrongWay {
		add(r.Name, r)
	}
	for _, r := range c.WindWarnings {
		add(r.Name, r)
	}
	return out
}

// rulesOf names the rules that use a device of the file: as the file says, or
// by the settings that a wind warning was given in the app.
func (c *Config) rulesOf(f *FileDevice) []string {
	out := slices.Clone(f.Rules)
	if c.windUses != nil {
		for _, r := range c.windUses()[f.Name] {
			if !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
	}
	return out
}

// UsedBy says which rules use something.
func UsedBy(rules []string) string {
	if n := len(rules) - 1; n > 0 {
		return "the rules " + strings.Join(rules[:n], ", ") + " and " + rules[n] + " use it"
	}
	return "the rule " + strings.Join(rules, "") + " uses it"
}

func (c *Config) byKey(key string) *FileDevice {
	for i := range c.file {
		if c.file[i].Key == key && key != "" {
			return &c.file[i]
		}
	}
	return nil
}

// CheckInFile checks that passwords of the configuration file are only used
// for what the file has them for. file is nil if the device is not in it.
func CheckInFile(section string, spec json.RawMessage, file *FileDevice) error {
	var asked []string
	if _, err := EachSecret(spec, func(path, s string) string {
		if s == InFile {
			asked = append(asked, path)
		}
		return s
	}); err != nil || len(asked) == 0 {
		return err
	}
	slices.Sort(asked)
	again := func(why string) error { return fmt.Errorf("type %s again: %s", asked[0], why) }
	if file == nil || file.Section != section {
		return again("there is no such password in the configuration file of the edge node")
	}
	has := map[string]bool{}
	if _, err := EachSecret(file.Spec, func(path, s string) string { has[path] = s == InFile; return s }); err != nil {
		return err
	}
	for _, p := range asked {
		if !has[p] {
			return fmt.Errorf("type %s again: there is no such password in the configuration file of the edge node", p)
		}
	}
	known := Destinations(file.Spec)
	for _, d := range Destinations(spec) {
		if !slices.Contains(known, d) {
			return again("the one in the configuration file is only used for the address it has there")
		}
	}
	return nil
}

// fromFile puts the passwords of the file in.
func (f *FileDevice) fromFile(spec json.RawMessage) (json.RawMessage, error) {
	var failed error
	out, err := EachSecret(spec, func(path, s string) string {
		if s != InFile {
			return s
		}
		if f == nil {
			failed = errors.New("a password that was in the configuration file is not there any more")
			return ""
		}
		v := f.secrets[path]
		if f.Section == "beacons" { // these may have variables inside a text
			if err := expandEnv(&v); err != nil {
				failed = err
			}
		} else if m := envRef.FindStringSubmatch(v); m != nil {
			v = os.Getenv(m[1])
		}
		return v
	})
	return out, errors.Join(err, failed)
}
