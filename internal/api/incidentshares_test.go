package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/live"
)

func TestSharedIncidents(t *testing.T) {
	e := newEnv(t, "api_incident_shares")
	ws, police, third := e.workspace("Roads", "roads"), e.workspace("Police", "police"), e.workspace("Third", "third")
	labels := map[string]string{"corridor": "102"}
	sign, _ := e.device(ws, "Sign 12", labels, "")
	e.root.must(200, "PUT", "/api/v1/resources/"+sign+"/attributes/server", obj{"latitude": 45.5, "longitude": -73.5})
	admin, editor, viewer := e.member(ws, "admin"), e.member(ws, "editor"), e.member(ws, "viewer")
	cop, copViewer, stranger := e.member(police, "editor"), e.member(police, "viewer"), e.member(third, "admin")
	list := "/api/v1/workspaces/" + ws + "/incidents"
	inc := editor.must(201, "POST", list, obj{"title": "Two cars", "kind": "crash", "severity": "major", "resourceId": sign})["id"].(string)
	path := "/api/v1/incidents/" + inc
	editor.must(204, "POST", path+"/notes", obj{"text": "PRIVATE the driver is known to us"})
	editor.must(204, "POST", path+"/notes", obj{"text": "Tow truck is on its way", "shared": true})
	share := func(with string, more obj) obj {
		out := obj{"workspaceId": with}
		for k, v := range more {
			out[k] = v
		}
		return out
	}

	// An admin decides with whom; editors then share with them.
	cop.must(404, "GET", path, nil)
	viewer.must(403, "POST", path+"/shares", share(police, nil))
	editor.must(403, "POST", path+"/shares", share(police, nil))
	stranger.must(404, "POST", path+"/shares", share(third, nil))
	admin.must(400, "POST", path+"/shares", share(ws, nil))
	admin.must(400, "POST", path+"/shares", share("nowhere", nil))
	admin.must(400, "POST", path+"/shares", share(police, obj{"expiresAt": time.Now().Add(-time.Hour)}))
	partners := "/api/v1/workspaces/" + ws + "/incident-partners"
	editor.must(403, "PUT", partners+"/"+police, nil)
	admin.must(204, "PUT", partners+"/"+police, nil)
	admin.must(400, "PUT", partners+"/"+ws, nil)
	viewer.must(403, "GET", partners, nil)
	if p := items(editor.must(200, "GET", partners, nil)); len(p) != 1 {
		t.Errorf("%v", p)
	}
	editor.must(403, "POST", path+"/shares", share(third, nil))
	editor.must(403, "POST", path+"/shares", share(police, obj{"partner": true}))
	editor.must(204, "POST", path+"/shares", share(police, nil))

	// What they see, and what they do not.
	raw := func(c client) string {
		t.Helper()
		b, _ := json.Marshal(c.must(200, "GET", path, nil))
		return string(b)
	}
	see := raw(cop)
	for _, private := range []string{"PRIVATE", "@test", "corridor", sign, "Sign 12\",\"resource", "resourceId"} {
		if strings.Contains(see, private) {
			t.Errorf("%s is in %s", private, see)
		}
	}
	if !strings.Contains(see, "Tow truck") || !strings.Contains(see, `"canEdit":false`) || !strings.Contains(see, `"by":"Roads"`) {
		t.Error(see)
	}
	stranger.must(404, "GET", path, nil)
	row := items(cop.must(200, "GET", "/api/v1/workspaces/"+police+"/incidents", nil))
	if len(row) != 1 || row[0]["sharedBy"] != "Roads" || row[0]["lat"] != 45.5 {
		t.Errorf("%v", row)
	}
	needs := cop.must(200, "GET", "/api/v1/overview?workspace="+police, nil)["needs"].([]any)
	if len(needs) != 1 || needs[0].(obj)["id"] != inc || !strings.HasPrefix(needs[0].(obj)["label"].(string), "shared by Roads") {
		t.Errorf("%v", needs)
	}
	if n := len(items(stranger.must(200, "GET", "/api/v1/workspaces/"+third+"/incidents", nil))); n != 0 {
		t.Errorf("%d", n)
	}

	// It is theirs to read only, whatever they try.
	cop.must(403, "POST", path+"/notes", obj{"text": "x"})
	for _, try := range [][2]string{{"PATCH", ""}, {"POST", "/shares"}, {"POST", "/close"}, {"POST", "/actions"}, {"POST", "/tasks"}} {
		if code, _ := cop.do(try[0], path+try[1], share(third, obj{"title": "x", "text": "x"})); code < 400 {
			t.Errorf("%v: %d", try, code)
		}
	}

	// Notes, when they may; the owner sees whose they are, and others only where from.
	editor.must(204, "POST", path+"/shares", share(police, obj{"notes": true, "response": true}))
	admin.must(204, "POST", path+"/shares", share(third, obj{"notes": true}))
	copViewer.must(403, "POST", path+"/notes", obj{"text": "x"})
	cop.must(204, "POST", path+"/notes", obj{"text": "Patrol 4 is there"})
	if v := raw(admin); !strings.Contains(v, "Patrol 4") || !strings.Contains(v, `"from":"Police"`) || !strings.Contains(v, "editor-"+police) {
		t.Error(v)
	}
	if v := raw(stranger); !strings.Contains(v, "Patrol 4") || strings.Contains(v, "@test") {
		t.Error(v)
	}
	if v := raw(cop); !strings.Contains(v, "editor-"+police) {
		t.Error(v)
	}

	// The response of devices.
	editor.must(204, "POST", path+"/actions", obj{"actions": []any{obj{"title": "Warn", "deviceId": sign, "command": "write", "params": obj{"stream": "message", "value": "CRASH"}}}})
	if v := raw(cop); !strings.Contains(v, "CRASH") || strings.Contains(v, sign) {
		t.Error(v)
	}
	if v := raw(stranger); strings.Contains(v, `"value":"CRASH"`) {
		t.Error(v)
	}

	// Live, until it is taken back.
	ctx, cancel := context.WithCancel(t.Context())
	srv := httptest.NewServer(NewWithOptions(e.db, e.eng, nil, Options{Live: live.Start(ctx, e.db.Pool())}))
	defer srv.Close()
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/v1/live?ids="+inc, nil)
	req.Header.Set("Authorization", cop.auth)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatal(err, res)
	}
	heard := make(chan bool, 1)
	go func() {
		defer res.Body.Close()
		for sc := bufio.NewScanner(res.Body); sc.Scan(); {
			if strings.HasPrefix(sc.Text(), "data:") && strings.Contains(sc.Text(), inc) {
				heard <- true
				return
			}
		}
	}()
	time.Sleep(100 * time.Millisecond)
	editor.must(204, "POST", path+"/notes", obj{"text": "Lane open soon", "shared": true})
	select {
	case <-heard:
	case <-time.After(5 * time.Second):
		t.Error("a partner does not follow the incident live")
	}
	var id string
	for _, h := range admin.must(200, "GET", path, nil)["shares"].([]any) {
		if h.(obj)["workspaceId"] == police {
			id = h.(obj)["id"].(string)
		}
	}
	viewer.must(403, "DELETE", path+"/shares/"+id, nil)
	cop.must(404, "DELETE", path+"/shares/"+id, nil)
	editor.must(204, "DELETE", path+"/shares/"+id, nil)
	editor.must(404, "DELETE", path+"/shares/"+id, nil)
	cop.must(404, "GET", path, nil)
	if n := len(items(cop.must(200, "GET", "/api/v1/workspaces/"+police+"/incidents", nil))); n != 0 {
		t.Errorf("%d", n)
	}

	// A share with an end ends by itself.
	soon := time.Now().Add(1500 * time.Millisecond)
	editor.must(204, "POST", path+"/shares", share(police, obj{"expiresAt": soon}))
	cop.must(200, "GET", path, nil)
	time.Sleep(time.Until(soon) + 50*time.Millisecond)
	cop.must(404, "GET", path, nil)

	admin.must(204, "DELETE", partners+"/"+police, nil)
	editor.must(403, "POST", path+"/shares", share(police, nil))
}
