// Package convert turns JSON posted by other systems (The Things Stack,
// ChirpStack, or any webhook) into device samples, using a declarative spec
// instead of code.
package convert

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Spec describes how to read a posted message.
//
// Paths use dots and [n] indexes, like "uplink_message.rx_metadata[0].rssi".
// An empty path means the whole message.
type Spec struct {
	Preset string `json:"preset,omitempty"` // "ttn", "chirpstack", "traccar" or "" (generic)

	Items  string             `json:"items,omitempty"`  // path to an array of messages, for batches
	Device string             `json:"device,omitempty"` // path to the device key
	Match  string             `json:"match,omitempty"`  // "name" (default) or "label:<key>"
	Time   string             `json:"time,omitempty"`   // path to an RFC 3339 or Unix time; default: now
	Values string             `json:"values,omitempty"` // path to an object whose fields become streams
	Fields map[string]string  `json:"fields,omitempty"` // stream -> path, added to (or overriding) values
	Scale  map[string]float64 `json:"scale,omitempty"`  // stream -> what its number is multiplied by, for other units
	Prefix string             `json:"prefix,omitempty"` // put before every stream name from values
	Skip   []string           `json:"skip,omitempty"`   // drop messages with any of these paths present
	Need   string             `json:"need,omitempty"`   // drop messages without this path

	// Event filters ChirpStack-style ?event= query values; empty accepts all.
	Events []string `json:"events,omitempty"`

	CreateDevices bool              `json:"createDevices,omitempty"` // add unknown devices to the integration's workspace
	DeviceType    string            `json:"deviceType,omitempty"`    // device type ID for created devices
	Labels        map[string]string `json:"labels,omitempty"`        // labels for created devices

	// Verify requires a header to equal a workspace secret, like
	// {"header": "X-Webhook-Secret", "secret": "ttn-hook"}.
	Verify *Verify `json:"verify,omitempty"`

	// Remote and App are paths to the other system's own device and
	// application IDs, which downlinks are addressed to.
	Remote string `json:"remote,omitempty"`
	App    string `json:"app,omitempty"`
	// Downlink sends "downlink" commands for the integration's devices
	// back through the other system.
	Downlink *Downlink `json:"downlink,omitempty"`

	// Fetch asks an address for the message again and again, for systems
	// that do not post by themselves.
	Fetch *Fetch `json:"fetch,omitempty"`
}

// FetchMin is how many seconds lie at least between two fetches.
const FetchMin = 60

// Fetch says where to read messages. The address and the headers may name
// workspace secrets as ${secret:NAME}.
type Fetch struct {
	URL     string            `json:"url"`
	Every   int               `json:"every"` // seconds
	Headers map[string]string `json:"headers,omitempty"`
}

