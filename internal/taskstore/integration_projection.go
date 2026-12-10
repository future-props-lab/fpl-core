package taskstore

import (
	"context"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// checkIntegrationEvidence verifies a report returned by this open account
// store. Evidence can repair local projections, never obtain an execution
// handle or cause an external call. No public endpoint accepts report bytes.
func (s *Store) checkIntegrationEvidence(ctx context.Context, evidence IntegrationReport) (IntegrationReport, error) {
	if evidence.store != s || evidence.binding == "" || evidence.Phase != "observed" {
		return IntegrationReport{}, fault.New(409, "integration_report_required", "需要本账号保存的实际观察")
	}
	current, err := s.IntegrationReport(ctx, evidence.Task.ID)
	if err != nil {
		return current, err
	}
	left, err1 := fingerprint(evidence.Value)
	right, err2 := fingerprint(current.Value)
	if err1 != nil || err2 != nil || current.binding != evidence.binding || current.Phase != "observed" || left != right {
		return current, fault.New(409, "integration_report_conflict", "实际观察已变化，未投影或执行")
	}
	return current, nil
}

// ProjectIntegrationPartial restores a safe server-derived projection after a
// SQL outage. Unknown facts remain mutable observations with Outcome=nil, so
// a later genuine final acknowledgement is not locked out.
func (s *Store) ProjectIntegrationPartial(ctx context.Context, evidence IntegrationReport, partial json.RawMessage) (Task, error) {
	if len(partial) > maxIntegrationReport || len(partial) > 0 && !json.Valid(partial) {
		return Task{}, fault.New(422, "invalid_integration_report", "部分输出无效")
	}
	current, err := s.checkIntegrationEvidence(ctx, evidence)
	if err != nil {
		return Task{}, err
	}
	return s.Transition(ctx, current.Task.ID, current.Task.Status, func(task *Task) error {
		binding, err := outcomeBinding(*task)
		if err != nil {
			return err
		}
		if binding != current.binding || task.Outcome != nil {
			return fault.New(409, "integration_report_conflict", "任务已确认其他结果，未覆盖")
		}
		if task.Status != "cancelled" {
			task.Status = "interrupted"
		}
		task.Result = append(json.RawMessage(nil), partial...)
		task.Error = &TaskError{Code: "unknown_result", Message: "外部结果未确认；已有输出保留，不自动重新提交"}
		return nil
	})
}

// SettleIntegrationReport delivers a server-derived known result from saved
// evidence. Reconciliation performs no external I/O and never recreates the
// live claim/nonce. Unknown observations must use ProjectIntegrationPartial.
func (s *Store) SettleIntegrationReport(ctx context.Context, evidence IntegrationReport, outcome protocol.TaskOutcome) (Task, error) {
	if outcome.Status != "completed" && outcome.Status != "failed" {
		return Task{}, fault.New(422, "integration_outcome_unconfirmed", "不明观察不能写成不可变结束回执")
	}
	current, err := s.checkIntegrationEvidence(ctx, evidence)
	if err != nil {
		return Task{}, err
	}
	// The immutable identity excludes status; a stopped task is still allowed
	// to receive its original acknowledgement through the shared journal.
	snapshot := current.Task
	snapshot.Status = "processing"
	task, err := s.Settle(ctx, snapshot, outcome)
	if err != nil {
		return task, err
	}
	return task, s.AcknowledgeIntegration(ctx, task.ID)
}
