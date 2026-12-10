// Package assistantaction owns approved file and script effects in background.
// Unavailable effects stay approved and unclaimed.
package assistantaction

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type ScriptProcessor interface {
	ScriptAvailable() bool
	RunScript(context.Context, protocol.AssistantScriptPlan, func(context.Context, string) error, func(context.Context) error) (protocol.AssistantScriptResult, error)
}
type OperationExecutor interface {
	Available(context.Context, string) bool
	Execute(context.Context, assistant.OwnedAction) (json.RawMessage, error)
}

// IntegrationExecutor projects the account-owned controller's actual outcome;
// a failed/unknown remote invocation is not a completed approval effect.
type IntegrationExecutor interface {
	Available(context.Context, string) bool
	Execute(context.Context, assistant.OwnedAction) (json.RawMessage, string, error)
}

type Scope struct {
	AccountID, Conversation string
	Authorize               func(context.Context) error
	Claim                   func(context.Context, string, func(string) bool) (assistant.OwnedAction, json.RawMessage, error)
	Scripts                 ScriptProcessor
	Operations              OperationExecutor
	Integrations            IntegrationExecutor
}
type key struct{ account, conversation, id string }
type job struct {
	cancel      context.CancelFunc
	done        chan struct{}
	result      json.RawMessage
	err         error
	outputMu    sync.Mutex
	output      strings.Builder
	outputRunes int
}
type Manager struct {
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	closed  bool
	entries map[key]*job
	wg      sync.WaitGroup
	errors  []error
	pending map[key]*pendingDelivery
	slots   chan struct{}
}

func New() *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{ctx: ctx, cancel: cancel, entries: map[key]*job{}, pending: map[key]*pendingDelivery{}, slots: make(chan struct{}, 64)}
}

