package assistantturn

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type runKey struct{ account, conversation, run string }
type liveRun struct {
	owned         assistant.OwnedRun
	cancel        context.CancelFunc
	userCancelled atomic.Bool
	done          chan struct{}
}

type Manager struct {
	ctx     context.Context
	cancel  context.CancelFunc
	resolve Resolve
	prepare Prepare
	mu      sync.Mutex
	closed  bool
	entries map[runKey]*liveRun
	errors  []error
	wg      sync.WaitGroup
	slots   chan struct{}
}

func New(resolve Resolve, prepare Prepare) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{ctx: ctx, cancel: cancel, resolve: resolve, prepare: prepare, entries: map[runKey]*liveRun{}, slots: make(chan struct{}, 32)}
}

func (m *Manager) release() { <-m.slots; m.wg.Done() }

// Start performs slow preparation outside all business/manager write locks.
// After admission, only the manager context owns the turn: closing a browser or
// detaching a plugin does not cancel an already submitted native task.
func (m *Manager) Start(ctx context.Context, scope Scope, raw json.RawMessage) (protocol.AssistantRunDetail, error) {
	if scope.AccountID == "" || scope.Conversation == "" || scope.Authorize == nil || scope.Admit == nil || m.resolve == nil || m.prepare == nil {
		return protocol.AssistantRunDetail{}, fault.New(503, "assistant_executor_unavailable", "助手执行端口未连接")
	}
	input, err := assistant.ParseRunInput(raw)
	if err != nil {
		return protocol.AssistantRunDetail{}, err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return protocol.AssistantRunDetail{}, fault.New(409, "core_stopping", "助手执行器正在退出")
	}
	select {
	case m.slots <- struct{}{}:
	default:
		m.mu.Unlock()
		return protocol.AssistantRunDetail{}, fault.New(503, "assistant_executor_busy", "助手执行器繁忙，请保留输入稍后重试")
	}
	m.wg.Add(1)
	m.mu.Unlock()
	transferred := false
	defer func() {
		if !transferred {
			m.release()
		}
	}()
	preparing, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.ctx, cancel)
	defer func() { stop(); cancel() }()
	if err = scope.Authorize(preparing); err != nil {
		return protocol.AssistantRunDetail{}, err
	}
	if err = scope.Records.ValidateRunReferences(preparing, scope.Conversation, input.References); err != nil {
		return protocol.AssistantRunDetail{}, err
	}
	choice := codeagents.DialogueSelection{AgentID: input.AgentID, Model: input.AgentModel, ReasoningEffort: input.ReasoningEffort, ModelVariant: input.ModelVariant, HarnessEffort: input.HarnessEffort, ServiceTier: input.ServiceTier}
	connection, err := m.resolve(preparing, choice, scope.Authorize)
	if err != nil {
		return protocol.AssistantRunDetail{}, err
	}
	if connection == nil {
		return protocol.AssistantRunDetail{}, fault.New(503, "agent_unavailable", "Agent 连接未就绪")
	}
	if err = connection.Recheck(preparing, scope.Authorize); err != nil {
		return protocol.AssistantRunDetail{}, err
	}
	// Close and admission serialize only this local transaction. The account
	// manager additionally shares its gate with Core's stop barrier.
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return protocol.AssistantRunDetail{}, fault.New(409, "core_stopping", "助手执行器正在退出")
	}
	owned, detail, err := scope.Admit(preparing, raw, connection.Signature())
	if err != nil {
		m.mu.Unlock()
		return protocol.AssistantRunDetail{}, err
	}
	var run struct {
		ID           string `json:"id"`
		Conversation string `json:"conversation_id"`
	}
	if err = json.Unmarshal(detail.Run, &run); err != nil || run.ID == "" || run.Conversation != scope.Conversation {
		m.mu.Unlock()
		m.settleInvalid(owned)
		return protocol.AssistantRunDetail{}, fault.New(503, "run_snapshot_invalid", "运行准入回执不符合契约")
	}
	key := runKey{scope.AccountID, scope.Conversation, run.ID}
	// Keep the worker's snapshot detached from the returned DTO. A consumer
	// retaining or changing its response cannot change an admitted prompt.
	frozen := detail
	frozen.Run = append(json.RawMessage(nil), detail.Run...)
	frozen.Events = cloneRows(detail.Events)
	frozen.Instructions = cloneRows(detail.Instructions)
	jobCtx, jobCancel := context.WithCancel(m.ctx)
	job := &liveRun{owned: owned, cancel: jobCancel, done: make(chan struct{})}
	m.entries[key] = job
	transferred = true
	go m.execute(jobCtx, key, job, scope, input, frozen, connection)
	m.mu.Unlock()
	return detail, nil
}

func cloneRows(rows []json.RawMessage) []json.RawMessage {
	out := make([]json.RawMessage, len(rows))
	for i, row := range rows {
		out[i] = append(json.RawMessage(nil), row...)
	}
	return out
}

func (m *Manager) remember(err error) {
	if err != nil {
		m.mu.Lock()
		m.errors = append(m.errors, err)
		m.mu.Unlock()
	}
}

// Close cancels and reaps live native children before callers close databases.
// It never restarts imported work or releases a slot merely on a Stop request.
func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	return errors.Join(m.errors...)
}
