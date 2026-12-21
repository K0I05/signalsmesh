package model

import "testing"

func TestDeviceTypeSpec(t *testing.T) {
	spec := DeviceTypeSpec{Strict: true, Streams: []StreamSpec{{Name: "temperature", Type: TypeNumber, Unit: "°C"}, {Name: "mode", Type: TypeString}}}
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := spec.CheckValues(map[string]any{"temperature": 21.5, "mode": "eco"}); err != nil {
		t.Fatal(err)
	}
	if spec.CheckValues(map[string]any{"humidity": 40.0}) == nil {
		t.Fatal("undeclared stream must fail in strict mode")
	}
	if spec.CheckValues(map[string]any{"temperature": "hot"}) == nil {
		t.Fatal("wrong type must fail in strict mode")
	}
	spec.Strict = false
	if spec.CheckValues(map[string]any{"humidity": 40.0}) != nil {
		t.Fatal("non-strict types accept any stream")
	}
	dup := DeviceTypeSpec{Streams: []StreamSpec{{Name: "a", Type: TypeNumber}, {Name: "a", Type: TypeNumber}}}
	if dup.Validate() == nil {
		t.Fatal("duplicate stream must fail")
	}
	if (DeviceTypeSpec{Streams: []StreamSpec{{Name: "a", Type: "float"}}}).Validate() == nil {
		t.Fatal("unknown type must fail")
	}
}
