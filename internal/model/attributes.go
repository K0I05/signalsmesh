package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

var attrKey = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)

// Limits on attribute writes.
const (
	MaxAttributeValue = 16 << 10
	MaxAttributeBody  = 256 << 10
)

// ValidAttributeKey reports whether k can name an attribute.
func ValidAttributeKey(k string) bool { return attrKey.MatchString(k) }

// ParseAttributes reads a JSON object of attribute key -> value, checking
// the keys and value sizes. Null values are refused: delete instead.
func ParseAttributes(b []byte) (map[string]json.RawMessage, error) {
	if len(b) > MaxAttributeBody {
		return nil, errors.New("attributes are at most 256 KiB per write")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return nil, errors.New("attributes must be a JSON object of key: value")
	}
	if len(m) == 0 {
		return nil, errors.New("no attributes given")
	}
	for k, v := range m {
		if !ValidAttributeKey(k) {
			return nil, fmt.Errorf("attribute key %q: use letters, digits, _ . - (max 64)", k)
		}
		if len(v) > MaxAttributeValue {
			return nil, fmt.Errorf("attribute %q is over 16 KiB", k)
		}
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return nil, fmt.Errorf("attribute %q is null: delete it instead", k)
		}
		if bytes.Contains(v, []byte(`\u0000`)) {
			return nil, fmt.Errorf("attribute %q has a NUL character, which can't be stored", k)
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, v); err != nil {
			return nil, err
		}
		m[k] = compact.Bytes()
	}
	return m, nil
}
