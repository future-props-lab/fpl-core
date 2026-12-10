// Package execution owns Go task admission, bounded execution, and durable settlement.
package execution

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type Emit func(string) error
type Driver interface {
	Validate(protocol.Execution, catalog.Connection) error
	Execute(context.Context, protocol.Execution, catalog.Connection, Emit) (json.RawMessage, error)
}
type ContextValidator interface {
	ValidateContext(context.Context, protocol.Execution, catalog.Connection) error
}

// ObservedDriver persists server-derived evidence before the next external I/O.
// Observations cannot authorize another submission or replace a final receipt.
type ObservedDriver interface {
	Driver
	ExecuteObserved(context.Context, protocol.Execution, catalog.Connection, Emit, func(taskstore.ModelObservation) error) (json.RawMessage, error)
}

// OutcomeError distinguishes a confirmed rejection from an unconfirmed outcome.
type OutcomeError struct {
	Code, Message string
	Uncertain     bool
}

func (e *OutcomeError) Error() string { return e.Code }

type Broker struct {
	Store               *taskstore.Store
	Catalog             catalog.Catalog
	Driver              Driver
	Authorize           func(context.Context, string) error
	AuthorizeCredential func(context.Context, string) error
	mu                  sync.Mutex
	active              map[string]context.CancelFunc
	closing             bool
	quiescing           bool
	wg                  sync.WaitGroup
	gate                chan struct{}
	pending             map[string]pendingOutcome
	settleStop          chan struct{}
	settleWG            sync.WaitGroup
}

