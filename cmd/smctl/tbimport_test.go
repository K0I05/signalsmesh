package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/api"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

// fakeTB answers the few public ThingsBoard REST calls the importer makes.
func fakeTB(t *testing.T, now time.Time) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/login" {
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "jwt"})
			return
		}
		if r.Header.Get("X-Authorization") != "Bearer jwt" {
			w.WriteHeader(401)
			return
		}
		switch {
		case r.URL.Path == "/api/tenant/deviceInfos":
			w.WriteHeader(404) // an older server: the importer falls back
		case r.URL.Path == "/api/tenant/devices":
			_, _ = w.Write([]byte(`{"data":[
				{"id":{"id":"d1"},"name":"Thermostat A","type":"thermostat","label":"Lobby"},
				{"id":{"id":"d2"},"name":"Meter 1","type":"meter"}],"hasNext":false}`))
		case r.URL.Path == "/api/tenant/assetInfos":
			_, _ = w.Write([]byte(`{"data":[{"id":{"id":"a1"},"name":"Building 1","assetProfileName":"building"}],"hasNext":false}`))
		case strings.HasSuffix(r.URL.Path, "/keys/timeseries"):
			if strings.Contains(r.URL.Path, "/d1/") {
				_, _ = w.Write([]byte(`["temperature","mode"]`))
			} else {
				_, _ = w.Write([]byte(`["energy kWh"]`))
			}
		case strings.HasSuffix(r.URL.Path, "/values/attributes/SHARED_SCOPE"):
			_, _ = w.Write([]byte(`[{"key":"target temp","value":21.5}]`))
		case strings.HasSuffix(r.URL.Path, "/values/attributes/SERVER_SCOPE"):
			_, _ = w.Write([]byte(`[{"key":"floor","value":3},{"key":"config","value":{"a":1}}]`))
		case strings.HasSuffix(r.URL.Path, "/values/timeseries"):
			key := r.URL.Query().Get("keys")
			var pts []map[string]any
			for i := range 3 { // 3 points per key, fewer than a page
				v := any("12.5")
				if key == "mode" {
					v = "heat"
				}
				pts = append(pts, map[string]any{"ts": now.Add(-time.Duration(3-i) * time.Hour).UnixMilli(), "value": v})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{key: pts})
		default:
			t.Errorf("unexpected ThingsBoard call %s", r.URL)
			w.WriteHeader(404)
		}
	}))
}

func TestImportThingsBoard(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.URL(t, "smctl_tbimport"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	admin, _ := db.CreateUser(ctx, store.User{Email: "admin@test", IsAdmin: true})
	token, _ := db.CreateAPIToken(ctx, admin.ID, "t")
	sm := httptest.NewServer(api.New(db, engine.New(db), nil))
	defer sm.Close()
	tb := fakeTB(t, time.Now())
	defer tb.Close()

	c := &client{cfg: config{Server: sm.URL, Token: token}, http: http.DefaultClient}
	if _, err := c.call("POST", "/api/v1/workspaces", "", strings.NewReader(`{"name":"Imported","slug":"imported"}`), "application/json"); err != nil {
		t.Fatal(err)
	}
	args := []string{"--url", tb.URL, "--username", "tenant@x", "--password", "pw", "--workspace", "imported"}
	var out bytes.Buffer
	if err := runImportTB(c, append(args, "--dry-run"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Would create 2 device(s)") {
		t.Fatalf("dry run:\n%s", out.String())
	}
	out.Reset()
	if err := runImportTB(c, append(args, "--history", "24h"), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Created 2 device(s)") || !strings.Contains(out.String(), "Copied 9 point(s)") {
		t.Fatalf("import:\n%s", out.String())
	}
	var devs struct {
		Items []struct {
			ID, Name     string
			Labels       map[string]string
			DeviceTypeID *string
		}
	}
	_ = c.getJSON("/api/v1/devices", &devs)
	var thermo string
	for _, d := range devs.Items {
		if d.Name == "Thermostat A" {
			thermo = d.ID
			if d.Labels["tb.profile"] != "thermostat" || d.Labels["tb.label"] != "Lobby" || d.Labels["attr.floor"] != "3" || d.DeviceTypeID == nil {
				t.Fatalf("labels: %+v", d)
			}
			if _, ok := d.Labels["attr.config"]; ok {
				t.Fatal("object attribute became a label")
			}
		}
	}
	var attrs struct {
		Items []struct {
			Scope, Key string
			Value      any
		}
	}
	_ = c.getJSON("/api/v1/resources/"+thermo+"/attributes", &attrs)
	got := map[string]any{}
	for _, a := range attrs.Items {
		got[a.Scope+"/"+a.Key] = a.Value
	}
	if got["server/floor"] != 3.0 || got["shared/target_temp"] != 21.5 || got["server/config"] == nil {
		t.Fatalf("attributes: %+v", attrs.Items)
	}
	var latest struct {
		Streams map[string]struct{ Value any }
	}
	_ = c.getJSON("/api/v1/devices/"+thermo+"/latest", &latest)
	if latest.Streams["temperature"].Value != 12.5 || latest.Streams["mode"].Value != "heat" {
		t.Fatalf("latest: %+v", latest)
	}
	// Running again skips existing devices and copies nothing twice.
	out.Reset()
	if err := runImportTB(c, args, &out); err != nil || !strings.Contains(out.String(), "skipped 2") {
		t.Fatalf("rerun: %v\n%s", err, out.String())
	}
}
