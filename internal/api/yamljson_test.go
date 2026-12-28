package api

import (
	"encoding/json"
	"testing"

	"github.com/K0I05/signalsmesh/internal/packs"
)

func TestYAMLToJSONKeepsYKey(t *testing.T) {
	js, err := yamlToJSON([]byte("widgets:\n- {id: a, x: 0, y: 3, w: 4, h: 3}\nflag: yes\non: off\n1: one\n"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(js, &got); err != nil {
		t.Fatal(err)
	}
	w := got["widgets"].([]any)[0].(map[string]any)
	if w["y"] != float64(3) || w["x"] != float64(0) {
		t.Fatalf("tile position lost: %s", js)
	}
	if got["flag"] != "yes" || got["on"] != "off" || got["1"] != "one" {
		t.Fatalf("YAML 1.2 scalars not kept as text: %s", js)
	}
}

func TestYAMLToJSONRejectsTwoDocuments(t *testing.T) {
	if _, err := yamlToJSON([]byte("a: 1\n---\nb: 2\n")); err == nil {
		t.Fatal("want an error for two documents")
	}
}

// Every starter pack tile keeps its row after conversion.
func TestPackDashboardsKeepRows(t *testing.T) {
	for _, p := range packs.All {
		b, err := packs.Bundle(p.Name)
		if err != nil {
			t.Fatal(err)
		}
		js, err := yamlToJSON(b)
		if err != nil {
			t.Fatal(p.Name, err)
		}
		var bundle struct {
			Dashboards []struct {
				Spec struct {
					Widgets []map[string]any `json:"widgets"`
				} `json:"spec"`
			} `json:"dashboards"`
		}
		if err := json.Unmarshal(js, &bundle); err != nil {
			t.Fatal(err)
		}
		rows := 0
		for _, d := range bundle.Dashboards {
			for _, w := range d.Spec.Widgets {
				if _, ok := w["true"]; ok {
					t.Fatalf("%s: tile %v has a \"true\" key", p.Name, w["id"])
				}
				if y, _ := w["y"].(float64); y > 0 {
					rows++
				}
			}
		}
		if len(bundle.Dashboards) > 0 && rows == 0 {
			t.Fatalf("%s: no tile below the first row", p.Name)
		}
	}
}