func New(store *taskstore.Store, c catalog.Catalog, driver Driver) *Broker {
	b := &Broker{Store: store, Catalog: c, Driver: driver, active: map[string]context.CancelFunc{}, gate: make(chan struct{}, 4), pending: map[string]pendingOutcome{}, settleStop: make(chan struct{})}
	b.settleWG.Add(1)
	go b.deliverOutcomes()
	return b
}
func (b *Broker) Submit(ctx context.Context, r protocol.Execution) (taskstore.Task, error) {
	if err := r.Normalize(); err != nil {
		return taskstore.Task{}, err
	}
	if r.Kind == "integration" {
		return taskstore.Task{}, fault.New(403, "forbidden", "请通过集成调用接口提交")
	}
	if err := b.authorizeCredential(ctx, taskstore.Credential(ctx)); err != nil {
		return taskstore.Task{}, err
	}
	// Compare the original request fingerprint before resolving defaults again.
	prior, exists, err := b.Store.Replay(ctx, r)
	if err != nil || exists {
		if err == nil && exists && prior.Status == "queued" && taskstore.ExecutionOwner(prior) != taskstore.ModelOwner {
			return prior, fault.New(409, "task_owner_mismatch", "原任务归属需要核对，没有作为模型任务重发")
		}
		if err == nil && exists {
			b.mu.Lock()
			b.scheduleLocked(prior)
			b.mu.Unlock()
		}
		return prior, err
	}
	original := r
	connection, err := b.Catalog.Resolve(ctx, &r)
	if err != nil {
		return taskstore.Task{}, err
	}
	raw, err := json.Marshal(connection)
	if err != nil {
		return taskstore.Task{}, err
	}
	if taskstore.ExecutionOwner(taskstore.Task{Request: r, Connection: raw, ExecutionProtocol: 2}) != taskstore.ModelOwner {
		return taskstore.Task{}, fault.New(409, "task_owner_mismatch", "此连接不属于模型执行器")
	}
	if validator, ok := b.Driver.(ContextValidator); ok {
		err = validator.ValidateContext(ctx, r, connection)
	} else {
		err = b.Driver.Validate(r, connection)
	}
	if err != nil {
		return taskstore.Task{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closing || b.quiescing {
		return taskstore.Task{}, fault.New(409, "worker_stopped", "执行服务正在停止")
	}
	if b.Authorize != nil {
		if err := b.Authorize(ctx, r.ApplicationID); err != nil {
			return taskstore.Task{}, err
		}
	}
	t, created, err := b.Store.AdmitResolved(ctx, original, r, raw)
	if err != nil {
		return t, err
	}
	if taskstore.ExecutionOwner(t) != taskstore.ModelOwner {
		return t, fault.New(409, "task_owner_mismatch", "任务由其他执行器持有，没有派发模型请求")
	}
	if !created {
		return t, nil
	}
	b.scheduleLocked(t)
	return t, nil
}
func (b *Broker) run(ctx context.Context, id string) {
	defer b.wg.Done()
	defer func() {
		b.mu.Lock()
		cancel := b.active[id]
		delete(b.active, id)
		b.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}()
	select {
	case b.gate <- struct{}{}:
		defer func() { <-b.gate }()
	case <-ctx.Done():
		return
	}
	if ctx.Err() != nil {
		return
	}
	pending, err := b.Store.Task(ctx, id)
	if err != nil {
		return
	}
	if taskstore.ExecutionOwner(pending) != taskstore.ModelOwner {
		return
	}
	if retiredTask(pending) {
		return
	}
	if err := b.authorizeCredential(ctx, pending.CredentialID); err != nil {
		_, _ = b.Cancel(context.Background(), id)
		return
	}
	if b.Authorize != nil {
		if err := b.Authorize(ctx, pending.Request.ApplicationID); err != nil {
			_, _ = b.Cancel(context.Background(), id)
			return
		}
	}

	t, err := b.Store.Transition(context.Background(), id, "queued", func(t *taskstore.Task) error {
		if taskstore.ExecutionOwner(*t) != taskstore.ModelOwner {
			return fault.New(409, "task_owner_mismatch", "任务不属于模型执行器")
		}
		t.Status = "running"
		return nil
	})
	if err != nil {
		return
	}
	var connection catalog.Connection
	if err := json.Unmarshal(t.Connection, &connection); err != nil {
		b.settle(t, nil, &OutcomeError{Code: "invalid_snapshot", Message: "任务连接快照不可用"})
		return
	}
	ctx = b.modelContext(ctx, t)
	emit := func(delta string) error { return b.Store.AppendText(ctx, id, delta) }
	var result json.RawMessage
	if driver, ok := b.Driver.(ObservedDriver); ok {
		result, err = driver.ExecuteObserved(ctx, t.Request, connection, emit, func(observation taskstore.ModelObservation) error {
			_, err := b.Store.ObserveModel(context.Background(), t, observation)
			if err != nil {
				b.retainObservation(t, observation)
			}
			return err
		})
	} else {
		result, err = b.Driver.Execute(ctx, t.Request, connection, emit)
	}
	b.settle(t, result, err)
}

func (b *Broker) authorizeCredential(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	if b.AuthorizeCredential == nil {
		return fault.New(403, "credential_unavailable", "任务原授权凭据不可用")
	}
	return b.AuthorizeCredential(ctx, id)
}

type pendingOutcome struct {
	Task         taskstore.Task
	Outcome      protocol.TaskOutcome
	Observations []taskstore.ModelObservation
	Version      uint64
}

func (b *Broker) retainObservation(task taskstore.Task, observation taskstore.ModelObservation) {
	// Do not retain aliases of buffers still owned by a driver.
	raw, err := json.Marshal(observation)
	if err != nil {
		return
	}
	var retained taskstore.ModelObservation
	if json.Unmarshal(raw, &retained) != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	row := b.pending[task.ID]
	row.Task = task
	row.Observations = append(row.Observations, retained)
	row.Version++
	b.pending[task.ID] = row
}

func (b *Broker) settle(task taskstore.Task, result json.RawMessage, executionErr error) {
	result = append(json.RawMessage(nil), result...)
	var waiting *AgentWaiting
	if errors.As(executionErr, &waiting) {
		observation := taskstore.ModelObservation{Private: json.RawMessage(`{"agent_wait":true}`), Partial: result, Waiting: waiting.State}
		if _, err := b.Store.ObserveModel(context.Background(), task, observation); err != nil {
			b.retainObservation(task, observation)
		}
		return
	}
	if executionErr == nil && !json.Valid(result) {
		executionErr = &OutcomeError{Code: "invalid_result", Message: "执行结果未确认", Uncertain: true}
	}
	outcome := protocol.TaskOutcome{Status: "completed", Result: result}
	if executionErr != nil {
		problem := &OutcomeError{Code: "execution_interrupted", Message: "执行结果未确认，请核对原任务；不会自动重提", Uncertain: true}
		var known *OutcomeError
		if errors.As(executionErr, &known) {
			problem = known
		}
		outcome.Status = "failed"
		if problem.Uncertain {
			observation := taskstore.ModelObservation{Partial: result, Problem: &protocol.TaskError{Code: problem.Code, Message: problem.Message}, Interrupted: true}
			if !json.Valid(observation.Partial) {
				observation.Partial = nil
			}
			if _, err := b.Store.ObserveModel(context.Background(), task, observation); err != nil {
				b.retainObservation(task, observation)
			}
			return
		}
		outcome.Error = &protocol.TaskError{Code: problem.Code, Message: problem.Message}
		if !json.Valid(outcome.Result) {
			outcome.Result = nil
		}
	}
	if _, err := b.Store.Settle(context.Background(), task, outcome); err != nil {
		b.mu.Lock()
		row := b.pending[task.ID]
		row.Task = task
		row.Outcome = outcome
		row.Version++
		b.pending[task.ID] = row
		b.mu.Unlock()
	}
}

func (b *Broker) cancelLocal(ctx context.Context, id string) (taskstore.Task, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, err := b.Store.Task(ctx, id)
	if err != nil {
		return t, err
	}
	if taskstore.Terminal(t.Status) {
		if cancel := b.active[id]; cancel != nil {
			cancel()
		}
		return t, nil
	}
	if t.Request.Kind == "integration" || t.ExecutionProtocol == 2 && taskstore.ExecutionOwner(t) != taskstore.ModelOwner {
		return t, fault.New(409, "task_owner_mismatch", "此任务须由原集成或归属执行器取消，没有更改记录")
	}
	prior := t.Status
	t, err = b.Store.CancelModelTask(ctx, id, prior)
	if err == nil {
		if cancel := b.active[id]; cancel != nil {
			cancel()
		}
	}
	return t, err
}
func (b *Broker) Close() error {
	b.mu.Lock()
	if !b.closing {
		close(b.settleStop)
	}
	b.closing = true
	for _, cancel := range b.active {
		cancel()
	}
	b.mu.Unlock()
	b.wg.Wait()
	b.settleWG.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return errors.Join(b.retryOutcomes(ctx), b.Store.FlushOutcomes(ctx))
}

func (b *Broker) deliverOutcomes() {
	defer b.settleWG.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-b.settleStop:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = b.retryOutcomes(ctx)
			cancel()
		}
	}
}
func (b *Broker) retryOutcomes(ctx context.Context) error {
	b.mu.Lock()
	rows := make(map[string]pendingOutcome, len(b.pending))
	for id, row := range b.pending {
		rows[id] = row
	}
	b.mu.Unlock()
	var result error
	for id, row := range rows {
		var observationErr error
		for _, observation := range row.Observations {
			_, err := b.Store.ObserveModel(ctx, row.Task, observation)
			observationErr = errors.Join(observationErr, err)
		}
		var outcomeErr error
		if row.Outcome.Status != "" {
			_, outcomeErr = b.Store.Settle(ctx, row.Task, row.Outcome)
		}
		err := errors.Join(observationErr, outcomeErr)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		b.mu.Lock()
		if current, ok := b.pending[id]; ok && current.Version == row.Version {
			delete(b.pending, id)
		}
		b.mu.Unlock()
	}
	return result
}

func (b *Broker) PendingOutcomes() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.pending)
}
