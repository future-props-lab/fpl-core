package assistantturn

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// PrepareTools binds only the current account's operation/integration/pin ports.
// Every mutation is a durable proposal; this adapter never executes approval
// effects or lets an unknown operation choose an HTTP target.
func PrepareTools(ctx context.Context, scope Scope, owned assistant.OwnedRun, detail protocol.AssistantRunDetail, input protocol.AssistantRunInput, images codeagents.ImageProcessor) (Prepared, error) {
	snapshots := map[string]json.RawMessage{}
	for _, capability := range input.Capabilities {
		if !strings.HasPrefix(capability, "skill:") {
			continue
		}
		id := strings.TrimPrefix(capability, "skill:")
		if _, ok := snapshots[id]; ok {
			continue
		}
		if scope.Skills == nil {
			return Prepared{}, fault.New(503, "skill_snapshot_unavailable", "会话Skill快照端口未连接")
		}
		value, err := scope.Skills.Load(ctx, id)
		if err != nil {
			return Prepared{}, err
		}
		if err = value.Validate(); err != nil {
			return Prepared{}, err
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return Prepared{}, err
		}
		snapshots[id] = raw
	}
	tools := turnTools{scope: scope, owned: owned, input: input, skills: snapshots, images: images}
	out := Prepared{Skills: snapshots, MayWrite: scope.MayWrite, Tool: tools.call}
	if images != nil {
		out.SaveImage = func(ctx context.Context, item string, reader io.Reader, n int64) (json.RawMessage, error) {
			return owned.SaveGeneratedImage(ctx, item, reader, n, images)
		}
		out.ImageReceipt = owned.GeneratedImageReceipt
	}
	return out, nil
}

type turnTools struct {
	scope  Scope
	owned  assistant.OwnedRun
	input  protocol.AssistantRunInput
	skills map[string]json.RawMessage
	images codeagents.ImageProcessor
}

func (t turnTools) propose(ctx context.Context, name string, args json.RawMessage) (codeagents.DialogueToolResult, error) {
	if t.input.Mode != "agent" || !t.scope.MayWrite {
		return codeagents.DialogueToolResult{}, fault.New(403, "write_tool_forbidden", "当前运行只读")
	}
	proposal, err := t.owned.Propose(ctx, name, args)
	if err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	value, err := json.Marshal(map[string]any{"waiting_approval": proposal})
	return codeagents.DialogueToolResult{Result: value, Paused: true}, err
}

func (t turnTools) call(ctx context.Context, name string, args json.RawMessage) (codeagents.DialogueToolResult, error) {
	if err := assistant.ValidateDialogueTool(name, args); err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	if err := t.scope.Authorize(ctx); err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	if err := t.owned.CheckRunning(ctx); err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	var result any
	switch name {
	case "present_artifact":
		return codeagents.DialogueToolResult{Result: append(json.RawMessage(nil), args...)}, nil
	case "files":
		files, err := t.scope.Records.FileList(ctx, t.scope.Conversation)
		if err != nil {
			return codeagents.DialogueToolResult{}, err
		}
		result = files
	case "read_file":
		var b struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(args, &b); err != nil {
			return codeagents.DialogueToolResult{}, err
		}
		value, err := t.scope.Records.ReadToolFile(ctx, t.scope.Conversation, b.Kind, b.Name, t.images)
		return codeagents.DialogueToolResult{Result: value}, err
	case "write_file":
		return t.propose(ctx, "write_work_file", args)
	case "ask_user":
		var values map[string]json.RawMessage
		if err := json.Unmarshal(args, &values); err != nil {
			return codeagents.DialogueToolResult{}, err
		}
		values["tool_call_id"], _ = json.Marshal(rand.Text())
		raw, err := json.Marshal(values)
		if err != nil {
			return codeagents.DialogueToolResult{}, err
		}
		question, err := t.owned.Ask(ctx, raw)
		return codeagents.DialogueToolResult{Result: question, Paused: err == nil}, err
	case "operations":
		if t.scope.Operations == nil {
			return codeagents.DialogueToolResult{}, fault.New(503, "operation_catalog_unavailable", "业务读取目录端口未连接")
		}
		var b struct {
			Resource string `json:"resource"`
		}
		json.Unmarshal(args, &b)
		items, err := t.scope.Operations.Catalog(ctx, b.Resource)
		if err != nil {
			return codeagents.DialogueToolResult{}, err
		}
		if b.Resource == "" {
			summaries := make([]map[string]any, 0, len(items))
			for _, item := range items {
				summaries = append(summaries, map[string]any{"id": item.ID, "resource": item.Resource, "method": item.Method, "summary": item.Summary})
			}
			result = map[string]any{"items": summaries}
		} else {
			result = map[string]any{"items": items}
		}
	case "call":
		return t.callOperation(ctx, args)
	case "integrations":
		items, err := t.integrations(ctx)
		if err != nil {
			return codeagents.DialogueToolResult{}, err
		}
		result = map[string]any{"items": items}
	case "integration":
		return t.proposeIntegration(ctx, args)
	case "skill":
		return t.readSkill(ctx, args)
	default:
		return codeagents.DialogueToolResult{}, fault.New(422, "unsupported_tool", "工具未声明")
	}
	if err := t.scope.Authorize(ctx); err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	raw, err := json.Marshal(result)
	return codeagents.DialogueToolResult{Result: raw}, err
}

