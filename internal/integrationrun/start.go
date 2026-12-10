package integrationrun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func normalizeRequest(request Request) (Request, string, error) {
	if request.Kind != "tool_api" && request.Kind != "mcp" || request.Operation != "call" && request.Operation != "validate" || request.ResourceID == "" || request.ExpectedRevision < 0 || utf8.RuneCountInString(request.RequestID) < 1 || utf8.RuneCountInString(request.RequestID) > 128 || request.Kind == "tool_api" && request.ToolName != "" || request.Operation == "call" && request.Kind == "mcp" && (request.ToolName == "" || utf8.RuneCountInString(request.ToolName) > 240) || request.Operation == "validate" && request.ToolName != "" {
		return request, "", fault.New(422, "invalid_integration_request", "集成请求无效")
	}
	if len(request.Input) == 0 {
		request.Input = json.RawMessage(`{}`)
	}
	if len(request.Input) > 1<<20 {
		return request, "", fault.New(413, "integration_input_too_large", "集成输入超过限制")
	}
	var input map[string]json.RawMessage
	if json.Unmarshal(request.Input, &input) != nil || input == nil {
		return request, "", fault.New(422, "invalid_integration_input", "集成输入必须是 JSON 对象")
	}
	var compact bytes.Buffer
	if json.Compact(&compact, request.Input) != nil {
		return request, "", fault.New(422, "invalid_integration_input", "集成输入无效")
	}
	request.Input = append(json.RawMessage(nil), compact.Bytes()...)
	sum := sha256.Sum256(request.Input)
	return request, hex.EncodeToString(sum[:]), nil
}

// Start detaches only after successful admission. Preparation cancellation does
// not start a task; losing the browser after admission only stops its wait.
func (m *Manager) Start(ctx context.Context, authority Authority, request Request) (protocol.Task, *Handle, error) {
	if m.deps.Tasks == nil || m.deps.Repository == nil || m.deps.Preparer == nil || m.deps.Admit == nil || authority.Authorize == nil || authority.CredentialID == "" {
		return protocol.Task{}, nil, fault.New(503, "integration_executor_unavailable", "集成执行端口未装配")
	}
	request, inputHash, err := normalizeRequest(request)
	if err != nil {
		return protocol.Task{}, nil, err
	}
	if err = m.reserve(); err != nil {
		return protocol.Task{}, nil, err
	}
	transferred := false
	defer func() {
		if !transferred {
			m.release()
		}
	}()
	preparing, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.ctx, cancel)
	defer func() { stop(); cancel() }()
	if err = authority.Authorize(preparing); err != nil {
		return protocol.Task{}, nil, err
	}
	if previous, err := m.deps.Tasks.Find(preparing, "core", "", request.RequestID); err == nil {
		if err = sameRequest(previous, request, inputHash); err != nil {
			return protocol.Task{}, nil, err
		}
		if err = authority.Authorize(preparing); err != nil {
			return protocol.Task{}, nil, err
		}
		return previous.Public(), m.active(previous.ID), nil
	} else if !isMissing(err) {
		return protocol.Task{}, nil, err
	}
	snapshot, err := m.deps.Repository.LoadExecution(preparing, request.Kind, request.ResourceID, request.ToolName)
	missingTool := false
	if err != nil && isMissing(err) && request.Kind == "mcp" && request.Operation == "call" {
		// A retained server with a missing tool is a rejected call, not a
		// missing integration. Bind that failure so a later discovery cannot
		// silently turn a retry of the same approved request into execution.
		snapshot, err = m.deps.Repository.LoadExecution(preparing, request.Kind, request.ResourceID, "")
		missingTool = err == nil
	}
	if err != nil {
		return protocol.Task{}, nil, err
	}
	var invocation Invocation
	if missingTool {
		invocation = rejectedInvocation{code: "mcp_tool_not_found"}
	} else if request.Operation == "call" && (snapshot.Revision != request.ExpectedRevision || !snapshot.Enabled) {
		code := "revision_conflict"
		if !snapshot.Enabled {
			code = "integration_disabled"
		}
		invocation = rejectedInvocation{code: code}
	} else {
		invocation, err = m.deps.Preparer.Prepare(preparing, snapshot, request)
	}
	if err != nil {
		if request.Operation == "validate" {
			return m.preflightValidation(preparing, authority, snapshot)
		}
		return protocol.Task{}, nil, err
	}
	if err = authority.Authorize(preparing); err != nil {
		return protocol.Task{}, nil, err
	}
	_, rejected := invocation.(rejectedInvocation)
	if err = m.deps.Repository.CheckExecution(preparing, snapshot, request.Operation == "call" && !rejected); err != nil {
		return protocol.Task{}, nil, err
	}
	params, err := taskParameters(request, snapshot, invocation, inputHash)
	if err != nil {
		return protocol.Task{}, nil, err
	}
	model := request.Kind
	if request.Operation == "call" {
		model += ".call"
	}
	execution := taskstore.Request{RequestID: request.RequestID, ApplicationID: "core", Kind: "integration", Capability: "tools", ConnectionID: request.ResourceID, Model: model, Prompt: snapshot.Name, Parameters: params}
	binding := taskstore.IntegrationBinding{Version: 1, Kind: request.Kind, Operation: request.Operation, ResourceID: snapshot.ID, Revision: snapshot.Revision, ToolName: request.ToolName}
	m.mu.Lock()
	if m.closed || m.ctx.Err() != nil {
		m.mu.Unlock()
		return protocol.Task{}, nil, fault.New(409, "core_stopping", "集成执行器正在退出")
	}
	task, owned, err := m.deps.Admit(taskstore.WithCredential(preparing, authority.CredentialID), execution, binding)
	if err != nil || owned == nil {
		entry := m.entries[task.ID]
		m.mu.Unlock()
		if err != nil {
			return protocol.Task{}, nil, err
		}
		if entry != nil {
			return task.Public(), &Handle{job: entry}, nil
		}
		return task.Public(), nil, nil
	}
	jobCtx, jobCancel := context.WithCancel(m.ctx)
	entry := &job{owned: owned, cancel: jobCancel, done: make(chan struct{}), operation: request}
	m.entries[task.ID] = entry
	transferred = true
	go m.execute(jobCtx, entry, authority, snapshot, invocation)
	m.mu.Unlock()
	return task.Public(), &Handle{job: entry, newlyOwned: true}, nil
}

