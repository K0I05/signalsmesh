package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClaude stands in for the Anthropic Messages API: the first call asks
// for find_devices, the second answers from what the tool returned.
type fakeClaude struct {
	mu       sync.Mutex
	requests []map[string]any
	headers  []http.Header
	status   int
}

func (f *fakeClaude) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	var req map[string]any
	json.Unmarshal(body, &req)
	f.requests = append(f.requests, req)
	f.headers = append(f.headers, r.Header.Clone())
	w.Header().Set("Content-Type", "application/json")
	if f.status != 0 {
		w.WriteHeader(f.status)
		w.Write([]byte(`{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`))
		return
	}
	msg := map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "model": req["model"],
		"stop_sequence": nil, "usage": map[string]any{"input_tokens": 10, "output_tokens": 5}}
	msgs := req["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	if strings.Contains(string(mustJSON(last)), "tool_result") {
		msg["content"] = []any{map[string]any{"type": "text", "text": "The boiler reads 21.5 C."}}
		msg["stop_reason"] = "end_turn"
	} else {
		msg["content"] = []any{
			map[string]any{"type": "text", "text": "Let me look."},
			map[string]any{"type": "tool_use", "id": "tu_1", "name": "find_devices", "input": map[string]any{}},
		}
		msg["stop_reason"] = "tool_use"
	}
	json.NewEncoder(w).Encode(msg)
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func TestAssistant(t *testing.T) {
	fake := &fakeClaude{}
	api := httptest.NewServer(fake)
	defer api.Close()
	e := newEnvWith(t, "api_assistant", Options{Sealer: testSealer(t), AIBaseURL: api.URL})
	ws := e.workspace("Plant", "plant")
	other := e.workspace("Elsewhere", "elsewhere")
	e.device(ws, "boiler", map[string]string{"site": "a"}, "")
	e.device(other, "secret-device", nil, "")
	u := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "viewer@x.example"})
	e.root.must(200, "POST", "/api/v1/workspaces/"+ws+"/members", map[string]any{"email": "viewer@x.example", "role": "viewer"})
	viewer := e.as("Bearer " + u["token"].(string))
	ask := map[string]any{"messages": []any{map[string]any{"role": "user", "text": "How warm is the boiler?"}}, "timeZone": "America/Halifax"}

	// No key yet.
	if st := viewer.must(200, "GET", "/api/v1/workspaces/"+ws+"/assistant", nil); st["ready"] != false {
		t.Fatal(st)
	}
	viewer.must(409, "POST", "/api/v1/workspaces/"+ws+"/assistant", ask)
	viewer.must(404, "POST", "/api/v1/workspaces/"+other+"/assistant", ask)

	e.root.must(204, "PUT", "/api/v1/workspaces/"+ws+"/secrets/ANTHROPIC_API_KEY", map[string]any{"value": "sk-test-123"})
	if st := viewer.must(200, "GET", "/api/v1/workspaces/"+ws+"/assistant", nil); st["ready"] != true || st["model"] != DefaultAssistantModel {
		t.Fatal(st)
	}
	out := viewer.must(200, "POST", "/api/v1/workspaces/"+ws+"/assistant", ask)
	if out["reply"] != "Let me look.The boiler reads 21.5 C." && out["reply"] != "The boiler reads 21.5 C." {
		t.Fatalf("reply: %v", out["reply"])
	}
	calls := out["toolCalls"].([]any)
	if len(calls) != 1 || calls[0].(map[string]any)["name"] != "find_devices" {
		t.Fatalf("calls: %v", calls)
	}
	if len(fake.requests) != 2 {
		t.Fatalf("model calls: %d", len(fake.requests))
	}
	h := fake.headers[0]
	if h.Get("Authorization") != "Bearer sk-test-123" || !strings.Contains(h.Get("Anthropic-Beta"), "server-side-fallback") {
		t.Errorf("headers: auth=%q beta=%q", h.Get("Authorization"), h.Get("Anthropic-Beta"))
	}
	first := fake.requests[0]
	if first["model"] != DefaultAssistantModel || len(first["tools"].([]any)) != len(assistantTools) {
		t.Errorf("request: model %v, %d tools", first["model"], len(first["tools"].([]any)))
	}
	if !strings.Contains(string(mustJSON(first["messages"])), "America/Halifax") {
		t.Error("time zone not passed")
	}
	// The tool ran as the viewer: it saw the boiler but not the other workspace's device.
	result := string(mustJSON(fake.requests[1]["messages"]))
	if !strings.Contains(result, "boiler") || strings.Contains(result, "secret-device") {
		t.Errorf("tool result leaked or missed devices: %s", result)
	}

	// Bad input and a refused key.
	viewer.must(400, "POST", "/api/v1/workspaces/"+ws+"/assistant", map[string]any{"messages": []any{map[string]any{"role": "assistant", "text": "hi"}}})
	fake.status = http.StatusUnauthorized
	if out := viewer.must(502, "POST", "/api/v1/workspaces/"+ws+"/assistant", ask); !strings.Contains(out["error"].(string), "refused") {
		t.Errorf("refused key: %v", out)
	}
}

func TestSinceTime(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Time{
		"":                     now.Add(-24 * time.Hour),
		"7d":                   now.Add(-7 * 24 * time.Hour),
		"90m":                  now.Add(-90 * time.Minute),
		"2026-12-01T00:00:00Z": time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	} {
		if got, err := sinceTime(in, now); err != nil || !got.Equal(want) {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"soon", "-1h", "999d"} {
		if _, err := sinceTime(bad, now); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
