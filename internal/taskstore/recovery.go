package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func Terminal(status string) bool {
	switch status {
	case "completed", "failed", "cancelled", "interrupted":
		return true
	}
	return false
}

// Recover records uncertainty; it never submits work or retries a paid operation.
func (s *Store) Recover(ctx context.Context) error {
	observations, err := s.VerifiedWorkspaceObservations(ctx)
	if err != nil {
		return err
	}
	if err := s.CheckLegacyModelConversions(ctx); err != nil {
		return err
	}
	if err := s.FlushOutcomes(ctx); err != nil {
		return err
	}
	if err := s.FlushModelObservations(ctx); err != nil {
		return err
	}
	tasks, err := s.Tasks(ctx, true)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if (task.Status == "waiting_input" || task.Status == "waiting_auth") && hasModelQueryEvidence(task) {
			continue
		}
		if observations[task.ID] {
			continue
		}
		if (task.Status == "queued" && task.ExecutionProtocol == 2) || task.Status == "recoverable" {
			continue
		}
		_, err := s.Transition(ctx, task.ID, task.Status, func(t *Task) error {
			if t.ProviderTaskID != "" || t.ResultURL != "" {
				t.Status = "recoverable"
			} else {
				t.Status = "interrupted"
				t.Error = &TaskError{Code: "execution_interrupted", Message: "执行已中断，请核对原任务结果；不会自动重新提交"}
				if task.Status == "queued" {
					t.Error = &TaskError{Code: "legacy_queue_unconfirmed", Message: "旧任务的发出状态未确认；请核对原回执，不会自动重新提交"}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

type Blocker struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}
type StopReceipt struct {
	Blocked   []Blocker `json:"blocked"`
	Paused    bool      `json:"paused"`
	Operation string    `json:"operation"`
}

// Coordinate atomically fences admission and records only provably unissued cancellations as safe.
func (s *Store) Coordinate(ctx context.Context, application, action, operation string) (StopReceipt, error) {
	result := StopReceipt{Blocked: []Blocker{}, Operation: operation}
	if application == "" || (action != "stop" && action != "resume") || len(operation) < 1 || len(operation) > 100 {
		return result, fault.New(422, "validation", "生命周期请求无效")
	}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		observations, err := workspaceObservations(ctx, s.root, tx)
		if err != nil {
			return err
		}
		key := "lifecycle:" + application
		current, err := readConfig(ctx, tx, key, json.RawMessage(`{}`))
		if err != nil {
			return err
		}
		state := map[string]json.RawMessage{}
		if err := json.Unmarshal(current.Value, &state); err != nil {
			return err
		}
		var paused bool
		var prior string
		var safe []string
		if v, ok := state["paused"]; ok {
			if err := json.Unmarshal(v, &paused); err != nil {
				return err
			}
		}
		if v, ok := state["operation"]; ok {
			if err := json.Unmarshal(v, &prior); err != nil {
				return err
			}
		}
		if v, ok := state["safe_cancelled"]; ok {
			if err := json.Unmarshal(v, &safe); err != nil {
				return err
			}
		}
		if paused && prior != operation {
			return fault.New(409, "revision_conflict", "另一应用停止操作尚未完成")
		}
		result.Paused = action == "stop"
		state["paused"], _ = json.Marshal(result.Paused)
		if result.Paused {
			state["operation"], _ = json.Marshal(operation)
			proven := map[string]bool{}
			for _, id := range safe {
				proven[id] = true
			}
			validatedSafe := map[string]bool{}
			rows, err := tx.QueryContext(ctx, "SELECT value FROM tasks WHERE json_extract(value,'$.request.application_id')=?", application)
			if err != nil {
				return err
			}
			var tasks []Task
			for rows.Next() {
				var raw string
				var t Task
				if err := rows.Scan(&raw); err != nil {
					rows.Close()
					return err
				}
				if err := json.Unmarshal([]byte(raw), &t); err != nil {
					rows.Close()
					return err
				}
				tasks = append(tasks, t)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
			for _, t := range tasks {
				if observations[t.ID] {
					continue
				}
				owner := ExecutionOwner(t)
				nativeUnissued := owner != UnknownOwner && t.ProviderTaskID == "" && t.ResultURL == "" && (owner != ModelOwner || !modelHasExecutionEvidence(t) || modelCancelledBeforeIssue(t))
				if t.Status == "cancelled" && nativeUnissued && proven[t.ID] {
					validatedSafe[t.ID] = true
					continue
				}
				if t.Status == "completed" || (t.Outcome != nil && (t.Outcome.Status == "completed" || t.Outcome.Status == "failed")) {
					continue
				}
				// A protocol number alone cannot prove a future or imported
				// controller has not issued work. Preserve its original record.
				if owner == UnknownOwner {
					result.Blocked = append(result.Blocked, Blocker{Kind: "remote_result_unconfirmed", ID: t.ID})
					continue
				}
				unissued := t.Status == "queued" && nativeUnissued
				if t.Status != "cancelled" && t.Status != "interrupted" {
					if err := markModelUnissued(&t); err != nil {
						return err
					}
					t.Status = "cancelled"
					t.Error = &TaskError{Code: "cancelled", Message: "任务已取消"}
					t.UpdatedAt = s.timestamp()
					raw, err := jsonio.Bytes(t)
					if err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "UPDATE tasks SET status='cancelled',value=? WHERE id=?", string(raw), t.ID); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "INSERT INTO events(task_id,kind,value,created) VALUES(?,?,?,?)", t.ID, "task_status", `{"status":"cancelled"}`, s.timestamp()); err != nil {
						return err
					}
				}
				if unissued {
					validatedSafe[t.ID] = true
				} else {
					result.Blocked = append(result.Blocked, Blocker{Kind: "remote_result_unconfirmed", ID: t.ID})
				}
			}
			safe = make([]string, 0, len(validatedSafe))
			for id := range validatedSafe {
				safe = append(safe, id)
			}
			sort.Strings(safe)
			state["safe_cancelled"], _ = json.Marshal(safe)
		}
		encoded, err := jsonio.Bytes(state)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO configs VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,value=excluded.value", key, current.Revision+1, string(encoded))
		return err
	})
	return result, err
}

// AppendText persists the text and event in one transaction so replay cannot show a partial receipt.
func (s *Store) AppendText(ctx context.Context, id, delta string) error {
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		t, err := taskFrom(tx.QueryRowContext(ctx, "SELECT value FROM tasks WHERE id=?", id))
		if err != nil {
			return err
		}
		if t.Status != "running" && t.Status != "processing" {
			return fault.New(409, "revision_conflict", "任务不再接收输出")
		}
		if len(t.Text)+len(delta) > 8_000_000 {
			return fmt.Errorf("任务输出超过大小限制")
		}
		t.Text += delta
		t.UpdatedAt = s.timestamp()
		raw, err := jsonio.Bytes(t)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE tasks SET value=? WHERE id=?", string(raw), id); err != nil {
			return err
		}
		value, err := json.Marshal(map[string]string{"text": delta})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO events(task_id,kind,value,created) VALUES(?,?,?,?)", id, "assistant_delta", string(value), s.timestamp())
		return err
	})
}
