package api

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCommands(t *testing.T) {
	e := newEnv(t, "api_commands")
	ws := e.workspace("Site", "site")
	client := e.workspace("Client", "client")
	typ := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/device-types", map[string]any{
		"name": "Valve", "spec": map[string]any{"streams": []any{}, "commands": []any{map[string]any{"name": "open"}}},
	})["id"].(string)
	id, tok := e.device(ws, "valve-1", map[string]string{"kind": "valve"}, typ)
	dev := e.as("Device " + tok)

	e.root.must(400, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "explode"}) // not declared by the type
	e.root.must(400, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "ota_update"})
	e.root.must(400, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "open", "params": []int{1}})
	cmd := e.root.must(201, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "open", "params": map[string]any{"pct": 40}, "ttl": "5m"})

	// The device polls, gets it once, and answers.
	if w := dev.must(200, "GET", "/api/v1/device/whoami", nil); w["id"] != id {
		t.Fatal(w)
	}
	got := items(dev.must(200, "GET", "/api/v1/device/commands", nil))
	if len(got) != 1 || got[0]["id"] != cmd["id"] || got[0]["status"] != "sent" {
		t.Fatalf("poll: %v", got)
	}
	if again := items(dev.must(200, "GET", "/api/v1/device/commands", nil)); len(again) != 0 {
		t.Fatalf("delivered twice: %v", again)
	}
	_, otherTok := e.device(ws, "valve-2", nil, "")
	e.as("Device "+otherTok).must(409, "POST", "/api/v1/device/commands/"+cmd["id"].(string), map[string]any{"ok": true})
	dev.must(200, "POST", "/api/v1/device/commands/"+cmd["id"].(string), map[string]any{"ok": true, "result": map[string]any{"pct": 40}})
	dev.must(409, "POST", "/api/v1/device/commands/"+cmd["id"].(string), map[string]any{"ok": false})
	hist := items(e.root.must(200, "GET", "/api/v1/devices/"+id+"/commands", nil))
	if hist[0]["status"] != "succeeded" {
		t.Fatalf("history: %v", hist)
	}

	// Sharing with the command permission lets another workspace send commands; view alone does not.
	u := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "op@client.example"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+client+"/members", map[string]any{"email": "op@client.example", "role": "editor"})
	op := e.as("Bearer " + u["token"].(string))
	g := e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": client, "permissions": []string{"view"}})
	op.must(403, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "open"})
	e.root.must(200, "POST", "/api/v1/grants/"+g["id"].(string)+"/revoke", nil)
	e.root.must(201, "POST", "/api/v1/grants", map[string]any{"ownerWorkspace": ws, "resourceId": id, "granteeKind": "workspace", "granteeId": client, "permissions": []string{"view", "command"}})
	c2 := op.must(201, "POST", "/api/v1/devices/"+id+"/commands", map[string]any{"name": "open"})
	op.must(200, "POST", "/api/v1/commands/"+c2["id"].(string)+"/cancel", nil)
	op.must(409, "POST", "/api/v1/commands/"+c2["id"].(string)+"/cancel", nil)
}

func TestFirmwareRollout(t *testing.T) {
	e := newEnv(t, "api_rollout")
	ws := e.workspace("Fleet", "fleet")
	toks := map[string]string{}
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		id, tok := e.device(ws, "meter-"+n, map[string]string{"kind": "meter"}, "")
		toks[id] = tok
	}
	e.device(ws, "gateway", map[string]string{"kind": "gateway"}, "")

	image := []byte("firmware image bytes v2")
	code, out := e.root.raw("POST", "/api/v1/workspaces/"+ws+"/firmware?name=meter&version=2.0.0", string(image))
	if code != 201 {
		t.Fatalf("upload: %d %s", code, out)
	}
	sum := sha256.Sum256(image)
	if !strings.Contains(out, hex.EncodeToString(sum[:])) {
		t.Fatal(out)
	}
	fw := items(e.root.must(200, "GET", "/api/v1/workspaces/"+ws+"/firmware", nil))[0]
	fwID := fw["id"].(string)
	if code, _ := e.root.raw("POST", "/api/v1/workspaces/"+ws+"/firmware?name=meter&version=2.0.0", "x"); code != 409 {
		t.Fatal("duplicate version accepted")
	}

	body := map[string]any{"name": "meters to 2.0", "firmwareId": fwID, "labels": map[string]string{"kind": "meter"}, "waveSize": 2, "waveEvery": "0s", "maxFailurePct": 50}
	dry := e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/rollouts", map[string]any{"name": "x", "firmwareId": fwID, "labels": map[string]string{"kind": "meter"}, "waveSize": 2, "dryRun": true})
	if dry["devices"] != float64(5) || dry["waves"] != float64(3) {
		t.Fatal(dry)
	}
	ro := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/rollouts", body)
	rid := ro["id"].(string)
	e.root.must(409, "DELETE", "/api/v1/firmware/"+fwID, nil)

	// pending returns the devices that got an ota_update command, and answers each.
	answer := func(ok bool) int {
		n := 0
		for _, tok := range toks {
			dev := e.as("Device " + tok)
			for _, c := range items(dev.must(200, "GET", "/api/v1/device/commands", nil)) {
				if c["name"] != "ota_update" {
					t.Fatal(c)
				}
				url := c["params"].(map[string]any)["url"].(string)
				req, _ := http.NewRequest("GET", e.srv.URL+url, nil)
				req.Header.Set("Authorization", "Device "+tok)
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				b, _ := io.ReadAll(res.Body)
				res.Body.Close()
				if string(b) != string(image) || res.Header.Get("X-Firmware-SHA256") != hex.EncodeToString(sum[:]) {
					t.Fatalf("download: %d %q", res.StatusCode, b)
				}
				dev.must(200, "POST", "/api/v1/device/commands/"+c["id"].(string), map[string]any{"ok": ok, "error": map[bool]string{false: "flash failed"}[ok]})
				n++
			}
		}
		return n
	}
	step := func() {
		if err := e.eng.RunRollouts(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	step()
	if n := answer(true); n != 2 {
		t.Fatalf("wave 1 sent to %d devices", n)
	}
	step() // wave 1 done -> wave 2
	if n := answer(false); n != 2 {
		t.Fatalf("wave 2 sent to %d devices", n)
	}
	step() // 2 of 2 failed > 50% -> paused
	r := e.root.must(200, "GET", "/api/v1/rollouts/"+rid, nil)["rollout"].(map[string]any)
	if r["status"] != "paused" || !strings.Contains(r["pauseReason"].(string), "2 of 2") {
		t.Fatalf("after failed wave: %v", r)
	}
	step()
	if n := answer(true); n != 0 {
		t.Fatal("paused rollout sent commands")
	}
	// Resuming accepts those failures and goes on.
	e.root.must(200, "POST", "/api/v1/rollouts/"+rid+"/resume", nil)
	step()
	if n := answer(true); n != 1 {
		t.Fatalf("wave 3 sent to %d", n)
	}
	step()
	got := e.root.must(200, "GET", "/api/v1/rollouts/"+rid, nil)
	r = got["rollout"].(map[string]any)
	counts := r["counts"].(map[string]any)
	if r["status"] != "done" || counts["succeeded"] != float64(3) || counts["failed"] != float64(2) || len(got["targets"].([]any)) != 5 {
		t.Fatalf("final: %v", got)
	}
	// A device that was never a target cannot download the image.
	_, gwTok := e.device(ws, "gw2", nil, "")
	e.as("Device "+gwTok).must(404, "GET", "/api/v1/device/firmware/"+fwID, nil)
}
