package api

import (
	"testing"
	"time"
)

// A clock that runs ahead does not freeze what a device shows, and text that
// can't be stored does not come back forever.
func TestOddData(t *testing.T) {
	e := newEnv(t, "api_odd_data")
	ws := e.workspace("Site", "site")
	d, token := e.device(ws, "meter", nil, "")
	dev := e.as("Device " + token)
	send := func(ts time.Time, v any) obj { return obj{"ts": ts.UnixMilli(), "values": obj{"x": v}} }
	latest := func() any {
		t.Helper()
		return e.root.must(200, "GET", "/api/v1/devices/"+d+"/latest", nil)["streams"].(obj)["x"].(obj)["value"]
	}
	now := time.Now()
	dev.must(400, "POST", "/api/v1/ingest", send(now.AddDate(50, 0, 0), 1))
	dev.must(202, "POST", "/api/v1/ingest", send(now.Add(5*time.Hour), 2))
	dev.must(202, "POST", "/api/v1/ingest", send(now, 3))
	if v := latest(); v != 3.0 {
		t.Errorf("latest is %v after the clock was set right", v)
	}
	dev.must(202, "POST", "/api/v1/ingest", send(now.Add(-time.Hour), 4))
	if v := latest(); v != 3.0 {
		t.Errorf("latest is %v after an older reading", v)
	}
	dev.must(202, "POST", "/api/v1/ingest", send(now.Add(time.Second), "a\x00b"))
	if v := latest(); v != "ab" {
		t.Errorf("latest is %q", v)
	}
	dev.must(400, "POST", "/api/v1/device/attributes", obj{"name": "a\x00b"})
	c := e.root.must(201, "POST", "/api/v1/devices/"+d+"/commands", obj{"name": "reboot"})["id"].(string)
	if got := dev.must(200, "POST", "/api/v1/device/commands/"+c, obj{"ok": false, "error": "bad\x00", "result": obj{"x": "\x00"}}); got["error"] != "bad" {
		t.Errorf("%v", got)
	}
}
