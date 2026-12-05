package taskstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// Cancel records a request against this live attempt. Its controller must then
// cancel and reap its own driver before retiring the handle. No task-ID-only
// API can construct this capability, and cancellation is not a remote outcome.
func (a *OwnedIntegration) Cancel(ctx context.Context) (task Task, err error) {
	if err = a.live(); err != nil {
		return
	}
	err = sqlite.Transaction(ctx, a.store.db, func(tx *sql.Tx) error {
		if _, _, err := a.proof(ctx, tx); err != nil {
			return err
		}
		current, err := taskFrom(tx.QueryRowContext(ctx, "SELECT value FROM tasks WHERE id=?", a.ID()))
		if err != nil {
			return err
		}
		if err = a.checkBinding(current); err != nil {
			return err
		}
		if current.Status != "running" && current.Status != "processing" {
			task = current
			return nil
		}
		task, err = a.store.transitionTx(ctx, tx, a.ID(), current.Status, func(value *Task) error {
			value.Status = "cancelled"
			value.Error = &TaskError{Code: "cancelled", Message: "已请求取消，等待执行器回收与结果核对"}
			return nil
		})
		return err
	})
	return
}

// Unconfirmed retains safe partial output without inventing an immutable final
// acknowledgement. Only a later genuine receipt may settle this uncertainty.
func (a *OwnedIntegration) Unconfirmed(ctx context.Context, partial json.RawMessage) (task Task, err error) {
	if err = a.live(); err != nil {
		return
	}
	if !a.observed.Load() || len(partial) > maxIntegrationReport || len(partial) > 0 && !json.Valid(partial) {
		return task, fault.New(422, "invalid_integration_report", "尚无可保存的实际集成观察")
	}
	err = sqlite.Transaction(ctx, a.store.db, func(tx *sql.Tx) error {
		if _, _, err := a.proof(ctx, tx); err != nil {
			return err
		}
		current, err := taskFrom(tx.QueryRowContext(ctx, "SELECT value FROM tasks WHERE id=?", a.ID()))
		if err != nil {
			return err
		}
		if err = a.checkBinding(current); err != nil {
			return err
		}
		if current.Outcome != nil || current.Status == "completed" || current.Status == "failed" {
			task = current
			return nil
		}
		task, err = a.store.transitionTx(ctx, tx, a.ID(), current.Status, func(value *Task) error {
			if value.Status != "cancelled" {
				value.Status = "interrupted"
			}
			value.Error = &TaskError{Code: "unknown_result", Message: "外部结果未确认；保留已有输出，不会自动重新提交"}
			if len(partial) > 0 {
				value.Result = bytes.Clone(partial)
			}
			return nil
		})
		return err
	})
	return
}
