package edge

import (
	"encoding/json"
	"testing"
)

func TestShared(t *testing.T) {
	own := `{"address":"10.0.0.5:502","unit":3,"every":"5s","points":[{"stream":"power","table":"holding","address":0,"writable":false}]}`
	shared, err := Shared("modbus", json.RawMessage(own))
	if err != nil || string(shared) != `{"every":"5s","points":[{"address":0,"stream":"power","table":"holding"}]}` {
		t.Fatalf("shared: %s, %v", shared, err)
	}
	if err := CheckShared("modbus", shared); err != nil {
		t.Fatal(err)
	}
	if err := CheckShared("modbus", json.RawMessage(`{"points":[{"stream":"x","table":"nope","address":1}]}`)); err == nil {
		t.Fatal("a table that does not exist was taken")
	}
	got, err := WithShared("modbus", json.RawMessage(`{"address":"10.0.0.9:502","unit":7,"every":"1m","points":[]}`), shared)
	if err != nil || string(got) != `{"address":"10.0.0.9:502","every":"5s","points":[{"address":0,"stream":"power","table":"holding"}],"unit":7}` {
		t.Fatalf("with shared: %s, %v", got, err)
	}

	// Passwords and user names are never shared, whatever the protocol.
	shared, err = Shared("ntcip", json.RawMessage(`{"kind":"sign","address":"10.0.0.1","version":"3","username":"u","authPassword":"p","privPassword":"q","community":"c","writable":true}`))
	if err != nil || string(shared) != `{"kind":"sign","version":"3","writable":true}` {
		t.Fatalf("sign: %s, %v", shared, err)
	}
	if err := CheckShared("ntcip", shared); err != nil {
		t.Fatal(err)
	}
	if shared, _ = Shared("cameras", json.RawMessage(`{"onvif":"10.0.0.1","live":false,"password":"p"}`)); string(shared) != `{"live":false}` {
		t.Fatalf("camera: %s", shared)
	}
	if _, err := Shared("beacons", json.RawMessage(`{}`)); err == nil {
		t.Fatal("beacons have requests of their own")
	}

	// What the form starts with can be checked for every protocol.
	for section, spec := range map[string]string{
		"plc": `{"kind":"melsec","points":[{"stream":"a","address":"D100"}]}`, "dnp3": `{"points":[{"stream":"a","point":"analog-input:0"}]}`,
		"opcua": `{"points":[{"stream":"a","node":"ns=2;s=A"}]}`, "bacnet": `{"points":[{"stream":"a","object":"ai:1"}]}`,
		"sensors": `{"kind":"cs125"}`, "cameras": `{"every":"5m"}`, "ntcip": `{"kind":"detector","zones":[1,2]}`,
	} {
		if err := CheckShared(section, json.RawMessage(spec)); err != nil {
			t.Errorf("%s: %v", section, err)
		}
	}
}