// Execute waits for a background effect. A disconnected HTTP client stops
// waiting; it cannot implicitly cancel or replay a committed operation.
func (m *Manager) Execute(ctx context.Context, scope Scope, id string) (json.RawMessage, error) {
	task, err := m.begin(ctx, scope, id)
	if err != nil {
		return nil, err
	}
	return wait(ctx, task)
}
func (m *Manager) begin(ctx context.Context, scope Scope, id string) (*job, error) {
	if scope.AccountID == "" || scope.Conversation == "" || id == "" || scope.Authorize == nil || scope.Claim == nil {
		return nil, fault.New(503, "action_unavailable", "操作身份或执行端口未连接")
	}
	if err := scope.Authorize(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, fault.New(409, "core_stopping", "操作执行器正在退出")
	}
	if len(m.pending) >= cap(m.slots) {
		m.mu.Unlock()
		return nil, fault.New(503, "action_unavailable", "动作结果仍待本地交付，暂不接收新操作")
	}
	select {
	case m.slots <- struct{}{}:
	default:
		m.mu.Unlock()
		return nil, fault.New(503, "action_unavailable", "操作执行器繁忙")
	}
	m.wg.Add(1)
	m.mu.Unlock()
	preparing, cancelPreparation := context.WithCancel(ctx)
	stop := context.AfterFunc(m.ctx, cancelPreparation)
	owned, _, err := scope.Claim(preparing, id, func(name string) bool {
		if assistant.WorkFileAction(name) {
			return true
		}
		if name == "run_script" {
			return scope.Scripts != nil && scope.Scripts.ScriptAvailable()
		}
		if integrationTool(name) {
			return scope.Integrations != nil && scope.Integrations.Available(preparing, name)
		}
		return strings.HasPrefix(name, "fpl_operation:") && scope.Operations != nil && scope.Operations.Available(preparing, name)
	})
	stop()
	cancelPreparation()
	if err != nil {
		m.release()
		return nil, err
	}
	m.mu.Lock()
	running, cancel := context.WithCancel(m.ctx)
	task := &job{cancel: cancel, done: make(chan struct{})}
	k := key{scope.AccountID, scope.Conversation, id}
	m.entries[k] = task
	go m.execute(running, k, task, owned, scope.Scripts, scope.Operations, scope.Integrations)
	m.mu.Unlock()
	return task, nil
}
func wait(ctx context.Context, task *job) (json.RawMessage, error) {
	select {
	case <-task.done:
		return append(json.RawMessage(nil), task.result...), task.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (m *Manager) execute(ctx context.Context, k key, task *job, owned assistant.OwnedAction, scripts ScriptProcessor, operations OperationExecutor, integrations IntegrationExecutor) {
	defer m.release()
	defer close(task.done)
	defer task.cancel()
	defer func() {
		m.mu.Lock()
		if m.entries[k] == task {
			delete(m.entries, k)
		}
		m.mu.Unlock()
	}()
	result, status, err := executeEffect(ctx, task, owned, scripts, operations, integrations)
	if err != nil {
		status = "unknown"
		message := "执行中断或结果待核实；不会自动重试"
		code := "operation_unconfirmed"
		var problem *fault.Error
		if ctx.Err() == nil && errors.As(err, &problem) && problem.Code != "operation_unconfirmed" {
			status = "failed"
			message = problem.Detail
			code = problem.Code
		}
		// The executor may return a confirmed partial observation alongside an
		// error. Preserve its JSON numbers and nested raw values; only the
		// established error envelope fields are supplied by this manager.
		fields := map[string]json.RawMessage{}
		_ = json.Unmarshal(result, &fields)
		if fields == nil {
			fields = map[string]json.RawMessage{}
		}
		fields["code"], _ = json.Marshal(code)
		fields["message"], _ = json.Marshal(message)
		result, _ = json.Marshal(fields)
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	task.result, err = owned.Finish(cleanup, status, result)
	if err != nil {
		m.mu.Lock()
		if owned.OutcomePending() {
			m.pending[k] = &pendingDelivery{owned: owned}
		} else {
			m.errors = append(m.errors, err)
		}
		m.mu.Unlock()
		task.err = fault.New(503, "operation_unconfirmed", "操作结果暂未确认；请读取原记录核对，不要重提")
	}
}
func (m *Manager) Cancel(ctx context.Context, scope Scope, id string) (json.RawMessage, error) {
	if scope.Authorize == nil {
		return nil, fault.New(403, "forbidden", "操作身份端口未连接")
	}
	if err := scope.Authorize(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	task := m.entries[key{scope.AccountID, scope.Conversation, id}]
	m.mu.Unlock()
	if task == nil {
		return nil, fault.New(409, "action_not_running", "此操作没有当前执行器持有的运行；请读取原记录核对")
	}
	task.cancel()
	return wait(ctx, task)
}
func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	deliveryErr := m.Flush(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	return errors.Join(append(append([]error{}, m.errors...), deliveryErr)...)
}

func (m *Manager) release() { <-m.slots; m.wg.Done() }

func integrationTool(name string) bool {
	return strings.HasPrefix(name, "tool_api:") || strings.HasPrefix(name, "mcp:")
}

func executeEffect(ctx context.Context, task *job, owned assistant.OwnedAction, scripts ScriptProcessor, operations OperationExecutor, integrations IntegrationExecutor) (json.RawMessage, string, error) {
	if assistant.WorkFileAction(owned.ToolName()) {
		result, err := owned.ExecuteWorkFile(ctx)
		return result, "completed", err
	}
	if strings.HasPrefix(owned.ToolName(), "fpl_operation:") && operations != nil {
		result, err := operations.Execute(ctx, owned)
		return result, "completed", err
	}
	if integrationTool(owned.ToolName()) && integrations != nil {
		return integrations.Execute(ctx, owned)
	}
	if owned.ToolName() != "run_script" || scripts == nil {
		return nil, "failed", fault.New(503, "action_unavailable", "操作执行器未连接")
	}
	plan, err := owned.PrepareScript(ctx)
	if err != nil {
		return nil, "failed", err
	}
	result, err := scripts.RunScript(ctx, plan, task.publish, owned.CheckRunning)
	raw, encodeErr := json.Marshal(result)
	if encodeErr != nil {
		return nil, "unknown", encodeErr
	}
	if validationErr := assistant.ValidateScriptResult(raw); validationErr != nil {
		return nil, "unknown", validationErr
	}
	if err != nil {
		return raw, "unknown", err
	}
	status := "completed"
	if result.ExitCode != 0 || result.Truncated {
		status = "failed"
	}
	return raw, status, nil
}
func (task *job) publish(ctx context.Context, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n := utf8.RuneCountInString(text)
	task.outputMu.Lock()
	defer task.outputMu.Unlock()
	if !utf8.ValidString(text) || task.outputRunes+n > 1<<20 {
		return fault.New(503, "operation_unconfirmed", "脚本输出超过契约限制")
	}
	task.outputRunes += n
	task.output.WriteString(text)
	return nil
}
func (task *job) progress(cursor int) (string, int) {
	task.outputMu.Lock()
	defer task.outputMu.Unlock()
	text := task.output.String()
	return text[cursor:], len(text)
}

// Stream coalesces progress from bounded memory. Slow/disconnected readers do
// not block or cancel the background script; its complete result stays durable.
func (m *Manager) Stream(ctx context.Context, scope Scope, id string, onOutput func(string) error) (json.RawMessage, error) {
	task, err := m.begin(ctx, scope, id)
	if err != nil {
		return nil, err
	}
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	cursor := 0
	emit := func() error {
		text, next := task.progress(cursor)
		cursor = next
		if text != "" && onOutput != nil {
			return onOutput(text)
		}
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			if err = emit(); err != nil {
				return nil, err
			}
		case <-task.done:
			if err = emit(); err != nil {
				return nil, err
			}
			return append(json.RawMessage(nil), task.result...), task.err
		}
	}
}
