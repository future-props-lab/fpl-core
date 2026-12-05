package taskstore

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

const modelUnissuedCancellation = "go_model_unissued_cancellation_v1"
const modelIssuedOnce = "go_model_issued_once_v1"

func modelEverIssued(task Task) bool { return len(task.extra[modelIssuedOnce]) != 0 }
func modelHasResult(task Task) bool {
	return len(task.Result) > 0 && !bytes.Equal(bytes.TrimSpace(task.Result), []byte("null"))
}

func modelHasExecutionEvidence(task Task) bool {
	return modelEverIssued(task) || task.ProviderTaskID != "" || task.ResultURL != "" || task.Outcome != nil || task.Text != "" || modelHasResult(task) || task.Progress != 0 || task.Error != nil
}

func markModelIssued(task *Task, prior Task) error {
	if ExecutionOwner(*task) != ModelOwner {
		return nil
	}
	if modelHasExecutionEvidence(prior) {
		return fault.New(409, "model_already_issued", "原模型任务曾领取，不会再次提交")
	}
	binding, err := outcomeBinding(*task)
	if err != nil {
		return err
	}
	if task.extra == nil {
		task.extra = map[string]json.RawMessage{}
	}
	task.extra[modelIssuedOnce], err = json.Marshal(struct {
		Version int    `json:"version"`
		Binding string `json:"binding"`
	}{1, binding})
	return err
}

func markModelUnissued(task *Task) error {
	if task.Status != "queued" || ExecutionOwner(*task) != ModelOwner || modelHasExecutionEvidence(*task) {
		return nil
	}
	binding, err := outcomeBinding(*task)
	if err != nil {
		return err
	}
	if task.extra == nil {
		task.extra = map[string]json.RawMessage{}
	}
	task.extra[modelUnissuedCancellation], err = json.Marshal(struct {
		Version int    `json:"version"`
		Binding string `json:"binding"`
	}{1, binding})
	return err
}
func modelCancelledBeforeIssue(task Task) bool {
	if task.Status != "cancelled" || ExecutionOwner(task) != ModelOwner || modelEverIssued(task) || task.ProviderTaskID != "" || task.ResultURL != "" || task.Outcome != nil || task.Text != "" || modelHasResult(task) || task.Progress != 0 || task.Error != nil && task.Error.Code != "cancelled" {
		return false
	}
	var proof struct {
		Version int    `json:"version"`
		Binding string `json:"binding"`
	}
	if json.Unmarshal(task.extra[modelUnissuedCancellation], &proof) != nil || proof.Version != 1 {
		return false
	}
	binding, err := outcomeBinding(task)
	return err == nil && binding == proof.Binding
}

// CancelModelTask records a no-I/O proof only in the same CAS that cancels a
// still queued native model. Cancellation of issued work proves no outcome.
func (s *Store) CancelModelTask(ctx context.Context, id, expected string) (Task, error) {
	return s.Transition(ctx, id, expected, func(task *Task) error {
		if task.Request.Kind == "integration" || task.ExecutionProtocol == 2 && ExecutionOwner(*task) != ModelOwner {
			return fault.New(409, "task_owner_mismatch", "任务不属于模型执行器")
		}
		if err := markModelUnissued(task); err != nil {
			return err
		}
		task.Status = "cancelled"
		if expected != "queued" {
			task.Error = &TaskError{Code: "remote_result_unconfirmed", Message: "本地执行已停止，请核对供应商结果；不会自动重新提交"}
		}
		return nil
	})
}
