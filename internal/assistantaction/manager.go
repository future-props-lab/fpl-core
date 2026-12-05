// Package assistantaction owns background approved effects. The first adapter
// writes conversation files; unavailable effects stay approved and unclaimed.
package assistantaction

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-kit/fault"
)

type Scope struct {
	AccountID, Conversation string
	Authorize               func(context.Context) error
	Claim                   func(context.Context, string, func(string) bool) (assistant.OwnedAction, json.RawMessage, error)
}
type key struct{ account, conversation, id string }
type job struct {
	cancel context.CancelFunc
	done   chan struct{}
	result json.RawMessage
	err    error
}
type Manager struct {
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	closed  bool
	entries map[key]*job
	wg      sync.WaitGroup
	errors  []error
	slots   chan struct{}
}

func New() *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{ctx: ctx, cancel: cancel, entries: map[key]*job{}, slots: make(chan struct{}, 64)}
}

// Execute waits for a background effect. A disconnected HTTP client stops
// waiting; it cannot implicitly cancel or replay a committed operation.
func (m *Manager) Execute(ctx context.Context, scope Scope, id string) (json.RawMessage, error) {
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
	owned, _, err := scope.Claim(preparing, id, assistant.WorkFileAction)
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
	go m.execute(running, k, task, owned)
	m.mu.Unlock()
	return wait(ctx, task)
}
func wait(ctx context.Context, task *job) (json.RawMessage, error) {
	select {
	case <-task.done:
		return append(json.RawMessage(nil), task.result...), task.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (m *Manager) execute(ctx context.Context, k key, task *job, owned assistant.OwnedAction) {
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
	result, err := owned.ExecuteWorkFile(ctx)
	status := "completed"
	if err != nil {
		status = "unknown"
		message := "执行中断或结果待核实；不会自动重试"
		code := "operation_unconfirmed"
		var problem *fault.Error
		if ctx.Err() == nil && errors.As(err, &problem) {
			status = "failed"
			message = problem.Detail
			code = problem.Code
		}
		result, _ = json.Marshal(map[string]string{"code": code, "message": message})
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	task.result, err = owned.Finish(cleanup, status, result)
	if err != nil {
		m.mu.Lock()
		m.errors = append(m.errors, err)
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
	m.mu.Lock()
	defer m.mu.Unlock()
	return errors.Join(m.errors...)
}

func (m *Manager) release() { <-m.slots; m.wg.Done() }
