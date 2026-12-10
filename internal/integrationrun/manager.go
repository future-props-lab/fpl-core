package integrationrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// Admit must share the owning account's admission gate with its stop barrier.
// It is invoked only after preparation, outside network/credential work.
type Admit func(context.Context, taskstore.Request, taskstore.IntegrationBinding) (taskstore.Task, *taskstore.OwnedIntegration, error)

type Dependencies struct {
	Tasks      *taskstore.Store
	Repository Repository
	Preparer   Preparer
	Admit      Admit
}

type Manager struct {
	deps    Dependencies
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	closed  bool
	entries map[string]*job
	wg      sync.WaitGroup
	slots   chan struct{}
	errors  map[string]error
}

type job struct {
	owned      *taskstore.OwnedIntegration
	cancel     context.CancelFunc
	done       chan struct{}
	operation  Request
	result     Result
	err        error
	durableErr error
}

type Result struct {
	Task       protocol.Task
	Validation json.RawMessage
}

// Handle only waits for the already admitted attempt. It cannot issue work.
type Handle struct {
	job *job
	// Only the Start call that newly admitted this job receives control.
	// Looking up a duplicate request returns a read-only wait handle.
	newlyOwned bool
}

func (h *Handle) Wait(ctx context.Context) (Result, error) {
	if h == nil || h.job == nil {
		return Result{}, fault.New(409, "integration_not_owned", "本次请求没有新的集成执行句柄")
	}
	select {
	case <-ctx.Done():
		return Result{}, ctx.Err()
	case <-h.job.done:
		// Do not share mutable maps, raw bytes or outcomes between waiters.
		raw, err := json.Marshal(h.job.result)
		if err != nil {
			return Result{}, err
		}
		var out Result
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err = decoder.Decode(&out); err != nil {
			return Result{}, err
		}
		return out, h.job.err
	}
}

func New(deps Dependencies) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{deps: deps, ctx: ctx, cancel: cancel, entries: map[string]*job{}, errors: map[string]error{}, slots: make(chan struct{}, 32)}
}

func (m *Manager) reserve() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx.Err() != nil {
		return fault.New(409, "core_stopping", "集成执行器正在退出")
	}
	select {
	case m.slots <- struct{}{}:
		m.wg.Add(1)
		return nil
	default:
		return fault.New(503, "integration_executor_busy", "集成执行器繁忙，请稍后重试")
	}
}

func (m *Manager) release() { <-m.slots; m.wg.Done() }

// Close belongs to the Core account lifecycle, never an application window or
// HTTP request. It joins this manager's own drivers before storage may close.
func (m *Manager) Close() error {
	// Admission can be waiting in a local gate/SQL call while holding mu.
	// Cancel preparation first so it can retire before Close joins the gate.
	m.cancel()
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.wg.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	var pending []error
	for _, err := range m.errors {
		pending = append(pending, err)
	}
	return errors.Join(pending...)
}

// Cancel requires a current original browser and a live entry in this account
// manager. A persisted marker or imported task cannot become cancellation power.
func (m *Manager) Cancel(ctx context.Context, authority Authority, id string) (protocol.Task, error) {
	if authority.Authorize == nil {
		return protocol.Task{}, fault.New(403, "browser_session_required", "集成取消需要原浏览器会话")
	}
	if err := authority.Authorize(ctx); err != nil {
		return protocol.Task{}, err
	}
	m.mu.Lock()
	entry := m.entries[id]
	m.mu.Unlock()
	if entry == nil {
		return protocol.Task{}, fault.New(409, "integration_not_owned", "没有本次运行的集成执行器；原回执保留，不会接管")
	}
	task, err := entry.owned.Cancel(ctx)
	entry.cancel()
	if err != nil {
		return protocol.Task{}, err
	}
	if err = authority.Authorize(ctx); err != nil {
		return protocol.Task{}, err
	}
	return task.Public(), nil
}

func (m *Manager) retire(entry *job) {
	entry.cancel()
	m.mu.Lock()
	delete(m.entries, entry.owned.ID())
	if entry.durableErr != nil && len(m.errors) < 32 {
		// Retain only settlement/observation failures; ordinary remote failures
		// are represented by their actual task outcome, not lifecycle errors.
		m.errors[entry.owned.ID()] = entry.durableErr
	}
	close(entry.done)
	m.mu.Unlock()
	m.release()
}
