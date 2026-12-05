// Package mcpclient adapts the official MCP SDK to account-independent, bounded
// invocations. Authorization, approval and durable attempts belong to callers.
package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const ResultLimit = 1 << 20
const FrameLimit = ResultLimit + (64 << 10)

// Configuration contains private execution inputs and must not enter task JSON.
// Executable is already resolved by the deployment, never looked up in PATH here.
type Configuration struct {
	Transport       string
	URL             string
	Executable      string
	Arguments       []string
	Directory       string
	Environment     []string
	Headers         http.Header
	Bearer          string
	Secrets         []string
	Timeout         time.Duration
	SensitiveResult bool
}
type Request struct {
	Configuration Configuration
	Operation     string // discover or call
	ToolName      string
	Input         json.RawMessage
}
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}
type Discovery struct {
	ServerName      string `json:"server_name"`
	ServerVersion   string `json:"server_version"`
	ProtocolVersion string `json:"protocol_version"`
	Tools           []Tool `json:"tools"`
}
type Observation struct {
	Dispatched bool
	Complete   bool
	IsError    bool
	ErrorCode  string
	Result     json.RawMessage
	Discovery  *Discovery
}
type Invoker interface {
	Invoke(context.Context, Request, func(context.Context) error) (Observation, error)
}
type Native struct{}

func (Native) Invoke(ctx context.Context, request Request, authorize func(context.Context) error) (out Observation, returned error) {
	if authorize == nil {
		return out, fault.New(503, "authorization_required", "集成当前授权端口未连接")
	}
	config := request.Configuration
	config.Arguments, config.Environment, config.Secrets = slices.Clone(config.Arguments), slices.Clone(config.Environment), slices.Clone(config.Secrets)
	config.Headers = config.Headers.Clone()
	config.Secrets = append(config.Secrets, config.Bearer)
	for _, values := range config.Headers {
		config.Secrets = append(config.Secrets, values...)
	}
	for _, entry := range config.Environment {
		if _, value, ok := strings.Cut(entry, "="); ok {
			config.Secrets = append(config.Secrets, value)
		}
	}
	if config.Timeout == 0 {
		config.Timeout = 30 * time.Second
	}
	if config.Timeout < time.Second || config.Timeout > 120*time.Second || request.Operation != "discover" && request.Operation != "call" {
		out.ErrorCode = "invalid_mcp_request"
		return
	}
	var input map[string]any
	if request.Operation == "call" {
		if request.ToolName == "" || len(request.Input) > ResultLimit {
			out.ErrorCode = "invalid_mcp_request"
			return
		}
		decoder := json.NewDecoder(bytes.NewReader(request.Input))
		decoder.UseNumber()
		if decoder.Decode(&input) != nil || input == nil {
			out.ErrorCode = "invalid_mcp_request"
			return
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			out.ErrorCode = "invalid_mcp_request"
			return
		}
	}
	ctx, cancel := context.WithTimeout(ctx, config.Timeout)
	defer cancel()
	if err := authorize(ctx); err != nil {
		return out, err
	}
	var dispatched atomic.Bool
	client := mcp.NewClient(&mcp.Implementation{Name: "fpl-core", Version: "native-1"}, &mcp.ClientOptions{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Capabilities:   &mcp.ClientCapabilities{},
		MultiRoundTrip: &mcp.MultiRoundTripOptions{Disabled: true},
	})
	client.AddSendingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if err := authorize(ctx); err != nil {
				return nil, err
			}
			if method == "tools/call" || request.Operation == "discover" {
				dispatched.Store(true)
			}
			return next(ctx, method, req)
		}
	})
	capture := newWireCapture()
	transport, cleanup, err := connectTransport(ctx, config, capture)
	if err != nil {
		out.ErrorCode = "mcp_transport_unavailable"
		return
	}
	defer func() {
		if err := cleanup(); err != nil {
			out.ErrorCode = "mcp_cleanup_unconfirmed"
			out.Complete = false
		}
	}()
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		out.Dispatched = dispatched.Load()
		out.ErrorCode = "mcp_connect_failed"
		return
	}
	defer session.Close()
	if request.Operation == "discover" {
		out = discover(ctx, session, config, dispatched.Load(), capture)
	} else {
		out = call(ctx, session, request.ToolName, input, config, &dispatched, capture)
	}
	if err := authorize(ctx); err != nil {
		return out, err
	}
	return out, nil
}
