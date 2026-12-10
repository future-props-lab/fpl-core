package integrationrun

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type ExecutionResult struct {
	Status string              `json:"status"`
	Result json.RawMessage     `json:"result"`
	TaskID string              `json:"task_id"`
	Error  *protocol.TaskError `json:"error,omitempty"`
}

// ExecuteOwned is for a provider's private background approval/action context,
// never an HTTP request context. Browser transport loss uses Start/Wait instead.
// Cancellation controls only a newly admitted private attempt; replaying an ID
// cannot cancel another in-flight invocation or regain ownership after restart.
func (m *Manager) ExecuteOwned(ctx context.Context, authority Authority, request Request) (ExecutionResult, error) {
	if request.Operation != "call" {
		return ExecutionResult{Status: "failed"}, fault.New(422, "invalid_integration_request", "审批执行仅接受明确的集成调用")
	}
	task, handle, err := m.Start(ctx, authority, request)
	if err != nil {
		// An authorization/lookup failure also says nothing about a previous
		// attempt with this request ID. Do not fabricate its failed outcome.
		return ExecutionResult{Status: "unknown"}, err
	}
	if handle == nil {
		return executionResult(task), nil
	}
	completed, err := handle.Wait(ctx)
	if err == nil {
		return executionResult(completed.Task), nil
	}
	if ctx.Err() == nil {
		// A receipt may have reached SQL despite a later private cleanup error.
		durable, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return m.receiptResult(durable, task.ID, completed.Task), err
	}
	if !handle.newlyOwned {
		// This caller owns only its observation, not the original invocation.
		durable, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return m.receiptResult(durable, task.ID, completed.Task), ctx.Err()
	}
	// The parent private action was explicitly cancelled. Record its intent,
	// cancel our own driver, and wait for bounded owned cleanup/settlement.
	durable, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	// Reclaim our driver immediately; recording intent must not keep remote
	// I/O alive while a local SQLite writer is blocked.
	handle.job.cancel()
	_, cancelErr := handle.job.owned.Cancel(durable)
	finished, waitErr := handle.Wait(durable)
	if waitErr == nil {
		// Settlement may win the race against intent recording. Its genuine
		// durable result remains authoritative after owned cleanup has joined.
		return executionResult(finished.Task), nil
	}
	return m.receiptResult(durable, task.ID, finished.Task), errors.Join(cancelErr, waitErr)
}

func (m *Manager) receiptResult(ctx context.Context, id string, observed protocol.Task) ExecutionResult {
	// Wait may return a durable result together with a later journal cleanup
	// error. A failed SQL reread must never erase that confirmed acknowledgement.
	if observed.ID == id && observed.Outcome != nil {
		result := executionResult(observed)
		if result.Status != "unknown" {
			return result
		}
	}
	if actual, err := m.deps.Tasks.Task(ctx, id); err == nil {
		return executionResult(actual.Public())
	}
	if observed.ID == id {
		return executionResult(observed)
	}
	return ExecutionResult{Status: "unknown", TaskID: id}
}

func executionResult(task protocol.Task) ExecutionResult {
	out := ExecutionResult{Status: "unknown", TaskID: task.ID, Result: append(json.RawMessage(nil), task.Result...)}
	if task.Outcome != nil && (task.Outcome.Status == "completed" || task.Outcome.Status == "failed") {
		out.Status = task.Outcome.Status
		out.Result = append(json.RawMessage(nil), task.Outcome.Result...)
		if task.Outcome.Error != nil {
			copied := *task.Outcome.Error
			out.Error = &copied
		}
	}
	return out
}
