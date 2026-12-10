package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestIntegrationSDKKeepsLargeRedactedTaskAndExactInputWithoutMutatingSharedTimeout(t *testing.T) {
	c, err := New("http://127.0.0.1:19310", "dsh-video-editor", strings.Repeat("x", 43))
	if err != nil {
		t.Fatal(err)
	}
	result, _ := json.Marshal(map[string]any{"text": strings.Repeat("[REDACTED]", 300000)})
	task := protocol.Task{ID: "synthetic-task", Status: "completed", Request: protocol.Execution{ApplicationID: "core", Kind: "integration", Parameters: map[string]any{"id": json.Number("9007199254740993"), "scale": json.Number("1.0")}}, Result: result, Outcome: &protocol.TaskOutcome{Status: "completed", Result: result}}
	raw, _ := json.Marshal(task)
	var calls int
	c.http.Timeout = 37 * time.Second
	c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("X-FPL-User-Session") != "synthetic-browser-session" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("x", 43) {
			t.Error("wrong authenticated SDK headers")
		}
		if r.Method == "POST" {
			deadline, ok := r.Context().Deadline()
			remaining := time.Until(deadline)
			if !ok || remaining < 140*time.Second || remaining > 151*time.Second {
				t.Error("configured MCP execution wait truncated", remaining)
			}
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})
	got, err := c.CallIntegration(context.Background(), "synthetic-browser-session", "tool-apis", "synthetic-api", json.RawMessage(`{"request_id":"one","expected_revision":0}`))
	if err != nil || len(got.Result) < 2<<20 || c.http.Timeout != 37*time.Second || calls != 1 {
		t.Fatal("large actual result lost or shared timeout mutated", len(got.Result), c.http.Timeout, calls, err)
	}
	encoded, _ := json.Marshal(got.Request.Parameters)
	if !strings.Contains(string(encoded), "9007199254740993") || !strings.Contains(string(encoded), `"scale":1.0`) {
		t.Fatal("SDK rounded task input", string(encoded))
	}
	if _, err = c.IntegrationRecord(context.Background(), "synthetic-browser-session", "tool-apis", "synthetic-api"); err == nil {
		t.Fatal("configuration response bound changed")
	}
	if _, err = c.CallIntegration(context.Background(), "synthetic-browser-session", "tool-apis", "../other", json.RawMessage(`{}`)); err == nil || calls != 2 {
		t.Fatal("invalid ID escaped finite route", calls, err)
	}
}
