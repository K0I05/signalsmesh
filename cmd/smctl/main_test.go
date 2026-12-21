package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommands(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		switch {
		case r.URL.Path == "/api/v1/ingest":
			b, _ := io.ReadAll(r.Body)
			gotBody = string(b)
			if auth != "Device smd_x" {
				w.WriteHeader(401)
				return
			}
			w.WriteHeader(202)
		case auth != "Bearer smu_t":
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":"invalid token"}`))
		case r.URL.Path == "/api/v1/me":
			_, _ = w.Write([]byte(`{"user":{"email":"a@b"}}`))
		case r.URL.Path == "/api/v1/workspaces/lookup":
			_, _ = w.Write([]byte(`{"id":"w1"}`))
		case r.URL.Path == "/api/v1/workspaces/w1/export":
			_, _ = w.Write([]byte("apiVersion: signalsmesh/v1\n"))
		case r.URL.Path == "/api/v1/workspaces/w1/apply":
			dry := r.URL.Query().Get("dryRun") == "true"
			json.NewEncoder(w).Encode(map[string]any{"dryRun": dry, "plan": []any{map[string]any{"kind": "flow", "name": "f", "action": "create"}}})
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("SIGNALSMESH_TOKEN", "")
	t.Setenv("SIGNALSMESH_SERVER", "")

	var out bytes.Buffer
	if err := run([]string{"login", "--server", srv.URL, "--token", "smu_bad"}, &out); err == nil || !strings.Contains(err.Error(), "invalid token") {
		t.Fatalf("bad token: %v", err)
	}
	if err := run([]string{"login", "--server", srv.URL + "/", "--token", "smu_t"}, &out); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "signalsmesh", "cli.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config file: %v %v", err, info)
	}
	out.Reset()
	if err := run([]string{"export", "site-a"}, &out); err != nil || !strings.Contains(out.String(), "apiVersion") {
		t.Fatalf("export: %v %q", err, out.String())
	}
	f := filepath.Join(dir, "b.yaml")
	_ = os.WriteFile(f, []byte("apiVersion: signalsmesh/v1\n"), 0o644)
	out.Reset()
	if err := run([]string{"apply", "site-a", "-f", f, "--dry-run"}, &out); err != nil || !strings.Contains(out.String(), "Dry run: 1 change") {
		t.Fatalf("apply: %v %q", err, out.String())
	}
	if err := run([]string{"send", "--device-token", "smd_x", "temp=21.5", "on=true", "mode=eco"}, &out); err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	_ = json.Unmarshal([]byte(gotBody), &v)
	if v["temp"] != 21.5 || v["on"] != true || v["mode"] != "eco" {
		t.Fatalf("send body: %s", gotBody)
	}
	if err := run([]string{"bogus"}, &out); err == nil {
		t.Fatal("unknown command accepted")
	}
}
