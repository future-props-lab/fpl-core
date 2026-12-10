package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/assistantaction"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/integrationrun"
	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type assistantIntegrationRunner interface {
	ExecuteOwned(context.Context, integrationrun.Authority, integrationrun.Request) (integrationrun.ExecutionResult, error)
}

// This adapter retains only the authenticated session identity. The integration
// manager owns its account, secrets, HTTP/stdio drivers and durable task facts.
type assistantIntegrationEffects struct {
	account   string
	session   identity.Session
	authorize func(context.Context) error
	runner    assistantIntegrationRunner
}

func newAssistantIntegrationEffects(t *tenants.Tenant, session identity.Session, authorize func(context.Context) error) assistantaction.IntegrationExecutor {
	p := assistantIntegrationEffects{session: identity.Session{AccountID: session.AccountID, Digest: session.Digest, Kind: session.Kind, Audience: session.Audience, MustChangePassword: session.MustChangePassword}, authorize: authorize}
	if t != nil {
		p.account = t.AccountID
		if t.IntegrationJobs != nil {
			p.runner = t.IntegrationJobs
		}
	}
	return p
}

func assistantIntegrationTool(tool string) (kind, id, name string, ok bool) {
	parts := strings.SplitN(tool, ":", 3)
	if len(parts) < 2 || parts[1] == "" || len(parts[1]) > 200 || !utf8.ValidString(tool) {
		return
	}
	for _, r := range parts[1] {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return
		}
	}
	switch parts[0] {
	case "tool_api":
		if len(parts) != 2 {
			return
		}
		return "tool_api", parts[1], "", true
	case "mcp":
		if len(parts) != 3 || parts[2] == "" || utf8.RuneCountInString(parts[2]) > 240 {
			return
		}
		for _, r := range parts[2] {
			if unicode.IsControl(r) {
				return
			}
		}
		return "mcp", parts[1], parts[2], true
	}
	return
}

func (p assistantIntegrationEffects) check(ctx context.Context) error {
	if p.runner == nil || p.authorize == nil || p.account == "" {
		return fault.New(503, "action_unavailable", "集成执行端口未连接")
	}
	if p.session.Kind != "browser" || p.session.Digest == "" || p.session.AccountID != p.account || p.session.Audience == "" || p.session.MustChangePassword {
		return fault.New(403, "browser_session_required", "集成审批执行需要本账号的原浏览器会话")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.authorize(ctx)
}

func (p assistantIntegrationEffects) Available(ctx context.Context, tool string) bool {
	_, _, _, ok := assistantIntegrationTool(tool)
	return ok && p.check(ctx) == nil
}

func (p assistantIntegrationEffects) Execute(ctx context.Context, owned assistant.OwnedAction) (json.RawMessage, string, error) {
	kind, id, tool, ok := assistantIntegrationTool(owned.ToolName())
	if !ok || owned.ID() == "" {
		return nil, "failed", fault.New(422, "invalid_integration_request", "批准的集成操作无效")
	}
	// The assistant's approval DTO is input+revision, not the HTTP call DTO.
	// Missing revision cannot silently approve revision zero. RawMessage keeps
	// nested integer/decimal values intact through to the protocol owner.
	var args map[string]json.RawMessage
	if json.Unmarshal(owned.Arguments(), &args) != nil || args == nil || len(args) != 2 || args["revision"] == nil || args["input"] == nil {
		return nil, "failed", fault.New(422, "invalid_integration_request", "集成批准参数需要 input 与明确 revision")
	}
	requestID, _ := json.Marshal(owned.ID())
	callFields := map[string]json.RawMessage{"request_id": requestID, "expected_revision": args["revision"], "input": args["input"]}
	if kind == "mcp" {
		callFields["tool_name"], _ = json.Marshal(tool)
	}
	callRaw, err := json.Marshal(callFields)
	if err != nil {
		return nil, "failed", fault.New(422, "invalid_integration_request", "集成批准参数无效")
	}
	call, err := integrations.ParseCall(kind, callRaw)
	if err != nil {
		return nil, "failed", err
	}
	guard := func(ctx context.Context) error {
		if err := p.check(ctx); err != nil {
			return err
		}
		return owned.CheckRunning(ctx)
	}
	if err := guard(ctx); err != nil {
		return nil, "unknown", fault.New(503, "operation_unconfirmed", "原操作授权或领取已失效；不推断旧集成任务结果，也不会重新提交")
	}
	result, _ := p.runner.ExecuteOwned(ctx, integrationrun.Authority{CredentialID: p.session.Digest, Authorize: guard}, integrationrun.Request{RequestID: owned.ID(), Kind: kind, Operation: "call", ResourceID: id, ToolName: tool, ExpectedRevision: call.ExpectedRevision, Input: append(json.RawMessage(nil), call.Input...)})
	body, marshalErr := json.Marshal(struct {
		TaskID string              `json:"task_id"`
		Result json.RawMessage     `json:"result"`
		Error  *protocol.TaskError `json:"error,omitempty"`
	}{result.TaskID, result.Result, result.Error})
	if marshalErr != nil {
		return nil, "unknown", fault.New(503, "operation_unconfirmed", "集成回执无法投影，原任务保留供核对")
	}
	// A genuine outcome survives later cleanup, cancellation and revocation.
	// Unknown errors never manufacture a failed remote acknowledgement.
	if result.Status == "completed" || result.Status == "failed" {
		return body, result.Status, nil
	}
	return body, "unknown", fault.New(503, "operation_unconfirmed", "集成结果尚未确认，保留原任务与已有输出；不会自动重新提交")
}
