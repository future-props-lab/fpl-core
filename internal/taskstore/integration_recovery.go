package taskstore

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// AcknowledgeIntegration only clears private evidence after an already durable
// known outcome. It cannot complete an unknown task, recover an execution
// handle, launch a driver, or trust a marker without its private journal.
func (s *Store) AcknowledgeIntegration(ctx context.Context, id string) error {
	var binding string
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		journal, revision, err := readIntegrationAttempt(ctx, tx, id)
		if err != nil {
			return err
		}
		task, err := taskFrom(tx.QueryRowContext(ctx, "SELECT value FROM tasks WHERE id=?", id))
		if err != nil {
			return err
		}
		binding, err = outcomeBinding(task)
		if err != nil {
			return err
		}
		if binding != journal.Binding || ExecutionOwner(task) != IntegrationOwner {
			return fault.New(409, "task_owner_mismatch", "恢复记录与原任务不一致")
		}
		if task.Outcome == nil || task.Outcome.Status != "completed" && task.Outcome.Status != "failed" {
			return fault.New(409, "task_busy", "尚无可信结束回执；不会重新执行")
		}
		if journal.Phase == "settled" {
			return nil
		}
		journal.Phase, journal.Report = "settled", nil
		return writeIntegrationAttempt(ctx, tx, id, journal, revision)
	})
	if err == nil {
		s.outcomeMu.Lock()
		err = s.removeIntegrationObservation(id, binding)
		s.outcomeMu.Unlock()
	}
	return err
}
