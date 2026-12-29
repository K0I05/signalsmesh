package edge

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ownKeys are the settings that differ between devices of one kind: where a
// device is, and how to sign in to it.
var ownKeys = map[string][]string{
	"modbus":  {"address", "unit"},
	"plc":     {"address"},
	"dnp3":    {"address", "outstation"},
	"opcua":   {"endpoint", "username"},
	"bacnet":  {"address", "network", "mac"},
	"ntcip":   {"address", "username", "ftpUsername"},
	"sensors": {"address", "port", "id"},
	"cameras": {"onvif", "url", "username"},
}

func isOwn(section, key string) bool {
	return key == "name" || key == "token" || key == "headers" || slices.Contains(secretKeys, key) || slices.Contains(ownKeys[section], key)
}

func settings(spec json.RawMessage) (map[string]any, error) {
	var v map[string]any
	dec := json.NewDecoder(strings.NewReader(string(spec)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil || v == nil {
		return nil, errors.New("the settings must be an object")
	}
	return v, nil
}

// Shared leaves of the settings of a device what others of its kind can have
// too: what is read and how, but not its address and passwords.
func Shared(section string, spec json.RawMessage) (json.RawMessage, error) {
	if ownKeys[section] == nil {
		return nil, fmt.Errorf("%s settings can't be shared: each device has its own requests", section)
	}
	v, err := settings(spec)
	if err != nil {
		return nil, err
	}
	for k := range v {
		if isOwn(section, k) {
			delete(v, k)
		}
	}
	return json.Marshal(tidied(v))
}

// WithShared gives a device the shared settings, and keeps what is its own.
func WithShared(section string, own, shared json.RawMessage) (json.RawMessage, error) {
	v, err := settings(own)
	if err != nil {
		return nil, err
	}
	out, err := settings(shared)
	if err != nil {
		return nil, err
	}
	for k, x := range v {
		if isOwn(section, k) {
			out[k] = x
		}
	}
	return json.Marshal(out)
}

// CheckShared checks settings that devices are to share. Only a device has
// all of them, so it fills in what is missing.
func CheckShared(section string, shared json.RawMessage) error {
	v, err := settings(shared)
	if err != nil {
		return err
	}
	fill := map[string]map[string]any{
		"dnp3": {"address": "192.0.2.1", "outstation": 10}, "opcua": {"endpoint": "opc.tcp://192.0.2.1:4840"},
		"cameras": {"onvif": "192.0.2.1"}, "sensors": {"address": "192.0.2.1:4001"}, "plc": {"address": "192.0.2.1:5007"},
	}[section]
	if fill == nil {
		fill = map[string]any{"address": "192.0.2.1"}
	}
	if section == "ntcip" && fmt.Sprint(v["version"]) == "3" {
		fill["username"], fill["authPassword"], fill["privPassword"] = standIn, standIn, standIn
	}
	for k, x := range fill {
		v[k] = x
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return CheckDevice(section, "device", b)
}

// tidied leaves out settings that say nothing, so that two ways to write the
// same are the same.
func tidied(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, y := range x {
			if y = tidied(y); y == nil || y == "" || y == false && !onUnlessSaid[k] {
				delete(x, k)
			} else {
				x[k] = y
			}
		}
	case []any:
		for i := range x {
			x[i] = tidied(x[i])
		}
	}
	return v
}

// onUnlessSaid are the settings that are on when nothing is said, so that
// "false" says something.
var onUnlessSaid = map[string]bool{"events": true, "setClock": true, "snapshots": true, "live": true, "ptz": true}
