package integrationrun

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/integrations/mcpclient"
	"github.com/future-props-lab/fpl-core/internal/integrations/redact"
	"github.com/future-props-lab/fpl-core/internal/integrations/toolapi"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type Decrypter interface{ Decrypt(string) (string, error) }
type ExecutableResolver func(context.Context, string) (string, error)

type Native struct {
	Cipher            Decrypter
	ResolveExecutable ExecutableResolver
	// Provider-owned immutable baseline, never populated from an HTTP payload.
	// Configured MCP environment explicitly overrides it; host env is not read.
	BaseEnvironment map[string]string
	HTTP            toolapi.HTTPInvoker
	MCP             mcpclient.Invoker
}

func (n Native) Prepare(ctx context.Context, snapshot integrations.ExecutionSnapshot, request Request) (Invocation, error) {
	invocation, err := n.prepare(ctx, snapshot, request)
	if err != nil && request.Operation == "call" {
		// Original calls create a failed task receipt for local preparation
		// rejection too. Retrying that request ID must not become execution
		// merely because the environment or schema was repaired later.
		return rejectedInvocation{code: "integration_preparation_failed"}, nil
	}
	return invocation, err
}

func (n Native) prepare(ctx context.Context, snapshot integrations.ExecutionSnapshot, request Request) (Invocation, error) {
	if snapshot.Kind == "tool_api" && snapshot.Tool != nil {
		secret, err := n.decrypt(snapshot.SecretCiphertext)
		if err != nil {
			return nil, err
		}
		httpRequest, err := toolapi.Prepare(*snapshot.Tool, secret, request.Input)
		if err != nil {
			return nil, err
		}
		// Original validation exposes the authorized, credential-redacted
		// preview; only its stored summary is hidden for sensitive services.
		if request.Operation == "validate" {
			httpRequest.SensitiveResult = false
		}
		driver := n.HTTP
		if driver == nil {
			driver = toolapi.HTTP{}
		}
		return httpInvocation{request: httpRequest, driver: driver}, nil
	}
	if snapshot.Kind != "mcp" || snapshot.MCP == nil {
		return nil, fault.New(422, "invalid_integration", "集成执行快照无效")
	}
	if request.Operation == "call" {
		if err := toolapi.ValidateInput(snapshot.ToolSchema, request.Input); err != nil {
			return nil, err
		}
	}
	d := snapshot.MCP
	bearer, err := n.decrypt(snapshot.BearerCiphertext)
	if err != nil {
		return nil, err
	}
	headers, err := n.decryptMap(snapshot.HeadersCiphertext)
	if err != nil {
		return nil, err
	}
	environment, err := n.decryptMap(snapshot.EnvironmentCiphertext)
	if err != nil {
		return nil, err
	}
	config := mcpclient.Configuration{Transport: d.Transport, URL: d.URL, Arguments: slices.Clone(d.Arguments), Directory: d.CWD, Timeout: time.Duration(d.TimeoutMS) * time.Millisecond, Bearer: bearer, Headers: make(http.Header), SensitiveResult: d.SensitiveResult, Secrets: []string{bearer}}
	for key, value := range headers {
		config.Headers.Set(key, value)
		config.Secrets = append(config.Secrets, value)
	}
	// An explicit empty environment never inherits host account credentials.
	config.Environment = []string{}
	childEnvironment := map[string]string{}
	if d.Transport == "stdio" {
		for key, value := range n.BaseEnvironment {
			childEnvironment[key] = value
		}
	}
	for key, value := range environment {
		childEnvironment[key] = value
	}
	keys := make([]string, 0, len(childEnvironment))
	for key := range childEnvironment {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		config.Environment = append(config.Environment, key+"="+childEnvironment[key])
	}
	for _, value := range environment {
		config.Secrets = append(config.Secrets, value)
	}
	if d.Transport == "stdio" {
		if n.ResolveExecutable == nil {
			return nil, fault.New(503, "mcp_runtime_unavailable", "MCP 可执行文件解析端口未配置")
		}
		config.Executable, err = n.ResolveExecutable(ctx, d.Command)
		if err != nil {
			return nil, fault.New(503, "mcp_runtime_unavailable", "MCP 可执行文件不可用")
		}
	}
	driver := n.MCP
	if driver == nil {
		driver = mcpclient.Native{}
	}
	op := "call"
	if request.Operation == "validate" {
		op = "discover"
	}
	return mcpInvocation{request: mcpclient.Request{Configuration: config, Operation: op, ToolName: request.ToolName, Input: slices.Clone(request.Input)}, driver: driver}, nil
}

func (n Native) decrypt(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if n.Cipher == nil {
		return "", fault.New(503, "integration_credentials_unavailable", "集成凭据不可读")
	}
	plain, err := n.Cipher.Decrypt(value)
	if err != nil {
		return "", fault.New(503, "integration_credentials_unavailable", "集成凭据不可读")
	}
	return plain, nil
}

func (n Native) decryptMap(value string) (map[string]string, error) {
	plain, err := n.decrypt(value)
	if err != nil || plain == "" {
		return map[string]string{}, err
	}
	var out map[string]string
	if json.Unmarshal([]byte(plain), &out) != nil || out == nil {
		return nil, fault.New(503, "integration_credentials_unavailable", "集成凭据不可读")
	}
	return out, nil
}

type httpInvocation struct {
	request toolapi.HTTPRequest
	driver  toolapi.HTTPInvoker
}

func (p httpInvocation) Run(ctx context.Context, authorize func(context.Context) error) (Observation, error) {
	observed, err := p.driver.Invoke(ctx, p.request, authorize)
	out := Observation{Dispatched: observed.Dispatched, Complete: observed.Complete, OK: observed.Complete && observed.StatusCode >= 200 && observed.StatusCode < 300, ErrorCode: observed.ErrorCode, Preview: observed.Preview, ContentType: observed.ContentType}
	if observed.StatusCode > 0 {
		code := observed.StatusCode
		out.StatusCode = &code
	}
	if observed.StatusCode > 0 || observed.Preview != "" {
		out.Result, _ = json.Marshal(map[string]any{"status_code": observed.StatusCode, "content_type": observed.ContentType, "text": observed.Preview})
	}
	return out, err
}

func (p httpInvocation) RedactInput(raw json.RawMessage) (json.RawMessage, error) {
	return redact.JSON(raw, p.request.Secrets)
}

type mcpInvocation struct {
	request mcpclient.Request
	driver  mcpclient.Invoker
}

func (p mcpInvocation) Run(ctx context.Context, authorize func(context.Context) error) (Observation, error) {
	observed, err := p.driver.Invoke(ctx, p.request, authorize)
	out := Observation{Dispatched: observed.Dispatched, Complete: observed.Complete, OK: observed.Complete && observed.ErrorCode == "", ErrorCode: observed.ErrorCode, Discovery: observed.Discovery}
	// Preserve the source's successful protocol response, including isError.
	// A confirmed JSON-RPC error remains failed with its actual error result.
	if len(observed.Result) > 0 {
		out.Result, _ = json.Marshal(map[string]json.RawMessage{"result": observed.Result})
	}
	return out, err
}

func (p mcpInvocation) RedactInput(raw json.RawMessage) (json.RawMessage, error) {
	return redact.JSON(raw, p.request.Configuration.Secrets)
}
