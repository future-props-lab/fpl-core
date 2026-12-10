package execution

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// ModelRecovery carries only the original account's saved evidence. The driver
// must query/materialize that original attempt, never upload or submit again.
type ModelRecovery struct {
	TaskID, ProviderTaskID, ResultURL string
	Records                           []taskstore.ModelObservation
}

func (ModelRecovery) Format(s fmt.State, _ rune) { fmt.Fprint(s, "<private model recovery>") }
func (ModelRecovery) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("model recovery cannot be serialized")
}

type ObservedRecoverer interface {
	RecoverObserved(context.Context, protocol.Execution, catalog.Connection, ModelRecovery, func(taskstore.ModelObservation) error) (json.RawMessage, error)
}

// Reconcile starts a bounded, explicit query of an original issued attempt.
// Browser disconnect only ends its request; the owned query retains received
// facts in the same journal. A fresh current account credential is required;
// this does not replace the original task's identity or submission credential.
func (b *Broker) Reconcile(ctx context.Context, id string) (taskstore.Task, error) {
	driver, ok := b.Driver.(ObservedRecoverer)
	if !ok {
		return taskstore.Task{}, fault.New(409, "model_reconciliation_unavailable", "此执行器没有原任务核对端口")
	}
	actor := taskstore.Credential(ctx)
	if actor == "" {
		return taskstore.Task{}, fault.New(403, "model_authority_required", "核对原任务需要当前账号授权")
	}
	if err := b.authorizeCredential(ctx, actor); err != nil {
		return taskstore.Task{}, err
	}
	task, err := b.Store.Task(ctx, id)
	if err != nil {
		return task, err
	}
	if task.ExecutionProtocol != 2 || taskstore.ExecutionOwner(task) != taskstore.ModelOwner {
		return task, fault.New(409, "task_owner_mismatch", "原任务不属于模型核对端口")
	}
	if b.Authorize != nil {
		if err := b.Authorize(ctx, task.Request.ApplicationID); err != nil {
			return task, err
		}
	}
	if task.Outcome != nil {
		if task.Outcome.Status == "completed" || task.Outcome.Status == "failed" {
			return task, nil
		}
		return task, fault.New(409, "model_outcome_review_required", "旧未知回执须先显式核验转换；没有重发")
	}
	if task.Status != "interrupted" && task.Status != "cancelled" && task.Status != "recoverable" && task.Status != "failed" && task.Status != "waiting_input" && task.Status != "waiting_auth" {
		return task, fault.New(409, "model_attempt_active", "原任务尚未进入核对状态")
	}
	evidence, err := b.Store.ModelEvidence(ctx, id)
	if err != nil && !os.IsNotExist(err) {
		return task, err
	}
	var connection catalog.Connection
	if err = json.Unmarshal(task.Connection, &connection); err != nil {
		return task, fault.New(409, "invalid_snapshot", "原连接快照不可用")
	}
	recovery := ModelRecovery{TaskID: task.ID, ProviderTaskID: task.ProviderTaskID, ResultURL: task.ResultURL, Records: evidence.Records()}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closing || b.quiescing {
		return task, fault.New(409, "worker_stopped", "执行服务正在停止")
	}
	if b.active[id] != nil {
		return task, nil
	}
	if _, pending := b.pending[id]; pending {
		return task, fault.New(503, "model_evidence_pending", "原任务还有本地回执待交付，未继续外部核对")
	}
	if err = b.Store.Event(ctx, id, "task_reconciliation_started", json.RawMessage(`{"original_attempt":true}`)); err != nil {
		return task, err
	}
	run, cancel := context.WithTimeout(context.Background(), time.Hour)
	b.active[id] = cancel
	b.wg.Add(1)
	go b.reconcile(run, task, actor, connection, recovery, driver)
	return task, nil
}

func (b *Broker) reconcile(ctx context.Context, task taskstore.Task, actor string, connection catalog.Connection, recovery ModelRecovery, driver ObservedRecoverer) {
	defer b.wg.Done()
	defer func() {
		b.mu.Lock()
		cancel := b.active[task.ID]
		delete(b.active, task.ID)
		b.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}()
	authority := ModelAuthority{id: task.ID, recovery: true, check: func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := b.authorizeCredential(ctx, actor); err != nil {
			return err
		}
		if b.Authorize != nil {
			if err := b.Authorize(ctx, task.Request.ApplicationID); err != nil {
				return err
			}
		}
		current, err := b.Store.Task(ctx, task.ID)
		if err != nil {
			return err
		}
		if current.Outcome != nil || !taskstore.Terminal(current.Status) && current.Status != "recoverable" && current.Status != "waiting_input" && current.Status != "waiting_auth" {
			return fault.New(409, "model_reconciliation_changed", "原任务已变化，未继续核对")
		}
		return nil
	}}
	ctx = context.WithValue(ctx, modelAuthorityKey{}, authority)
	if err := authority.Check(ctx); err != nil {
		return
	}
	issued := task
	issued.Status = "processing"
	result, err := driver.RecoverObserved(ctx, task.Request, connection, recovery, func(observation taskstore.ModelObservation) error {
		_, err := b.Store.ObserveModel(context.Background(), issued, observation)
		if err != nil {
			b.retainObservation(issued, observation)
		}
		return err
	})
	b.settle(issued, result, err)
}
