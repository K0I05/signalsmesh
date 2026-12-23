package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/K0I05/signalsmesh/internal/engine"
)

func TestAsk(t *testing.T) {
	var got map[string]any
	answer, stop, status := `{"cause":"door open","urgent":true,"score":0.8}`, "end_turn", 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = nil
		json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		if status != 200 {
			w.WriteHeader(status)
			w.Write([]byte(`{"type":"error","error":{"type":"x","message":"no"}}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"id": "m", "type": "message", "role": "assistant", "model": got["model"], "stop_reason": stop,
			"content": []any{map[string]any{"type": "text", "text": answer}}, "usage": map[string]any{"input_tokens": 1, "output_tokens": 1}})
	}))
	defer srv.Close()
	ctx := context.Background()
	fields := []engine.AIField{{Name: "cause", Type: "text", Choices: []string{"door open", "defrost"}}, {Name: "urgent", Type: "bool"}, {Name: "score", Type: "number"}}

	if _, err := (&Client{BaseURL: srv.URL}).Ask(ctx, "", "", "hi", nil); err == nil || !strings.Contains(err.Error(), KeySecret) {
		t.Fatal("no key:", err)
	}
	c := &Client{Key: "sk-test", BaseURL: srv.URL}
	out, err := c.Ask(ctx, "", "", "Why is it warm?", fields)
	if err != nil || out["cause"] != "door open" || out["urgent"] != true || out["score"] != 0.8 {
		t.Fatal(out, err)
	}
	format := got["output_config"].(map[string]any)["format"].(map[string]any)
	if got["model"] != DefaultModel || format["type"] != "json_schema" ||
		format["schema"].(map[string]any)["additionalProperties"] != false {
		t.Fatalf("request: %v", got)
	}
	answer = `{"cause":"ghosts","urgent":true,"score":1}`
	if _, err := c.Ask(ctx, "", "", "x", fields); err == nil {
		t.Fatal("accepted a choice that was not offered")
	}
	answer = " All fine. "
	if out, err := c.Ask(ctx, "", "claude-haiku-5-5", "x", nil); err != nil || out["text"] != "All fine." || got["model"] != "claude-haiku-5-5" {
		t.Fatal(out, err)
	}
	stop = "max_tokens"
	if _, err := c.Ask(ctx, "", "", "x", nil); err == nil {
		t.Fatal("accepted a cut-off answer")
	}
	status = 401
	if _, err := c.Ask(ctx, "", "", "x", nil); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatal(err)
	}
}