func (t turnTools) callOperation(ctx context.Context, args json.RawMessage) (codeagents.DialogueToolResult, error) {
	if t.scope.Operations == nil {
		return codeagents.DialogueToolResult{}, fault.New(503, "operation_catalog_unavailable", "业务读取目录端口未连接")
	}
	var call protocol.AssistantOperationCall
	if err := json.Unmarshal(args, &call); err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	parts := strings.SplitN(call.Operation, ".", 2)
	if len(parts) != 2 {
		return codeagents.DialogueToolResult{}, fault.New(422, "unsupported_tool", "业务操作未声明")
	}
	items, err := t.scope.Operations.Catalog(ctx, parts[0])
	if err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	var operation *protocol.AssistantOperationDescriptor
	for _, item := range items {
		if item.ID == call.Operation {
			v := item
			operation = &v
			break
		}
	}
	if operation == nil {
		return codeagents.DialogueToolResult{}, fault.New(422, "unsupported_tool", "提供方未声明此操作")
	}
	if operation.Method != "GET" {
		return t.propose(ctx, "fpl_operation:"+call.Operation, call.Arguments)
	}
	result, err := t.scope.Operations.Read(ctx, call)
	if err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	if err = t.scope.Authorize(ctx); err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	raw, err := json.Marshal(result)
	return codeagents.DialogueToolResult{Result: raw}, err
}

func (t turnTools) integrations(ctx context.Context) ([]any, error) {
	items := []any{}
	for _, capability := range t.input.Capabilities {
		parts := strings.SplitN(capability, ":", 2)
		if len(parts) != 2 || parts[0] != "toolapi" && parts[0] != "mcp" {
			continue
		}
		if t.scope.Integrations == nil {
			return nil, fault.New(503, "integration_unavailable", "当前集成事实端口未连接")
		}
		kind := "tool-apis"
		if parts[0] == "mcp" {
			kind = "mcp"
		}
		meta, err := t.scope.Integrations.Record(ctx, kind, parts[1])
		if err != nil {
			return nil, err
		}
		if parts[0] == "toolapi" {
			items = append(items, meta)
			continue
		}
		tools, err := t.scope.Integrations.MCPTools(ctx, parts[1])
		if err != nil {
			return nil, err
		}
		items = append(items, map[string]any{"id": capability, "server": meta, "tools": map[string]any{"items": tools}})
	}
	return items, nil
}

func (t turnTools) proposeIntegration(ctx context.Context, args json.RawMessage) (codeagents.DialogueToolResult, error) {
	var b struct {
		ID       string          `json:"id"`
		Tool     string          `json:"tool"`
		Revision int64           `json:"revision"`
		Input    json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(args, &b); err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	selected := false
	for _, id := range t.input.Capabilities {
		if id == b.ID {
			selected = true
			break
		}
	}
	if !selected {
		return codeagents.DialogueToolResult{}, fault.New(403, "unsupported_tool", "集成未选择")
	}
	var action string
	if strings.HasPrefix(b.ID, "toolapi:") {
		action = "tool_api:" + strings.TrimPrefix(b.ID, "toolapi:")
	} else if strings.HasPrefix(b.ID, "mcp:") && b.Tool != "" {
		action = b.ID + ":" + b.Tool
	} else {
		return codeagents.DialogueToolResult{}, fault.New(422, "invalid_arguments", "集成类型或MCP工具名无效")
	}
	raw, err := json.Marshal(map[string]any{"input": b.Input, "revision": b.Revision})
	if err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	return t.propose(ctx, action, raw)
}

func (t turnTools) readSkill(ctx context.Context, args json.RawMessage) (codeagents.DialogueToolResult, error) {
	var b struct {
		ID      string `json:"id"`
		Version string `json:"version"`
		Path    string `json:"path"`
	}
	if err := json.Unmarshal(args, &b); err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	snapshot, ok := t.skills[b.ID]
	if !ok {
		return codeagents.DialogueToolResult{}, fault.New(403, "unsupported_tool", "Skill未选择或未固定到本轮")
	}
	if b.Path == "" {
		return codeagents.DialogueToolResult{Result: append(json.RawMessage(nil), snapshot...)}, nil
	}
	var version struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(snapshot, &version); err != nil {
		return codeagents.DialogueToolResult{}, err
	}
	if b.Version != version.Version {
		return codeagents.DialogueToolResult{}, fault.New(403, "unsupported_tool", "Skill版本与运行快照不符")
	}
	if t.scope.Skills == nil {
		return codeagents.DialogueToolResult{}, fault.New(503, "skill_snapshot_unavailable", "会话Skill端口未连接")
	}
	raw, err := t.scope.Skills.Read(ctx, b.ID, b.Version, b.Path)
	if err == nil {
		err = t.scope.Authorize(ctx)
	}
	return codeagents.DialogueToolResult{Result: raw}, err
}
