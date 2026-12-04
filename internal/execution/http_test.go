package execution

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/protocol"
)

func TestStreamRequiresConfirmedFinishAndPreservesDeltas(t *testing.T) {
	for _, test := range []struct {
		name, kind, body, text string
		valid                  bool
	}{
		{"openai", "openai", "data: {\"choices\":[{\"delta\":{\"content\":\"你好\"},\"finish_reason\":null}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", "你好", true},
		{"anthropic", "anthropic", "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\ndata: {\"type\":\"message_stop\"}\n\n", "hi", true},
		{"truncated", "openai", "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n", "partial", false},
		{"missing-finish", "openai", "data: [DONE]\n\n", "", false},
		{"invalid", "openai", "data: not-json\n\n", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var text strings.Builder
			raw, err := readStream(strings.NewReader(test.body), test.kind, func(v string) error { text.WriteString(v); return nil })
			if (err == nil) != test.valid || text.String() != test.text {
				t.Fatal("incorrect stream settlement", err, text.String())
			}
			if test.valid && !json.Valid(raw) {
				t.Fatal("invalid result")
			}
		})
	}
}
func TestHTTPDriverDoesNotFollowRedirectOrExposeUpstreamError(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/chat/completions" {
			t.Error("wrong endpoint")
		}
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Location", "http://127.0.0.1:1/leak")
		w.WriteHeader(307)
		io.WriteString(w, "sensitive-provider-detail")
	}))
	defer server.Close()
	dummy := &testDriver{execute: func(context.Context, Emit) (json.RawMessage, error) { return nil, nil }}
	b, _ := brokerFixture(t, dummy)
	d := NewHTTPDriver(b.Catalog, nil)
	_, err := d.Execute(context.Background(), protocol.Execution{Kind: "model", Capability: "chat", Model: "test", Prompt: "hi"}, catalog.Connection{Kind: "openai", BaseURL: server.URL + "/v1", CredentialRef: "test"}, func(string) error { return nil })
	if err == nil || strings.Contains(err.Error(), "sensitive") || calls != 1 {
		t.Fatal("upstream leaked or retried", err, calls)
	}
}
