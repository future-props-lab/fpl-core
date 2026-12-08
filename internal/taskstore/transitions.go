package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func (s *Store) Transition(ctx context.Context, id, expected string, mutate func(*Task) error) (Task, error) {
	var task Task
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		task, err = s.transitionTx(ctx, tx, id, expected, mutate)
		return err
	})
	return task, err
}

func (s *Store) transitionTx(ctx context.Context, tx *sql.Tx, id, expected string, mutate func(*Task) error) (Task, error) {
	var task Task
	var err error
	task, err = taskFrom(tx.QueryRowContext(ctx, "SELECT value FROM tasks WHERE id=?", id))
	if err != nil {
		return task, err
	}
	if hasWorkspaceObservation(task) {
		return task, workspaceImportError()
	}
	if task.Status != expected {
		return task, fault.New(409, "revision_conflict", "任务状态已更新")
	}
	previous := task.Status
	originalTask := task
	originalID, originalConnection := task.ID, string(task.Connection)
	originalCredential, originalProtocol := task.CredentialID, task.ExecutionProtocol
	originalOutcome, err := json.Marshal(task.Outcome)
	if err != nil {
		return task, err
	}
	before, err := fingerprint(task.Request)
	if err != nil {
		return task, err
	}
	if err := mutate(&task); err != nil {
		return task, err
	}
	after, err := fingerprint(task.Request)
	if err != nil {
		return task, err
	}
	changedOutcome, err := json.Marshal(task.Outcome)
	if err != nil {
		return task, err
	}
	if task.ID != originalID || before != after || string(task.Connection) != originalConnection || task.CredentialID != originalCredential || task.ExecutionProtocol != originalProtocol || string(originalOutcome) != string(changedOutcome) || task.Progress < 0 || task.Progress > 100 {
		return task, fault.New(422, "invalid_transition", "任务身份、输入与连接快照不能改变")
	}
	switch task.Status {
	case "queued", "running", "processing", "completed", "failed", "cancelled", "recoverable", "interrupted", "waiting_input", "waiting_auth":
	default:
		return task, fault.New(422, "invalid_transition", "任务状态无效")
	}
	if previous == "queued" && (task.Status == "running" || task.Status == "processing") {
		delete(task.extra, modelUnissuedCancellation)
		if err := markModelIssued(&task, originalTask); err != nil {
			return task, err
		}
		gate, err := readConfig(ctx, tx, "lifecycle:"+task.Request.ApplicationID, json.RawMessage(`{}`))
		if err != nil {
			return task, err
		}
		var state struct {
			Paused bool `json:"paused"`
		}
		if err := json.Unmarshal(gate.Value, &state); err != nil {
			return task, err
		}
		if state.Paused {
			return task, fault.New(409, "application_stopping", "应用正在停止，请稍后重试")
		}
	}
	task.UpdatedAt = s.timestamp()
	raw, err := jsonio.Bytes(task)
	if err != nil {
		return task, err
	}
	result, err := tx.ExecContext(ctx, "UPDATE tasks SET status=?,value=? WHERE id=? AND status=?", task.Status, string(raw), id, expected)
	if err != nil {
		return task, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return task, err
	}
	if count != 1 {
		return task, fault.New(409, "task_write_unconfirmed", "任务状态写入未确认")
	}
	if previous != task.Status {
		value, _ := json.Marshal(map[string]string{"status": task.Status})
		_, err = tx.ExecContext(ctx, "INSERT INTO events(task_id,kind,value,created) VALUES(?,?,?,?)", id, "task_status", string(value), s.timestamp())
	}
	return task, err
}
