package convert

import (
	"testing"
	"time"
)

// Shaped like a The Things Stack v3 uplink webhook (public docs).
const ttnUplink = `{
  "end_device_ids": {"device_id": "eui-70b3d57ed0000001", "dev_eui": "70B3D57ED0000001"},
  "received_at": "2026-12-20T10:00:00.5Z",
  "uplink_message": {
    "f_port": 1,
    "decoded_payload": {"temperature": 21.5, "humidity": 40, "battery": {"volts": 3.6}, "raw": [1,2]},
    "rx_metadata": [{"rssi": -97, "snr": 7.25}]
  }
}`

// Shaped like a ChirpStack v4 HTTP integration "up" event (public docs).
const chirpUp = `{
  "deviceInfo": {"deviceName": "pump-7", "devEui": "0102030405060708"},
  "time": "2026-12-20T10:00:00Z",
  "object": {"flow": 12.5, "running": true},
  "rxInfo": [{"rssi": -80, "snr": 9}]
}`

func TestTTN(t *testing.T) {
	s, err := Spec{Preset: "ttn"}.Resolved()
	if err != nil {
		t.Fatal(err)
	}
	msgs, skipped, err := Convert(s, []byte(ttnUplink), time.Now())
	if err != nil || skipped != 0 || len(msgs) != 1 {
		t.Fatalf("%v %d %v", msgs, skipped, err)
	}
	m := msgs[0]
	if m.Device != "eui-70b3d57ed0000001" || !m.TS.Equal(time.Date(2026, 12, 20, 10, 0, 0, 5e8, time.UTC)) {
		t.Fatalf("%+v", m)
	}
	want := map[string]any{"temperature": 21.5, "humidity": 40.0, "battery.volts": 3.6, "rssi": -97.0, "snr": 7.25}
	if len(m.Values) != len(want) {
		t.Fatalf("values %v", m.Values)
	}
	for k, v := range want {
		if m.Values[k] != v {
			t.Fatalf("%s = %v want %v", k, m.Values[k], v)
		}
	}
	// A join-accept has no uplink_message and is skipped, not an error.
	_, skipped, err = Convert(s, []byte(`{"end_device_ids":{"device_id":"x"},"join_accept":{}}`), time.Now())
	if err != nil || skipped != 1 {
		t.Fatalf("join: %d %v", skipped, err)
	}
	// Match by label on the EUI instead.
	s2, _ := Spec{Preset: "ttn", Device: "end_device_ids.dev_eui", Match: "label:devEui"}.Resolved()
	msgs, _, _ = Convert(s2, []byte(ttnUplink), time.Now())
	if msgs[0].Device != "70B3D57ED0000001" {
		t.Fatal(msgs[0].Device)
	}
}

func TestChirpStackAndGeneric(t *testing.T) {
	s, _ := Spec{Preset: "chirpstack", Fields: map[string]string{"snr": ""}}.Resolved()
	msgs, _, err := Convert(s, []byte(chirpUp), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if msgs[0].Device != "pump-7" || msgs[0].Values["flow"] != 12.5 || msgs[0].Values["running"] != true || msgs[0].Values["rssi"] != -80.0 {
		t.Fatalf("%+v", msgs[0])
	}

	g := Spec{Items: "readings", Device: "id", Time: "t", Fields: map[string]string{"temp": "data.temp"}}
	if _, err := g.Resolved(); err != nil {
		t.Fatal(err)
	}
	msgs, _, err = Convert(g, []byte(`{"readings":[{"id":"a","t":1766224800,"data":{"temp":1}},{"id":7,"t":1766224800123,"data":{"temp":2}}]}`), time.Now())
	if err != nil || len(msgs) != 2 || msgs[1].Device != "7" || msgs[1].TS.UnixMilli() != 1766224800123 || msgs[0].TS.Unix() != 1766224800 {
		t.Fatalf("%+v %v", msgs, err)
	}
	if _, _, err := Convert(g, []byte(`{"readings":[{"t":1}]}`), time.Now()); err == nil {
		t.Fatal("missing device should fail")
	}
	for _, bad := range []Spec{{Values: "x"}, {Device: "a", Values: "b[x]"}, {Device: "a"}, {Preset: "nope"}, {Device: "a", Values: "v", Match: "id"}} {
		if _, err := bad.Resolved(); err == nil {
			t.Fatalf("%+v should be invalid", bad)
		}
	}
}

func TestGet(t *testing.T) {
	doc := map[string]any{"a": []any{map[string]any{"b": []any{1, 2}}}}
	if v, ok := Get(doc, "a[0].b[1]"); !ok || v != 2 {
		t.Fatal(v)
	}
	if _, ok := Get(doc, "a[3]"); ok {
		t.Fatal("out of range")
	}
}

// Shaped like what Traccar forwards with forward.type json (public docs).
const traccarPosition = `{
  "position": {"id": 7, "deviceId": 3, "protocol": "osmand", "fixTime": "2026-12-28T10:00:00.000+00:00", "valid": true,
    "latitude": 44.65, "longitude": -63.57, "altitude": 30.5, "speed": 10, "course": 271.5,
    "attributes": {"ignition": true, "totalDistance": 1234567.89, "batteryLevel": 80, "motion": true}},
  "device": {"id": 3, "name": "van-3", "uniqueId": "356307042441013", "status": "online"}
}`

func TestTraccar(t *testing.T) {
	s, err := Spec{Preset: "traccar"}.Resolved()
	if err != nil {
		t.Fatal(err)
	}
	msgs, skipped, err := Convert(s, []byte(traccarPosition), time.Now())
	if err != nil || skipped != 0 || len(msgs) != 1 {
		t.Fatalf("%v %d %v", msgs, skipped, err)
	}
	m := msgs[0]
	if m.Device != "van-3" || !m.TS.Equal(time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v", m)
	}
	for k, v := range map[string]any{"latitude": 44.65, "longitude": -63.57, "altitude": 30.5, "speed": 18.52, "heading": 271.5, "ignition": true, "odometer": 1234.56789, "battery_level": 80.0} {
		if m.Values[k] != v {
			t.Errorf("%s = %v want %v", k, m.Values[k], v)
		}
	}
	// An event of a vehicle has no position.
	if _, skipped, err = Convert(s, []byte(`{"event":{"type":"deviceOnline"},"device":{"name":"van-3"}}`), time.Now()); err != nil || skipped != 1 {
		t.Fatalf("event: %d %v", skipped, err)
	}
}
