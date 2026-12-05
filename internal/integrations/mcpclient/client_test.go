package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

type rpcInput struct {
	ID     json.RawMessage
	Method string
	Params struct {
		Cursor    string
		Name      string
		Arguments json.RawMessage
	}
}

func rpcReply(input rpcInput, mode string) any {
	result := any(nil)
	switch input.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": "2025-11-25", "serverInfo": map[string]any{"name": "synthetic-mcp", "version": "1"}, "capabilities": map[string]any{"tools": map[string]any{}}}
	case "tools/list":
		name, cursor := "first", "next"
		if input.Params.Cursor != "" {
			name, cursor = "second", ""
		}
		result = map[string]any{"tools": []any{map[string]any{"name": name, "description": "synthetic tool", "inputSchema": map[string]any{"type": "object"}}}, "nextCursor": cursor}
	case "tools/call":
		if mode == "large-number" {
			return map[string]any{"jsonrpc": "2.0", "id": input.ID, "result": map[string]any{"content": []any{}, "structuredContent": map[string]any{"id": json.Number("9007199254740993")}}}
		}
		if mode == "rpc-error" {
			return map[string]any{"jsonrpc": "2.0", "id": input.ID, "error": map[string]any{"code": -32602, "message": "synthetic-secret rejected", "data": map[string]any{"partial": "kept"}}}
		}
		result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "confirmed synthetic-secret"}}, "isError": mode == "tool-error"}
	default:
		return map[string]any{"jsonrpc": "2.0", "id": input.ID, "error": map[string]any{"code": -32601, "message": "not supported"}}
	}
	return map[string]any{"jsonrpc": "2.0", "id": input.ID, "result": result}
}

func TestNativeMCPHTTPDiscoveryCallAndConfirmedErrors(t *testing.T) {
	for _, mode := range []string{"success", "tool-error", "rpc-error"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" {
					w.WriteHeader(405)
					return
				}
				if r.Header.Get("Authorization") != "Bearer synthetic-secret" {
					t.Error("missing explicit credential")
				}
				var input rpcInput
				if json.NewDecoder(r.Body).Decode(&input) != nil {
					w.WriteHeader(400)
					return
				}
				if len(input.ID) == 0 {
					w.WriteHeader(202)
					return
				}
				if input.Method == "tools/call" {
					calls.Add(1)
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(rpcReply(input, mode))
			}))
			defer server.Close()
			config := Configuration{Transport: "streamable_http", URL: server.URL, Bearer: "synthetic-secret"}
			allow := func(context.Context) error { return nil }
			out, err := (Native{}).Invoke(context.Background(), Request{Configuration: config, Operation: "discover"}, allow)
			if err != nil || !out.Complete || out.Discovery == nil || len(out.Discovery.Tools) != 2 || out.Discovery.ServerName != "synthetic-mcp" {
				t.Fatalf("discovery=%+v err=%v", out, err)
			}
			out, err = (Native{}).Invoke(context.Background(), Request{Configuration: config, Operation: "call", ToolName: "first", Input: json.RawMessage(`{}`)}, allow)
			if err != nil || !out.Complete || !out.Dispatched || strings.Contains(string(out.Result), "synthetic-secret") || calls.Load() != 1 {
				t.Fatalf("call=%+v err=%v count=%d", out, err, calls.Load())
			}
			if mode != "success" && !out.IsError {
				t.Fatal("remote error became success", out)
			}
		})
	}
}

func TestNativeMCPCallDisconnectStaysUnknownWithoutRetry(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input rpcInput
		json.NewDecoder(r.Body).Decode(&input)
		if len(input.ID) == 0 {
			w.WriteHeader(202)
			return
		}
		if input.Method == "tools/call" {
			calls.Add(1)
			connection, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			connection.Close()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(rpcReply(input, "success"))
	}))
	defer server.Close()
	out, err := (Native{}).Invoke(context.Background(), Request{Configuration: Configuration{Transport: "streamable_http", URL: server.URL}, Operation: "call", ToolName: "first", Input: json.RawMessage(`{}`)}, func(context.Context) error { return nil })
	if err != nil || out.Complete || !out.Dispatched || calls.Load() != 1 {
		t.Fatalf("out=%+v err=%v calls=%d", out, err, calls.Load())
	}
}

