package taskstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

const outcomePrefix = ".execution-outcome-"

type outcomeReceipt struct {
	Schema  int                  `json:"schema_version"`
	TaskID  string               `json:"task_id"`
	Binding string               `json:"task_binding"`
	Outcome protocol.TaskOutcome `json:"outcome"`
}

func outcomeBinding(task Task) (string, error) {
	request, err := fingerprint(task.Request)
	if err != nil {
		return "", err
	}
	connection := sha256.Sum256(task.Connection)
	return fingerprint(struct {
		ID         string `json:"task_id"`
		Request    string `json:"request_fingerprint"`
		Connection string `json:"connection_sha256"`
		Credential string `json:"credential_id"`
		Protocol   int    `json:"execution_protocol"`
	}{task.ID, request, hex.EncodeToString(connection[:]), task.CredentialID, task.ExecutionProtocol})
}
func (s *Store) outcomePath(id string) (string, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return "", fault.New(422, "invalid_outcome", "任务结果编号无效")
	}
	return filepath.Join(s.root, outcomePrefix+id+".json"), nil
}
func validateOutcome(outcome protocol.TaskOutcome) error {
	if len(outcome.Result) > 0 && !json.Valid(outcome.Result) {
		return fault.New(422, "invalid_outcome", "任务结果 JSON 无效")
	}
	switch outcome.Status {
	case "completed":
		if outcome.Error != nil || !json.Valid(outcome.Result) {
			return fault.New(422, "invalid_outcome", "完成结果缺少确认")
		}
	case "failed", "interrupted":
		if outcome.Error == nil || outcome.Error.Code == "" {
			return fault.New(422, "invalid_outcome", "失败结果缺少状态")
		}
	default:
		return fault.New(422, "invalid_outcome", "任务结果状态无效")
	}
	return nil
}
func equalOutcome(a, b protocol.TaskOutcome) bool {
	a.RecordedAt = 0
	b.RecordedAt = 0
	x, xerr := json.Marshal(a)
	y, yerr := json.Marshal(b)
	return xerr == nil && yerr == nil && bytes.Equal(x, y)
}
func readOutcome(path string) (receipt outcomeReceipt, err error) {
	raw, err := privatefile.Read(path, 32<<20)
	if err != nil {
		return receipt, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&receipt); err != nil {
		return receipt, fault.New(422, "invalid_outcome_receipt", "任务结果回执无效")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF || (receipt.Schema != 1 && receipt.Schema != 2) || receipt.Outcome.RecordedAt <= 0 {
		return receipt, fault.New(422, "invalid_outcome_receipt", "任务结果回执版本无效")
	}
	if err := validateOutcome(receipt.Outcome); err != nil {
		return receipt, err
	}
	return receipt, nil
}

// Settle retains the executor acknowledgement before updating task state. A
// cancelled task keeps its cancellation and gains an immutable outcome. A SQL
// failure leaves a private receipt for delivery, never for provider replay.
func (s *Store) Settle(ctx context.Context, task Task, outcome protocol.TaskOutcome) (Task, error) {
	if err := validateOutcome(outcome); err != nil {
		return Task{}, err
	}
	if task.ExecutionProtocol != 2 || (task.Status != "running" && task.Status != "processing") {
		return Task{}, fault.New(409, "invalid_outcome", "只有原生已执行任务可以交付结果")
	}
	path, err := s.outcomePath(task.ID)
	if err != nil {
		return Task{}, err
	}
	binding, err := outcomeBinding(task)
	if err != nil {
		return Task{}, err
	}
	s.outcomeMu.Lock()
	defer s.outcomeMu.Unlock()
	// Reject a known conflicting acknowledgement before creating a recovery
	// receipt. If SQL itself is unavailable, the original execution snapshot
	// still permits us to retain the acknowledgement for later verification.
	if current, err := s.Task(ctx, task.ID); err == nil {
		actual, err := outcomeBinding(current)
		if err != nil {
			return Task{}, err
		}
		if actual != binding {
			return Task{}, fault.New(409, "outcome_binding_conflict", "任务结果与原执行输入不匹配")
		}
		if current.Outcome != nil && !equalOutcome(*current.Outcome, outcome) {
			return Task{}, fault.New(409, "outcome_conflict", "任务已确认其他执行结果")
		}
		if current.Outcome == nil {
			switch current.Status {
			case "running", "processing", "cancelled", "interrupted", "recoverable", "waiting_input", "waiting_auth":
			default:
				return Task{}, fault.New(409, "invalid_outcome", "任务状态不能交付此结果")
			}
		}
	} else if problem, ok := err.(*fault.Error); ok && problem.Status == 404 {
		return Task{}, err
	}
	receipt := outcomeReceipt{Schema: 2, TaskID: task.ID, Binding: binding, Outcome: outcome}
	receipt.Outcome.RecordedAt = s.timestamp()
	var writeErr error
	if _, err := os.Lstat(path); err == nil {
		prior, err := readOutcome(path)
		if err != nil {
			return Task{}, err
		}
		if prior.TaskID != task.ID || !equalOutcome(prior.Outcome, outcome) {
			return Task{}, fault.New(409, "outcome_conflict", "任务已有不同的执行结果回执")
		}
		match, err := matchOutcomeBinding(task, prior)
		if err != nil {
			return Task{}, err
		}
		if match == outcomeLegacyPrecisionReview {
			return s.applyOutcome(ctx, prior)
		}
		receipt = prior
	} else if !os.IsNotExist(err) {
		return Task{}, err
	} else {
		writeErr = privatefile.JSON(path, receipt)
	}
	settled, err := s.applyOutcome(ctx, receipt)
	if err != nil {
		return Task{}, errors.Join(writeErr, err)
	}
	if writeErr != nil {
		// The database can still retain an acknowledgement if its journal
		// filesystem failed; no result is dropped solely for that failure.
		return settled, nil
	}
	return settled, s.removeOutcome(path)
}

func (s *Store) applyOutcome(ctx context.Context, receipt outcomeReceipt) (task Task, err error) {
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		task, err = taskFrom(tx.QueryRowContext(ctx, "SELECT value FROM tasks WHERE id=?", receipt.TaskID))
		if err != nil {
			return err
		}
		match, err := matchOutcomeBinding(task, receipt)
		if err != nil {
			return err
		}
		if match == outcomeLegacyPrecisionReview {
			return s.markOutcomePrecisionReview(ctx, tx, &task, receipt)
		}
		if task.Outcome != nil {
			if !equalOutcome(*task.Outcome, receipt.Outcome) {
				return fault.New(409, "outcome_conflict", "任务已确认其他执行结果")
			}
			return nil
		}
		switch task.Status {
		case "running", "processing", "cancelled", "interrupted", "recoverable", "waiting_input", "waiting_auth":
		default:
			return fault.New(409, "invalid_outcome", "任务状态不能交付此结果")
		}
		prior := task.Status
		outcome := receipt.Outcome
		task.Outcome = &outcome
		if len(outcome.Result) > 0 {
			task.Result = outcome.Result
		}
		if prior == "running" || prior == "processing" || prior == "recoverable" || prior == "waiting_input" || prior == "waiting_auth" {
			task.Status = outcome.Status
			task.Error = outcome.Error
			if outcome.Status == "completed" {
				task.Progress = 100
			}
		} else if outcome.Status == "completed" {
			task.Error = &TaskError{Code: "stopped_result_retained", Message: "本地执行已停止；供应商确认结果已保留"}
		} else if outcome.Status == "failed" && outcome.Error != nil && outcome.Error.Code == "a2a_cancel_confirmed" {
			task.Error = outcome.Error
		} else if outcome.Status == "failed" {
			task.Error = &TaskError{Code: "stopped_provider_rejected", Message: "本地执行已停止；已收到失败回执，原错误与已有输出已保留"}
		}
		task.UpdatedAt = s.timestamp()
		raw, err := jsonio.Bytes(task)
		if err != nil {
			return err
		}
		if err := outcomeWriteOne(ctx, tx, "UPDATE tasks SET status=?,value=? WHERE id=?", task.Status, string(raw), task.ID); err != nil {
			return err
		}
		if prior != task.Status {
			value, _ := json.Marshal(map[string]string{"status": task.Status})
			if err := outcomeWriteOne(ctx, tx, "INSERT INTO events(task_id,kind,value,created) VALUES(?,?,?,?)", task.ID, "task_status", string(value), s.timestamp()); err != nil {
				return err
			}
		}
		value, err := json.Marshal(outcome)
		if err != nil {
			return err
		}
		return outcomeWriteOne(ctx, tx, "INSERT INTO events(task_id,kind,value,created) VALUES(?,?,?,?)", task.ID, "task_outcome", string(value), s.timestamp())
	})
	if err == nil && hasOutcomePrecisionReview(task) {
		return task, outcomePrecisionProblem()
	}
	return task, err
}
func (s *Store) removeOutcome(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	dir, err := os.Open(s.root)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// FlushOutcomes delivers known local acknowledgements; it performs no network
// calls and never changes or retries an execution request.
func (s *Store) FlushOutcomes(ctx context.Context) error {
	s.outcomeMu.Lock()
	defer s.outcomeMu.Unlock()
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), outcomePrefix) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		id := strings.TrimSuffix(strings.TrimPrefix(entry.Name(), outcomePrefix), ".json")
		path, err := s.outcomePath(id)
		if err != nil {
			return err
		}
		if filepath.Base(path) != entry.Name() {
			return fmt.Errorf("任务结果回执名称无效")
		}
		receipt, err := readOutcome(path)
		if err != nil {
			return err
		}
		if receipt.TaskID != id {
			return fault.New(409, "outcome_binding_conflict", "任务结果回执编号不匹配")
		}
		if _, err := s.applyOutcome(ctx, receipt); err != nil {
			var problem *fault.Error
			if errors.As(err, &problem) && problem.Code == outcomePrecisionCode {
				continue
			}
			return err
		}
		if err := s.removeOutcome(path); err != nil {
			return err
		}
	}
	return nil
}
