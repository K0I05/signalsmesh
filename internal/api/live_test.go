package api

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/live"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

// TestLiveAcrossServers: a browser on server A hears about data written
// through server B, and only for resources it may see.
func TestLiveAcrossServers(t *testing.T) {
	store.LiveFlushEvery = 50 * time.Millisecond
	defer func(d time.Duration) { LiveRecheck = d }(LiveRecheck)
	LiveRecheck = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	url := testdb.URL(t, "api_live")
	a, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	// The listener holds a connection until ctx ends, so cancel first.
	defer a.Close()
	defer cancel()
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	b, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	admin, _ := a.CreateUser(ctx, store.User{Email: "admin@test", IsAdmin: true})
	token, _ := a.CreateAPIToken(ctx, admin.ID, "t")
	srvA := httptest.NewServer(NewWithOptions(a, engine.New(a), nil, Options{Live: live.Start(ctx, a.Pool())}))
	defer srvA.Close()
	srvB := httptest.NewServer(NewWithOptions(b, engine.New(b), nil, Options{}))
	defer srvB.Close()
	rootA := client{t: t, base: srvA.URL, auth: "Bearer " + token}
	rootB := client{t: t, base: srvB.URL, auth: "Bearer " + token}

	ws := rootA.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Site", "slug": "site"})["id"].(string)
	other := rootA.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Other", "slug": "other"})["id"].(string)
	mk := func(ws, name string) (string, string) {
		out := rootA.must(201, "POST", "/api/v1/devices", map[string]any{"workspaceId": ws, "name": name})
		return out["device"].(map[string]any)["id"].(string), out["token"].(string)
	}
	mine, mineTok := mk(ws, "mine")
	theirs, theirsTok := mk(other, "theirs")
	u := rootA.must(201, "POST", "/api/v1/users", map[string]any{"email": "op@site.example"})
	rootA.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": "op@site.example", "role": "viewer"})

	rootA.must(400, "GET", "/api/v1/live", nil)
	req, _ := http.NewRequestWithContext(ctx, "GET", srvA.URL+"/api/v1/live?ids="+mine+","+theirs, nil)
	req.Header.Set("Authorization", "Bearer "+u["token"].(string))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type %q", res.Header.Get("Content-Type"))
	}
	events := make(chan string, 16)
	go func() {
		defer close(events)
		sc := bufio.NewScanner(res.Body)
		var ev string
		for sc.Scan() {
			line := sc.Text()
			if e, ok := strings.CutPrefix(line, "event: "); ok {
				ev = e
			} else if d, ok := strings.CutPrefix(line, "data: "); ok {
				events <- ev + " " + d
			}
		}
	}()
	next := func() string {
		t.Helper()
		select {
		case e := <-events:
			return e
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
		}
		return ""
	}
	if e := next(); !strings.HasPrefix(e, "ready ") || !strings.Contains(e, mine) || strings.Contains(e, theirs) {
		t.Fatalf("ready: %s", e)
	}
	// Data for a device the viewer cannot see is never sent; data written
	// through the other server is.
	client{t: t, base: srvB.URL, auth: "Device " + theirsTok}.must(202, "POST", "/api/v1/ingest", map[string]any{"x": 1})
	client{t: t, base: srvB.URL, auth: "Device " + mineTok}.must(202, "POST", "/api/v1/ingest", map[string]any{"x": 1})
	if e := next(); e != `change {"k":"data","id":"`+mine+`"}` {
		t.Fatalf("change: %s", e)
	}
	rootB.must(200, "PUT", "/api/v1/resources/"+mine+"/attributes/shared", map[string]any{"mode": "eco"})
	if e := next(); e != `change {"k":"attributes","id":"`+mine+`"}` {
		t.Fatalf("attributes: %s", e)
	}
	rootB.must(201, "POST", "/api/v1/devices/"+mine+"/commands", map[string]any{"name": "reboot"})
	if e := next(); e != `change {"k":"command","id":"`+mine+`"}` {
		t.Fatalf("command: %s", e)
	}

	// Who may no longer see it is cut off.
	rootB.must(204, "DELETE", "/api/v1/workspaces/"+ws+"/members/"+u["user"].(map[string]any)["id"].(string), nil)
	select {
	case e, open := <-events:
		if open {
			t.Fatalf("after losing access: %s", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream stays open without access")
	}
}
