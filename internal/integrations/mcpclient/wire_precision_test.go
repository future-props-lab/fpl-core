package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestNativeMCPKeepsExactNumbersInJSONSSEAndStdio(t *testing.T) {
	for _, transport := range []string{"json", "sse", "stdio"} {
		t.Run(transport, func(t *testing.T) {
			config := Configuration{Transport: "streamable_http"}
			if transport == "stdio" {
				executable, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				config = Configuration{Transport: "stdio", Executable: executable, Arguments: []string{"-test.run=^TestMCPStdioHelper$", "--", "--mcp-synthetic-helper", "--mcp-mode=large-number"}, Environment: []string{"GORACE=atexit_sleep_ms=0"}}
			} else {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var input rpcInput
					json.NewDecoder(r.Body).Decode(&input)
					if len(input.ID) == 0 {
						w.WriteHeader(202)
						return
					}
					payload, err := json.Marshal(rpcReply(input, "large-number"))
					if err != nil {
						t.Error(err)
						return
					}
					if transport == "sse" {
						w.Header().Set("Content-Type", "text/event-stream")
						parts := strings.SplitN(string(payload), ",", 2)
						fmt.Fprintf(w, ": synthetic comment\r\nevent: message\r\ndata: %s,\r\ndata: %s\r\n\r\n", parts[0], parts[1])
					} else {
						w.Header().Set("Content-Type", "application/json")
						w.Write(payload)
					}
				}))
				defer server.Close()
				config.URL = server.URL
			}
			allow := func(context.Context) error { return nil }
			out, err := (Native{}).Invoke(context.Background(), Request{Configuration: config, Operation: "discover"}, allow)
			if err != nil || !out.Complete || out.Discovery == nil || len(out.Discovery.Tools) != 2 || !strings.Contains(string(out.Discovery.Tools[0].InputSchema), "9007199254740993") {
				t.Fatal("schema number changed", out, err)
			}
			out, err = (Native{}).Invoke(context.Background(), Request{Configuration: config, Operation: "call", ToolName: "first", Input: json.RawMessage(`{"number":9007199254740993}`)}, allow)
			if err != nil || !out.Complete || !out.Dispatched || out.ErrorCode != "" {
				t.Fatal("raw result unavailable", out, err)
			}
			var body struct {
				Structured struct {
					ID   json.Number
					Echo struct{ Number json.Number }
				} `json:"structuredContent"`
				Vendor struct{ Exact json.Number } `json:"vendor_extension"`
			}
			if json.Unmarshal(out.Result, &body) != nil || body.Structured.ID.String() != "9007199254740993" || body.Structured.Echo.Number.String() != "9007199254740993" || body.Vendor.Exact.String() != "9007199254740993" {
				t.Fatal("result/input/unknown field lost precision", string(out.Result))
			}
		})
	}
}
