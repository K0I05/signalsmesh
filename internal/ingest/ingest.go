// Package ingest parses device payloads shared by the HTTP and MQTT paths.
package ingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// MaxPayload is the largest payload accepted, in bytes.
const MaxPayload = 64 << 10

var streamRe = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)

// ValidStream reports whether name is an acceptable stream name.
func ValidStream(name string) bool { return streamRe.MatchString(name) }

// Sample is one parsed message: a timestamp and stream values.
type Sample struct {
	TS     time.Time
	Values map[string]any
}

// Parse accepts either a flat object of stream values, {"temperature": 21.5},
// or an envelope with an optional timestamp, {"ts": ..., "values": {...}}.
// ts may be RFC 3339 text or Unix milliseconds. Missing ts means now.
func Parse(payload []byte, now time.Time) (Sample, error) {
	if len(payload) > MaxPayload {
		return Sample{}, fmt.Errorf("payload larger than %d bytes", MaxPayload)
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return Sample{}, errors.New("payload must be a JSON object")
	}
	s := Sample{TS: now.UTC(), Values: raw}
	if v, ok := raw["values"].(map[string]any); ok {
		s.Values = v
		if ts, ok := raw["ts"]; ok {
			t, err := parseTS(ts)
			if err != nil {
				return Sample{}, err
			}
			s.TS = t
		}
	}
	if len(s.Values) == 0 {
		return Sample{}, errors.New("no stream values in payload")
	}
	for k, v := range s.Values {
		if !ValidStream(k) {
			return Sample{}, fmt.Errorf("invalid stream name %q", k)
		}
		if n, ok := v.(json.Number); ok {
			f, err := n.Float64()
			if err != nil {
				return Sample{}, fmt.Errorf("stream %q: bad number", k)
			}
			s.Values[k] = f
		}
	}
	return s, nil
}

func parseTS(v any) (time.Time, error) {
	switch x := v.(type) {
	case json.Number:
		ms, err := x.Int64()
		if err != nil {
			return time.Time{}, errors.New("ts must be Unix milliseconds or RFC 3339")
		}
		return time.UnixMilli(ms).UTC(), nil
	case string:
		t, err := time.Parse(time.RFC3339Nano, x)
		if err != nil {
			return time.Time{}, errors.New("ts must be Unix milliseconds or RFC 3339")
		}
		return t.UTC(), nil
	}
	return time.Time{}, errors.New("ts must be Unix milliseconds or RFC 3339")
}
