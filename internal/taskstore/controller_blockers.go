package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// ControllerBlockers reads all durable controller records, including terminal
// task states. Cancellation/interruption is not proof of a remote outcome.
// Unlike Tasks(false), this safety scan has no history-page limit. It neither
// acquires execution authority nor changes tasks or recovery evidence.
func (s *Store) ControllerBlockers(ctx context.Context) ([]protocol.LifecycleBlocker, error) {
	return controllerBlockers(ctx, s.root, s.db)
}

// ReadControllerBlockers inspects an existing unopened account without a
// worker lock, recovery, initialization or writable database connection.
func ReadControllerBlockers(ctx context.Context, root string) ([]protocol.LifecycleBlocker, error) {
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, err
	}
	db, err := sqlite.Open(ctx, filepath.Join(root, "core.sqlite3"), true)
	if err != nil {
		return nil, err
	}
	var version int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		return nil, errors.Join(fmt.Errorf("运行数据版本与当前 Core 不匹配"), err, db.Close())
	}
	items, err := controllerBlockers(ctx, root, db)
	return items, errors.Join(err, db.Close())
}

func controllerBlockers(ctx context.Context, root string, db *sql.DB) ([]protocol.LifecycleBlocker, error) {
	observations, err := workspaceObservations(ctx, root, db)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, "SELECT value FROM tasks ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []protocol.LifecycleBlocker{}
	for rows.Next() {
		var raw string
		var task Task
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &task); err != nil {
			return nil, err
		}
		if observations[task.ID] {
			continue
		}
		if task.Request.Kind != "integration" && task.ExecutionProtocol != 2 {
			continue
		}
		if modelCancelledBeforeIssue(task) {
			continue
		}
		if task.Outcome != nil && (task.Outcome.Status == "completed" || task.Outcome.Status == "failed") && validateOutcome(*task.Outcome) == nil && task.Outcome.RecordedAt > 0 && !hasOutcomePrecisionReview(task) {
			continue
		}
		// Historical completed records are confirmed legacy facts. A failed,
		// cancelled or interrupted status alone carries no such confirmation.
		if task.ExecutionProtocol < 2 && task.Status == "completed" && task.Outcome == nil {
			continue
		}
		result = append(result, protocol.LifecycleBlocker{Kind: "core_controller_result_unconfirmed", ID: task.ID})
	}
	return result, rows.Err()
}