func (f *Fetch) check() error {
	u, err := url.Parse(refs.ReplaceAllString(f.URL, "x"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("fetch: url must be an http(s) address")
	}
	if f.Every < FetchMin || f.Every > 86400 {
		return fmt.Errorf("fetch: every is %d to 86400 seconds", FetchMin)
	}
	if len(f.Headers) > 20 {
		return errors.New("fetch: at most 20 headers")
	}
	for k := range f.Headers {
		if !headerName.MatchString(k) {
			return fmt.Errorf("fetch: %q is not the name of a header", k)
		}
	}
	return nil
}

var (
	refs       = regexp.MustCompile(`\$\{secret:[^}]*\}`)
	headerName = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]{1,100}$`)
)

// Downlink says how to send downlinks back.
//
//   - "ttn": The Things Stack webhook downlink API; URL is the cluster
//     address (https://eu1.cloud.thethings.network), Webhook the webhook ID.
//   - "chirpstack": the ChirpStack v4 REST API; URL is the REST API address.
//   - "webhook": POST {"device", "remote", "app", "fPort", "data", "confirmed"}
//     (data in base64) to URL.
//
// Secret names the workspace secret holding the API key, sent as a bearer
// token; it is optional for "webhook".
type Downlink struct {
	Kind    string `json:"kind"`
	URL     string `json:"url"`
	Secret  string `json:"secret,omitempty"`
	Webhook string `json:"webhook,omitempty"`
}

func (d *Downlink) check() error {
	switch d.Kind {
	case "ttn":
		if d.Webhook == "" {
			return errors.New("downlink: ttn needs the webhook ID")
		}
	case "chirpstack", "webhook":
	default:
		return errors.New(`downlink: kind is "ttn", "chirpstack" or "webhook"`)
	}
	u, err := url.Parse(d.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("downlink: url must be an http(s) address")
	}
	if d.Kind != "webhook" && d.Secret == "" {
		return errors.New("downlink: secret (the workspace secret holding the API key) is required")
	}
	return nil
}

// Verify checks a shared secret sent in a header.
type Verify struct {
	Header string `json:"header"`
	Secret string `json:"secret"`
}

// Presets fill in what a known system sends. Fields set on the spec win.
var Presets = map[string]Spec{
	// The Things Stack v3 webhook uplink messages.
	"ttn": {
		Device: "end_device_ids.device_id",
		Time:   "received_at",
		Values: "uplink_message.decoded_payload",
		Need:   "uplink_message",
		Remote: "end_device_ids.device_id",
		App:    "end_device_ids.application_ids.application_id",
		Fields: map[string]string{
			"rssi": "uplink_message.rx_metadata[0].rssi",
			"snr":  "uplink_message.rx_metadata[0].snr",
		},
	},
	// ChirpStack v4 HTTP integration, JSON encoding, "up" events.
	"chirpstack": {
		Device: "deviceInfo.deviceName",
		Time:   "time",
		Values: "object",
		Events: []string{"up"},
		Remote: "deviceInfo.devEui",
		App:    "deviceInfo.applicationId",
		Fields: map[string]string{
			"rssi": "rxInfo[0].rssi",
			"snr":  "rxInfo[0].snr",
		},
	},
	// Traccar, forward.type json: a position and the vehicle it is of.
	"traccar": {
		Device: "device.name",
		Time:   "position.fixTime",
		Need:   "position",
		Fields: map[string]string{
			"latitude":      "position.latitude",
			"longitude":     "position.longitude",
			"altitude":      "position.altitude",
			"speed":         "position.speed", // knots
			"heading":       "position.course",
			"ignition":      "position.attributes.ignition",
			"odometer":      "position.attributes.totalDistance", // m
			"battery_level": "position.attributes.batteryLevel",
		},
		Scale: map[string]float64{"speed": 1.852, "odometer": 0.001},
	},
}

// Resolved returns the spec with its preset applied.
func (s Spec) Resolved() (Spec, error) {
	if s.Preset == "" {
		return s, s.check()
	}
	p, ok := Presets[s.Preset]
	if !ok {
		return s, fmt.Errorf("unknown preset %q (use ttn, chirpstack, traccar or none)", s.Preset)
	}
	out := s
	if out.Device == "" {
		out.Device = p.Device
	}
	if out.Time == "" {
		out.Time = p.Time
	}
	if out.Values == "" {
		out.Values = p.Values
	}
	if out.Need == "" {
		out.Need = p.Need
	}
	if out.Events == nil {
		out.Events = p.Events
	}
	if out.Remote == "" {
		out.Remote = p.Remote
	}
	if out.App == "" {
		out.App = p.App
	}
	fields := maps.Clone(p.Fields)
	if fields == nil {
		fields = map[string]string{}
	}
	maps.Copy(fields, s.Fields)
	out.Fields = fields
	if scale := maps.Clone(p.Scale); scale != nil {
		maps.Copy(scale, s.Scale)
		out.Scale = scale
	}
	return out, out.check()
}

func (s Spec) check() error {
	if s.Device == "" {
		return errors.New("device: a path to the device name or key is required")
	}
	if s.Values == "" && len(s.Fields) == 0 {
		return errors.New("values or fields: say where the readings are")
	}
	if s.Match != "" && s.Match != "name" && !strings.HasPrefix(s.Match, "label:") {
		return errors.New(`match must be "name" or "label:<key>"`)
	}
	if s.Verify != nil && (s.Verify.Header == "" || s.Verify.Secret == "") {
		return errors.New("verify needs a header and a secret name")
	}
	if s.Downlink != nil {
		if err := s.Downlink.check(); err != nil {
			return err
		}
	}
	if s.Fetch != nil {
		if err := s.Fetch.check(); err != nil {
			return err
		}
		if s.Verify != nil {
			return errors.New("verify is for posts, and this integration fetches its data")
		}
	}
	for _, p := range append([]string{s.Items, s.Device, s.Time, s.Values, s.Need, s.Remote, s.App}, s.Skip...) {
		if _, err := parsePath(p); err != nil {
			return err
		}
	}
	for k, p := range s.Fields {
		if k == "" {
			return errors.New("fields: stream names cannot be empty")
		}
		if _, err := parsePath(p); err != nil {
			return err
		}
	}
	return nil
}

// Message is one converted reading set for one device.
type Message struct {
	Device string         `json:"device"`
	TS     time.Time      `json:"ts"`
	Values map[string]any `json:"values"`
	Remote string         `json:"remote,omitempty"` // the other system's device ID
	App    string         `json:"app,omitempty"`    // the other system's application ID
}

// Convert reads body with a resolved spec. Messages a filter drops are
// counted in skipped rather than reported as errors.
func Convert(s Spec, body []byte, now time.Time) (msgs []Message, skipped int, err error) {
	var doc any
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, 0, fmt.Errorf("body is not JSON: %w", err)
	}
	items := []any{doc}
	if s.Items != "" {
		v, ok := Get(doc, s.Items)
		arr, isArr := v.([]any)
		if !ok || !isArr {
			return nil, 0, fmt.Errorf("items: %s is not an array", s.Items)
		}
		items = arr
	}
	for i, it := range items {
		m, drop, err := one(s, it, now)
		if err != nil {
			if len(items) > 1 {
				return nil, 0, fmt.Errorf("item %d: %w", i+1, err)
			}
			return nil, 0, err
		}
		if drop {
			skipped++
			continue
		}
		msgs = append(msgs, m)
	}
	return msgs, skipped, nil
}

func one(s Spec, doc any, now time.Time) (Message, bool, error) {
	if s.Need != "" {
		if _, ok := Get(doc, s.Need); !ok {
			return Message{}, true, nil
		}
	}
	for _, p := range s.Skip {
		if _, ok := Get(doc, p); ok {
			return Message{}, true, nil
		}
	}
	dv, ok := Get(doc, s.Device)
	if !ok {
		return Message{}, false, fmt.Errorf("device: nothing at %s", s.Device)
	}
	dev, ok := scalarString(dv)
	if !ok || dev == "" {
		return Message{}, false, fmt.Errorf("device: %s is not a name", s.Device)
	}
	m := Message{Device: dev, TS: now, Values: map[string]any{}}
	if s.Remote != "" {
		if v, ok := Get(doc, s.Remote); ok {
			m.Remote, _ = scalarString(v)
		}
	}
	if s.App != "" {
		if v, ok := Get(doc, s.App); ok {
			m.App, _ = scalarString(v)
		}
	}
	if s.Time != "" {
		if tv, ok := Get(doc, s.Time); ok {
			ts, err := parseTime(tv)
			if err != nil {
				return Message{}, false, fmt.Errorf("time: %w", err)
			}
			m.TS = ts
		}
	}
	if s.Values != "" {
		if v, ok := Get(doc, s.Values); ok {
			obj, isObj := v.(map[string]any)
			if !isObj {
				return Message{}, false, fmt.Errorf("values: %s is not an object", s.Values)
			}
			flatten(s.Prefix, obj, m.Values)
		}
	}
	for stream, p := range s.Fields {
		if v, ok := Get(doc, p); ok {
			if sv, ok := scalar(v); ok {
				m.Values[stream] = sv
			}
		}
	}
	for stream, by := range s.Scale {
		if x, ok := m.Values[stream].(float64); ok {
			m.Values[stream] = math.Round(x*by*1e6) / 1e6
		}
	}
	if len(m.Values) == 0 {
		return Message{}, true, nil // nothing to store, like a join or status message
	}
	return m, false, nil
}

// flatten turns nested objects into dotted stream names; arrays are skipped.
func flatten(prefix string, obj map[string]any, out map[string]any) {
	for k, v := range obj {
		name := prefix + k
		if sub, ok := v.(map[string]any); ok {
			flatten(name+".", sub, out)
			continue
		}
		if sv, ok := scalar(v); ok {
			out[name] = sv
		}
	}
}

func scalar(v any) (any, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case bool, string:
		return x, true
	}
	return nil, false
}

func scalarString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case json.Number:
		return x.String(), true
	}
	return "", false
}

func parseTime(v any) (time.Time, error) {
	switch x := v.(type) {
	case string:
		if t, err := time.Parse(time.RFC3339Nano, x); err == nil {
			return t, nil
		}
		return time.Time{}, fmt.Errorf("%q is not an RFC 3339 time", x)
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return time.Time{}, err
		}
		if f > 1e11 { // milliseconds
			return time.UnixMilli(int64(f)), nil
		}
		return time.Unix(int64(f), int64((f-float64(int64(f)))*1e9)), nil
	}
	return time.Time{}, errors.New("not a time")
}

type step struct {
	key   string
	index int // -1 for a key step
}

func parsePath(p string) ([]step, error) {
	if p == "" {
		return nil, nil
	}
	var out []step
	for _, part := range strings.Split(p, ".") {
		key, rest, _ := strings.Cut(part, "[")
		if key == "" && rest == "" {
			return nil, fmt.Errorf("bad path %q", p)
		}
		if key != "" {
			out = append(out, step{key: key, index: -1})
		}
		for rest != "" {
			num, after, ok := strings.Cut(rest, "]")
			n, err := strconv.Atoi(num)
			if !ok || err != nil || n < 0 {
				return nil, fmt.Errorf("bad index in path %q", p)
			}
			out = append(out, step{index: n})
			rest = strings.TrimPrefix(after, "[")
			if after != "" && !strings.HasPrefix(after, "[") {
				return nil, fmt.Errorf("bad path %q", p)
			}
		}
	}
	return out, nil
}

// Get reads a path from a decoded JSON document.
func Get(doc any, path string) (any, bool) {
	steps, err := parsePath(path)
	if err != nil {
		return nil, false
	}
	cur := doc
	for _, st := range steps {
		if st.index < 0 {
			obj, ok := cur.(map[string]any)
			if !ok {
				return nil, false
			}
			if cur, ok = obj[st.key]; !ok {
				return nil, false
			}
			continue
		}
		arr, ok := cur.([]any)
		if !ok || st.index >= len(arr) {
			return nil, false
		}
		cur = arr[st.index]
	}
	return cur, cur != nil
}
