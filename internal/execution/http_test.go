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
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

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
	_, err := d.Execute(context.WithValue(context.Background(), modelAuthorityKey{}, ModelAuthority{id: "synthetic-authorized", check: func(context.Context) error { return nil }}), protocol.Execution{Kind: "model", Capability: "chat", Model: "test", Prompt: "hi"}, catalog.Connection{Kind: "openai", BaseURL: server.URL + "/v1", CredentialRef: "test"}, func(string) error { return nil })
	if err == nil || strings.Contains(err.Error(), "sensitive") || calls != 1 {
		t.Fatal("upstream leaked or retried", err, calls)
	}
}
