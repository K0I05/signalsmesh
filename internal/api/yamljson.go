package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v3"
)

// yamlToJSON converts a YAML (or JSON) document to JSON using YAML 1.2 rules.
//
// sigs.k8s.io/yaml follows YAML 1.1, where a bare y, n, yes, no, on or off is a
// boolean, even as a map key. A dashboard tile written as {x: 0, y: 3} then
// came out as {"x": 0, "true": 3}, its row was lost and tiles overlapped.
// YAML 1.2 only treats true and false as booleans.
func yamlToJSON(data []byte) ([]byte, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc any
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return []byte("null"), nil
		}
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("expected one YAML document, found more")
	}
	v, err := jsonValue(doc)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// jsonValue turns decoded YAML into values encoding/json can write: maps with
// non-string keys (like 1: or true:) get their keys written as text.
func jsonValue(v any) (any, error) {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			c, err := jsonValue(e)
			if err != nil {
				return nil, err
			}
			t[k] = c
		}
		return t, nil
	case map[any]any:
		m := make(map[string]any, len(t))
		for k, e := range t {
			ks, ok := k.(string)
			if !ok {
				switch k.(type) {
				case int, int64, uint64, float64, bool, nil:
					ks = fmt.Sprint(k)
				default:
					return nil, fmt.Errorf("unsupported map key %v", k)
				}
			}
			c, err := jsonValue(e)
			if err != nil {
				return nil, err
			}
			m[ks] = c
		}
		return m, nil
	case []any:
		for i, e := range t {
			c, err := jsonValue(e)
			if err != nil {
				return nil, err
			}
			t[i] = c
		}
		return t, nil
	default:
		return v, nil
	}
}