func TestMCPStdioHelper(t *testing.T) {
	found := false
	for _, arg := range os.Args {
		if arg == "--mcp-synthetic-helper" {
			found = true
		}
	}
	if !found {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var input rpcInput
		if json.Unmarshal(scanner.Bytes(), &input) != nil {
			os.Exit(2)
		}
		if len(input.ID) == 0 {
			continue
		}
		if err := json.NewEncoder(os.Stdout).Encode(rpcReply(input, "success")); err != nil {
			os.Exit(3)
		}
	}
	os.Exit(0)
}

func TestNativeMCPStdioUsesRealSupervisedProtocol(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config := Configuration{Transport: "stdio", Executable: executable, Arguments: []string{"-test.run=^TestMCPStdioHelper$", "--", "--mcp-synthetic-helper"}, Environment: []string{"GORACE=atexit_sleep_ms=0", "FPL_SYNTHETIC=synthetic-secret"}}
	out, err := (Native{}).Invoke(context.Background(), Request{Configuration: config, Operation: "call", ToolName: "first", Input: json.RawMessage(`{"number":9007199254740993}`)}, func(context.Context) error { return nil })
	if err != nil || !out.Complete || !out.Dispatched || strings.Contains(string(out.Result), "synthetic-secret") {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

func TestNativeMCPRejectsRevokedOrMissingAuthorizationBeforeTransport(t *testing.T) {
	denied := errors.New("revoked")
	request := Request{Configuration: Configuration{Transport: "stdio", Executable: "/must-not-start"}, Operation: "discover"}
	if _, err := (Native{}).Invoke(context.Background(), request, func(context.Context) error { return denied }); !errors.Is(err, denied) {
		t.Fatal(err)
	}
	if _, err := (Native{}).Invoke(context.Background(), request, nil); err == nil {
		t.Fatal("missing authorization accepted")
	}
}

func TestNativeMCPPreservesConfirmedPrivateResultWhenAuthorizationIsRevoked(t *testing.T) {
	var revoked atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input rpcInput
		json.NewDecoder(r.Body).Decode(&input)
		if len(input.ID) == 0 {
			w.WriteHeader(202)
			return
		}
		if input.Method == "tools/call" {
			revoked.Store(true)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(rpcReply(input, "success"))
	}))
	defer server.Close()
	denied := errors.New("revoked")
	out, err := (Native{}).Invoke(context.Background(), Request{Configuration: Configuration{Transport: "streamable_http", URL: server.URL, Bearer: "synthetic-secret"}, Operation: "call", ToolName: "first", Input: json.RawMessage(`{}`)}, func(context.Context) error {
		if revoked.Load() {
			return denied
		}
		return nil
	})
	if !errors.Is(err, denied) || !out.Complete || !out.Dispatched || len(out.Result) == 0 || strings.Contains(string(out.Result), "synthetic-secret") {
		t.Fatal("confirmed private outcome discarded", out, err)
	}
}

func TestNativeMCPRefusesRoundedLargeIntegerResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input rpcInput
		json.NewDecoder(r.Body).Decode(&input)
		if len(input.ID) == 0 {
			w.WriteHeader(202)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(rpcReply(input, "large-number"))
	}))
	defer server.Close()
	out, err := (Native{}).Invoke(context.Background(), Request{Configuration: Configuration{Transport: "streamable_http", URL: server.URL}, Operation: "call", ToolName: "first", Input: json.RawMessage(`{}`)}, func(context.Context) error { return nil })
	if err != nil || out.Complete || out.ErrorCode != "mcp_numeric_precision_unavailable" || len(out.Result) > 0 {
		t.Fatal("rounded ID published", out, err)
	}
}
