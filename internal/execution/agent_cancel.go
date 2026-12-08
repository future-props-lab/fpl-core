package execution

import (
	"context"
	"encoding/json"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type AgentCanceler interface {
	CancelAgent(context.Context, catalog.Connection, ModelRecovery, func(taskstore.ModelObservation) error) error
}

func (d *StandardGate) CancelAgent(ctx context.Context, c catalog.Connection, recovery ModelRecovery, observe func(taskstore.ModelObservation) error) error {
	v, ok := d.Active.(AgentCanceler)
	if !ok || c.Kind != "a2a" {
		return standardError("agent_cancel_unavailable", true)
	}
	return v.CancelAgent(ctx, c, recovery, observe)
}

func (d *HTTPDriver) CancelAgent(ctx context.Context, c catalog.Connection, recovery ModelRecovery, observe func(taskstore.ModelObservation) error) error {
	state, err := originalA2A(recovery.Records)
	if err != nil {
		return err
	}
	authority, ok := CurrentModelAuthority(ctx)
	if !ok {
		return standardError("agent_authority_required", true)
	}
	client, _, err := d.a2aClient(ctx, c, state, authority.Check)
	if err != nil {
		return err
	}
	remote, err := client.CancelTask(ctx, &a2a.CancelTaskRequest{ID: state.TaskID})
	if err != nil {
		return standardError("a2a_cancel_unconfirmed", true)
	}
	if err = checkRemote(state, remote); err != nil {
		return err
	}
	state.State = remote.Status.State
	if err = saveA2A(observe, state); err != nil {
		return err
	}
	if remote.Status.State != a2a.TaskStateCanceled {
		return standardError("a2a_cancel_unconfirmed", true)
	}
	return nil
}

// A local stop always precedes remote cancellation. The durable intent permits
// at most one CancelTask; a lost response is reconciled by GetTask, never resent.
// Internal shutdown/revocation calls without a current actor only stop locally.
func (b *Broker) Cancel(ctx context.Context, id string) (taskstore.Task, error) {
	task, err := b.cancelLocal(ctx, id)
	if err != nil || task.Outcome != nil || task.Status != "cancelled" {
		return task, err
	}
	actor := taskstore.Credential(ctx)
	var c catalog.Connection
	driver, ok := b.Driver.(AgentCanceler)
	if actor == "" || !ok || json.Unmarshal(task.Connection, &c) != nil || c.Kind != "a2a" {
		return task, nil
	}
	check := func(ctx context.Context) error {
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
		current, err := b.Store.Task(ctx, id)
		if err != nil {
			return err
		}
		if current.Outcome != nil || current.Status != "cancelled" {
			return fault.New(409, "agent_cancel_stopped", "原任务已有新事实，未发送取消")
		}
		return nil
	}
	if err = check(ctx); err != nil {
		return task, err
	}
	evidence, err := b.Store.ModelEvidence(ctx, id)
	if err != nil {
		return task, nil
	}
	if _, err = originalA2A(evidence.Records()); err != nil {
		return task, nil
	}
	key := "agent-cancel:" + id
	receipt, err := b.Store.Config(ctx, key, json.RawMessage(`{}`))
	if err != nil {
		return task, err
	}
	if receipt.Revision > 0 {
		return task, nil
	}
	if err = b.Store.SaveConfigs(ctx, key, 0, map[string]json.RawMessage{key: json.RawMessage(`{"state":"issued_intent"}`)}); err != nil {
		return task, err
	}
	run, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	run = context.WithValue(run, modelAuthorityKey{}, ModelAuthority{id: id, recovery: true, check: check})
	err = driver.CancelAgent(run, c, ModelRecovery{TaskID: id, Records: evidence.Records()}, func(row taskstore.ModelObservation) error {
		_, err := b.Store.ObserveModel(context.Background(), task, row)
		if err != nil {
			b.retainObservation(task, row)
		}
		return err
	})
	if err == nil {
		issued := task
		issued.Status = "processing"
		b.settle(issued, nil, &OutcomeError{Code: "a2a_cancel_confirmed", Message: "远程智能体已确认取消"})
	} else {
		// The local cancellation already records an unknown remote outcome.
		_ = b.Store.Event(context.Background(), id, "agent_cancel_unconfirmed", json.RawMessage(`{"query_original_task":true}`))
	}
	return b.Store.Task(ctx, id)
}
