package execution

import (
	"context"
	"encoding/json"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

type AgentContinuer interface {
	ContinueAgent(context.Context, protocol.Execution, catalog.Connection, ModelRecovery, protocol.AgentInput, Emit, func(taskstore.ModelObservation) error) (json.RawMessage, error)
}
type AgentInputValidator interface {
	ValidateAgentInput(context.Context, string, protocol.AgentInput) error
}

func (d *HTTPDriver) ValidateAgentInput(ctx context.Context, app string, input protocol.AgentInput) error {
	_, err := d.a2aParts(ctx, protocol.Execution{ApplicationID: app, Messages: []protocol.Message{{Role: "user", Content: input.Text, Parts: input.Parts}}})
	return err
}
func (d *StandardGate) ValidateAgentInput(ctx context.Context, app string, input protocol.AgentInput) error {
	if validator, ok := d.Active.(AgentInputValidator); ok {
		return validator.ValidateAgentInput(ctx, app, input)
	}
	return standardError("agent_continuation_unavailable", false)
}

func (d *HTTPDriver) ContinueAgent(ctx context.Context, r protocol.Execution, c catalog.Connection, recovery ModelRecovery, input protocol.AgentInput, emit Emit, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	state, e := originalA2A(recovery.Records)
	if e != nil {
		return nil, e
	}
	return d.executeA2A(ctx, r, c, emit, state, &input, observe)
}
func (d *StandardGate) ContinueAgent(ctx context.Context, r protocol.Execution, c catalog.Connection, recovery ModelRecovery, input protocol.AgentInput, emit Emit, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	v, ok := d.Active.(AgentContinuer)
	if !ok || c.Kind != "a2a" {
		return nil, standardError("agent_continuation_unavailable", false)
	}
	return v.ContinueAgent(ctx, r, c, recovery, input, emit, observe)
}

// ContinueAgent is an explicitly authorized, separately receipted operation.
// Repeated request IDs only read the first receipt; even an unknown send is
// never retried. The original task input, fingerprint and endpoint stay frozen.
func (b *Broker) ContinueAgent(ctx context.Context, id string, input protocol.AgentInput) (taskstore.Task, error) {
	driver, ok := b.Driver.(AgentContinuer)
	if !ok {
		return taskstore.Task{}, fault.New(409, "agent_continuation_unavailable", "此执行器没有远程智能体续发端口")
	}
	validation := protocol.Execution{RequestID: input.RequestID, ApplicationID: "core", Messages: []protocol.Message{{Role: "user", Content: input.Text, Parts: input.Parts}}}
	if e := validation.Normalize(); e != nil {
		return taskstore.Task{}, e
	}
	if input.Text == "" && len(input.Parts) == 0 {
		return taskstore.Task{}, fault.New(422, "validation", "请提供补充输入")
	}
	actor := taskstore.Credential(ctx)
	if actor == "" {
		return taskstore.Task{}, fault.New(403, "agent_authority_required", "智能体续发需要当前账号授权")
	}
	if e := b.authorizeCredential(ctx, actor); e != nil {
		return taskstore.Task{}, e
	}
	task, e := b.Store.Task(ctx, id)
	if e != nil {
		return task, e
	}
	var c catalog.Connection
	if json.Unmarshal(task.Connection, &c) != nil || c.Kind != "a2a" || task.Request.Kind != "agent" || taskstore.ExecutionOwner(task) != taskstore.ModelOwner {
		return task, fault.New(409, "task_owner_mismatch", "原任务不属于此远程智能体端口")
	}
	if b.Authorize != nil {
		if e = b.Authorize(ctx, task.Request.ApplicationID); e != nil {
			return task, e
		}
	}
	raw, _ := json.Marshal(input)
	digest := hashBytes(raw)
	key := "agent-input:" + id + ":" + input.RequestID
	receipt, e := b.Store.Config(ctx, key, json.RawMessage(`{}`))
	if e != nil {
		return task, e
	}
	if receipt.Revision > 0 {
		var prior struct {
			SHA string `json:"sha256"`
		}
		if json.Unmarshal(receipt.Value, &prior) != nil || prior.SHA != digest {
			return task, fault.New(409, "request_conflict", "此续发标识已用于另一份输入")
		}
		return task, nil
	}
	if task.Status != "waiting_input" && task.Status != "waiting_auth" {
		return task, fault.New(409, "agent_not_waiting", "原智能体任务尚未等待输入；请先核对原任务")
	}
	evidence, e := b.Store.ModelEvidence(ctx, id)
	if e != nil {
		return task, e
	}
	if _, e = originalA2A(evidence.Records()); e != nil {
		return task, e
	}
	if validator, ok := b.Driver.(AgentInputValidator); ok {
		if e = validator.ValidateAgentInput(ctx, task.Request.ApplicationID, input); e != nil {
			return task, e
		}
	}
	input.MessageID = uuid.NewSHA1(uuid.NameSpaceURL, []byte("fpl-core/a2a-message/v1/"+id+"/"+input.RequestID)).String()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closing || b.quiescing || b.active[id] != nil {
		return task, fault.New(409, "agent_operation_active", "此任务正在执行或服务正在停止")
	}
	claim, _ := json.Marshal(map[string]any{"sha256": digest, "message_id": input.MessageID, "state": "issued_intent"})
	if e = b.Store.SaveConfigs(ctx, key, 0, map[string]json.RawMessage{key: claim}); e != nil {
		return task, e
	}
	if _, e = b.Store.ObserveModel(ctx, task, taskstore.ModelObservation{Private: json.RawMessage(`{"a2a_continue_claim":true}`), Waiting: "processing"}); e != nil {
		return task, e
	}
	task, e = b.Store.Task(ctx, id)
	if e != nil {
		return task, e
	}
	job, cancel := context.WithTimeout(context.Background(), time.Hour)
	b.active[id] = cancel
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		defer func() { b.mu.Lock(); delete(b.active, id); b.mu.Unlock(); cancel() }()
		authority := ModelAuthority{id: id, check: func(ctx context.Context) error {
			if e := ctx.Err(); e != nil {
				return e
			}
			if e := b.authorizeCredential(ctx, actor); e != nil {
				return e
			}
			if b.Authorize != nil {
				if e := b.Authorize(ctx, task.Request.ApplicationID); e != nil {
					return e
				}
			}
			current, e := b.Store.Task(ctx, id)
			if e != nil {
				return e
			}
			if current.Status != "processing" || current.Outcome != nil {
				return fault.New(409, "agent_attempt_stopped", "续发操作已经停止")
			}
			return nil
		}}
		run := context.WithValue(job, modelAuthorityKey{}, authority)
		result, e := driver.ContinueAgent(run, task.Request, c, ModelRecovery{TaskID: id, Records: evidence.Records()}, input, func(text string) error { return b.Store.AppendText(run, id, text) }, func(row taskstore.ModelObservation) error {
			_, err := b.Store.ObserveModel(context.Background(), task, row)
			if err != nil {
				b.retainObservation(task, row)
			}
			return err
		})
		b.settle(task, result, e)
	}()
	return task, nil
}
