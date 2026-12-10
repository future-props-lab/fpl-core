package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// IntegrationReport is recovery evidence, never execution authority. It has no
// nonce and cannot create a live handle or launch a driver after restart.
type IntegrationReport struct {
	Task    Task
	Phase   string
	Issued  bool
	Value   json.RawMessage
	store   *Store
	binding string
}

func (IntegrationReport) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("私有集成恢复记录不能序列化")
}

// Observe stores only caller-redacted facts. It does not require a still-live
// browser: revocation cannot make an already received outcome disappear.
func (a *OwnedIntegration) Observe(ctx context.Context, report json.RawMessage) error {
	if err := a.live(); err != nil {
		return err
	}
	if len(report) > maxIntegrationReport || !json.Valid(report) {
		return fault.New(422, "invalid_integration_report", "集成回执无效或超过限制")
	}
	// Keep the live evidence admission even if the database becomes unavailable.
	// Settle can still use the shared filesystem outcome journal in that case.
	a.observed.Store(true)
	a.store.outcomeMu.Lock()
	defer a.store.outcomeMu.Unlock()
	if journal, _, err := a.proof(ctx, a.store.db); err != nil {
		var problem *fault.Error
		if errors.As(err, &problem) {
			return err
		}
	} else if journal.Phase == "settled" || journal.Phase == "unissued" {
		return fault.New(409, "integration_already_settled", "集成任务已结束")
	} else if journal.Phase == "observed" {
		left, err1 := fingerprint(journal.Report)
		right, err2 := fingerprint(report)
		if err1 != nil || err2 != nil || left != right {
			return fault.New(409, "integration_report_conflict", "任务已保存其他实际回执")
		}
	}
	fileErr := a.store.retainIntegrationObservation(a.ID(), a.binding, report)
	var problem *fault.Error
	if errors.As(fileErr, &problem) {
		return fileErr
	}
	err := sqlite.Transaction(ctx, a.store.db, func(tx *sql.Tx) error {
		journal, revision, err := a.proof(ctx, tx)
		if err != nil {
			return err
		}
		current, err := taskFrom(tx.QueryRowContext(ctx, "SELECT value FROM tasks WHERE id=?", a.ID()))
		if err != nil {
			return err
		}
		if err = a.checkBinding(current); err != nil {
			return err
		}
		if journal.Phase == "observed" {
			prior, err := fingerprint(journal.Report)
			if err != nil {
				return err
			}
			incoming, err := fingerprint(report)
			if err != nil {
				return err
			}
			if prior == incoming {
				return nil
			}
			return fault.New(409, "integration_report_conflict", "任务已保存其他实际回执")
		}
		if journal.Phase != "prepared" && journal.Phase != "issued" {
			return fault.New(409, "integration_already_settled", "集成任务已结束")
		}
		journal.Phase, journal.Report = "observed", append(json.RawMessage(nil), report...)
		return writeIntegrationAttempt(ctx, tx, a.ID(), journal, revision)
	})
	if err != nil {
		return errors.Join(fileErr, err)
	}
	return nil
}

func (s *Store) IntegrationReport(ctx context.Context, id string) (out IntegrationReport, err error) {
	journal, _, err := readIntegrationAttempt(ctx, s.db, id)
	if err != nil {
		return out, err
	}
	out.Task, err = s.Task(ctx, id)
	if err != nil {
		return out, err
	}
	actual, err := outcomeBinding(out.Task)
	if err != nil {
		return out, err
	}
	if actual != journal.Binding || ExecutionOwner(out.Task) != IntegrationOwner {
		return out, fault.New(409, "task_owner_mismatch", "恢复记录与原任务不一致")
	}
	out.Phase, out.Issued, out.Value = journal.Phase, journal.Issued, journal.Report
	out.store, out.binding = s, journal.Binding
	if journal.Phase != "settled" {
		file, fileErr := s.readIntegrationObservation(id, journal.Binding)
		if fileErr != nil && !os.IsNotExist(fileErr) {
			return out, fileErr
		}
		if fileErr == nil {
			if len(out.Value) > 0 {
				left, err1 := fingerprint(out.Value)
				right, err2 := fingerprint(file)
				if err1 != nil || err2 != nil || left != right {
					return out, fault.New(409, "integration_observation_conflict", "数据库与文件观察回执不一致；保留原件")
				}
			}
			out.Value, out.Phase = file, "observed"
		}
	}
	return out, nil
}

// Settle reuses the shared acknowledgement journal, including its filesystem
// fallback and cancellation/partial-result rules. Private wire previews are
// removed only after the public outcome has been durably recorded.
func (a *OwnedIntegration) Settle(ctx context.Context, outcome protocol.TaskOutcome) (Task, error) {
	if err := a.live(); err != nil {
		return Task{}, err
	}
	if !a.observed.Load() {
		return Task{}, fault.New(409, "integration_report_required", "集成任务尚无实际回执")
	}
	if outcome.Status != "completed" && outcome.Status != "failed" {
		return Task{}, fault.New(422, "integration_outcome_unconfirmed", "不明观察不能写成不可变结束回执；原件保留待核对")
	}
	_, _, err := a.proof(ctx, a.store.db)
	if err != nil {
		var problem *fault.Error
		if errors.As(err, &problem) {
			return Task{}, err
		}
	}
	current, err := a.store.Task(ctx, a.ID())
	if err != nil {
		var problem *fault.Error
		if errors.As(err, &problem) {
			return Task{}, err
		}
	}
	if err == nil {
		if err = a.checkBinding(current); err != nil {
			return Task{}, err
		}
	}
	task, err := a.store.Settle(ctx, a.task, outcome)
	if err != nil {
		return task, err
	}
	err = sqlite.Transaction(ctx, a.store.db, func(tx *sql.Tx) error {
		journal, revision, err := a.proof(ctx, tx)
		if err != nil {
			return err
		}
		journal.Phase, journal.Report = "settled", nil
		return writeIntegrationAttempt(ctx, tx, a.ID(), journal, revision)
	})
	if err == nil {
		a.store.outcomeMu.Lock()
		err = a.store.removeIntegrationObservation(a.ID(), a.binding)
		a.store.outcomeMu.Unlock()
	}
	return task, err
}
