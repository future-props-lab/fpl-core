package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

const outcomePrecisionCode = "outcome_precision_review"
const outcomePrecisionKey = "go_legacy_outcome_precision_review"

type outcomeBindingMatch int

const (
	outcomeExactBinding outcomeBindingMatch = iota
	outcomeLegacyPrecisionReview
)

func outcomePrecisionProblem() error {
	return fault.New(409, outcomePrecisionCode, "旧版输入数字精度需核验；原确认结果已保留，不会自动重放")
}

// Schema 1 could bind a request decoded through float64. This projection only
// identifies a historical ambiguity; it never grants exact-input success.
func legacyOutcomeBinding(task Task) (string, error) {
	raw, err := json.Marshal(task.Request)
	if err != nil {
		return "", err
	}
	var rounded protocol.Execution
	if err = json.Unmarshal(raw, &rounded); err != nil {
		return "", err
	}
	task.Request = rounded
	return outcomeBinding(task)
}
func matchOutcomeBinding(task Task, receipt outcomeReceipt) (outcomeBindingMatch, error) {
	conflict := func() (outcomeBindingMatch, error) {
		return outcomeExactBinding, fault.New(409, "outcome_binding_conflict", "任务结果与原执行输入不匹配")
	}
	if task.ID != receipt.TaskID || task.ExecutionProtocol != 2 || (receipt.Schema != 1 && receipt.Schema != 2) {
		return conflict()
	}
	exact, err := outcomeBinding(task)
	if err != nil {
		return outcomeExactBinding, err
	}
	if exact == receipt.Binding {
		// Once a precision ambiguity was recorded, a later request rewrite cannot
		// silently clear it by making the rounded number appear exact.
		if hasOutcomePrecisionReview(task) {
			return conflict()
		}
		return outcomeExactBinding, nil
	}
	if receipt.Schema == 1 {
		legacy, err := legacyOutcomeBinding(task)
		if err != nil {
			return outcomeExactBinding, err
		}
		if legacy == receipt.Binding {
			return outcomeLegacyPrecisionReview, nil
		}
	}
	return conflict()
}
func hasOutcomePrecisionReview(task Task) bool { return len(task.extra[outcomePrecisionKey]) > 0 }
func (s *Store) markOutcomePrecisionReview(ctx context.Context, tx *sql.Tx, task *Task, receipt outcomeReceipt) error {
	exact, err := outcomeBinding(*task)
	if err != nil {
		return err
	}
	marker, err := json.Marshal(map[string]any{"schema_version": 1, "receipt_binding": receipt.Binding, "exact_task_binding": exact})
	if err != nil {
		return err
	}
	if prior := task.extra[outcomePrecisionKey]; len(prior) > 0 {
		if string(prior) != string(marker) {
			return fault.New(409, "outcome_binding_conflict", "旧结果核验状态与当前输入不一致")
		}
		return nil
	}
	if task.Outcome != nil && !equalOutcome(*task.Outcome, receipt.Outcome) {
		return fault.New(409, "outcome_conflict", "任务已有不同的确认结果")
	}
	if task.Outcome == nil {
		switch task.Status {
		case "running", "processing", "cancelled", "interrupted", "recoverable":
		default:
			return fault.New(409, "invalid_outcome", "任务状态不能接收旧结果核验")
		}
		if task.Status == "running" || task.Status == "processing" {
			task.Status = "recoverable"
		}
	}
	if task.extra == nil {
		task.extra = map[string]json.RawMessage{}
	}
	task.extra[outcomePrecisionKey] = marker
	task.Error = &TaskError{Code: outcomePrecisionCode, Message: "旧版输入数字精度需核验；确认结果保留在本账号私有回执，不能重新执行"}
	task.UpdatedAt = s.timestamp()
	raw, err := jsonio.Bytes(*task)
	if err != nil {
		return err
	}
	if err = outcomeWriteOne(ctx, tx, "UPDATE tasks SET status=?,value=? WHERE id=?", task.Status, string(raw), task.ID); err != nil {
		return err
	}

	event, _ := json.Marshal(map[string]any{"code": outcomePrecisionCode, "receipt_schema": receipt.Schema})
	return outcomeWriteOne(ctx, tx, "INSERT INTO events(task_id,kind,value,created) VALUES(?,?,?,?)", task.ID, "task_outcome_review", string(event), s.timestamp())
}

func outcomeWriteOne(ctx context.Context, tx *sql.Tx, statement string, args ...any) error {
	result, err := tx.ExecContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return fault.New(503, "operation_unconfirmed", "结果状态或事件未确认")
	}
	return nil
}