func (m *Manager) active(id string) *Handle {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry := m.entries[id]; entry != nil {
		return &Handle{job: entry}
	}
	return nil
}

func taskParameters(request Request, snapshot integrations.ExecutionSnapshot, invocation Invocation, hash string) (map[string]any, error) {
	if request.Operation == "validate" {
		return map[string]any{"operation": "validate", "revision": snapshot.Revision, "native_input_sha256": hash}, nil
	}
	raw, err := invocation.RedactInput(request.Input)
	if err != nil {
		return nil, err
	}
	var input any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err = decoder.Decode(&input); err != nil {
		return nil, err
	}
	out := map[string]any{"expected_revision": request.ExpectedRevision, "input": input, "native_input_sha256": hash}
	if request.Kind == "mcp" {
		out["tool_name"] = request.ToolName
	}
	return out, nil
}

func sameRequest(task taskstore.Task, request Request, inputHash string) error {
	model := request.Kind
	if request.Operation == "call" {
		model += ".call"
	}
	if taskstore.ExecutionOwner(task) != taskstore.IntegrationOwner || task.Request.ApplicationID != "core" || task.Request.Model != model || task.Request.ConnectionID != request.ResourceID || task.Request.Parameters["native_input_sha256"] != inputHash || task.Request.Parameters["tool_name"] != nil && task.Request.Parameters["tool_name"] != request.ToolName {
		return fault.New(409, "idempotency_conflict", "请求编号已绑定其他任务；不会重新提交")
	}
	if request.Operation == "call" {
		prior, err := json.Marshal(task.Request.Parameters["expected_revision"])
		current, _ := json.Marshal(request.ExpectedRevision)
		if err != nil || !bytes.Equal(prior, current) {
			return fault.New(409, "idempotency_conflict", "请求编号已绑定其他修订；不会重新提交")
		}
	}
	return nil
}

func isMissing(err error) bool {
	problem, ok := err.(*fault.Error)
	return ok && problem.Status == 404
}
