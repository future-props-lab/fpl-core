package client

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAssistantStreamHasSeparateDeadlineAndFiniteCredentialPath(t *testing.T) {
	var calls atomic.Int32
	credential := strings.Repeat("c", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		time.Sleep(20 * time.Millisecond)
		if strings.HasSuffix(r.URL.Path, "/execute/stream") {
			if r.Method != "POST" || r.URL.Path != "/v1/applications/dsh-video-editor/assistant/conversations/conversation/actions/action/execute/stream" || r.Header.Get("Authorization") != "Bearer "+credential || r.Header.Get("X-FPL-User-Session") != "browser-session" {
				t.Error("stream credentials or path mismatch")
			}
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.Write([]byte("{\"type\":\"end\",\"action\":{\"id\":\"action\",\"status\":\"completed\"}}\n"))
			return
		}
		w.Write([]byte(`{"items":[]}`))
	}))
	defer server.Close()
	sdk, err := New(server.URL, "dsh-video-editor", credential)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	sdk.http.Timeout = time.Millisecond
	response, err := sdk.AssistantActionStream(context.Background(), "browser-session", "conversation", "action")
	if err != nil {
		t.Fatal("script inherited short ordinary timeout", err)
	}
	response.Body.Close()
	if _, err = sdk.AssistantActionStream(context.Background(), "browser-session", "../escape", "action"); err == nil {
		t.Fatal("unsafe conversation accepted")
	}
	if _, err = sdk.Assistant(context.Background(), "browser-session", "assistant.conversations", protocol.AssistantRequest{}); err == nil {
		t.Fatal("stream changed ordinary RPC deadline")
	}
	if calls.Load() != 2 {
		t.Fatal("unexpected retry or invalid-path network access", calls.Load())
	}
}
