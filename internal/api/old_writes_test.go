package api

import (
	"fmt"
	"testing"
)

// TestOldWritesStayOld: a write that got no answer is sent again, but not
// after a later one for the same thing.
func TestOldWritesStayOld(t *testing.T) {
	e := newEnv(t, "api_old_writes")
	ws := e.workspace("Site", "site")
	id, tok := e.device(ws, "sign", nil, "")
	dev := e.as("Device " + tok)
	write := func(stream string, value any) string {
		c := e.root.must(201, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "write", "params": map[string]any{"stream": stream, "value": value}})
		return c["id"].(string)
	}
	poll := func() (ids []string) {
		for _, c := range items(dev.must(200, "GET", "/api/v1/device/commands", nil)) {
			ids = append(ids, c["id"].(string))
		}
		return ids
	}
	later := func() { // as if the answers never came
		if _, err := e.dbExec(`UPDATE device_commands SET sent_at = sent_at - interval '3 minutes'`); err != nil {
			t.Fatal(err)
		}
	}
	a := write("message", "CLOSED")
	a2 := write("beacon", map[string]any{"on": true, "reason": "ice"})
	poll()
	later()
	if got := poll(); fmt.Sprint(got) != fmt.Sprint([]string{a, a2}) {
		t.Fatalf("again: %v", got)
	}
	b := write("message", "OPEN")
	write("beacon", map[string]any{"on": true, "reason": "wind"})
	poll()
	later()
	got := poll()
	if len(got) != 3 || got[0] != a2 || got[1] != b {
		t.Fatalf("after a later write: %v, want no %s", got, a)
	}
	if ids, err := e.db.PendingFor(t.Context(), []string{id}, redeliverAfter); err != nil || len(ids) != 0 {
		t.Fatalf("pending: %v %v", ids, err)
	}

	// Cancelling one the device has does not undo it, and the history says so.
	e.root.must(200, "POST", "/api/v1/commands/"+b+"/cancel", nil)
	if c := dev.must(200, "POST", "/api/v1/device/commands/"+b, map[string]any{"ok": true}); c["status"] != "succeeded" {
		t.Fatalf("answer after cancelling: %v", c)
	}
	c := write("message", "NEW")
	e.root.must(200, "POST", "/api/v1/commands/"+c+"/cancel", nil)
	dev.must(409, "POST", "/api/v1/device/commands/"+c, map[string]any{"ok": true}) // it never got this

	var ttl float64
	if err := e.dbQueryRow(`SELECT extract(epoch FROM expires_at - created_at)::float8 FROM device_commands ORDER BY created_at DESC LIMIT 1`, &ttl); err != nil || ttl != 300 {
		t.Fatalf("a write waits %v s: %v", ttl, err)
	}
}
