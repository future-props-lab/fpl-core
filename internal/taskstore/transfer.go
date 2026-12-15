package taskstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// MergeHistory imports observations only. No connection, executable outcome,
// lease, provider task identifier or external result URL crosses accounts.
func (s *Store) MergeHistory(ctx context.Context, source *Store, app string, copyResource func(string) error) (int, error) {
	if s == source || app == "" {
		return 0, workspaceSnapshotConflict()
	}
	files := map[string]bool{}
	var tasks []workspaceTask
	var events []workspaceEvent
	for _, id := range []string{app, "core"} {
		state, e := source.workspaceState(ctx, id)
		if e != nil {
			return 0, e
		}
		for _, v := range state.Resources {
			files[v.ID] = true
		}
		tasks = append(tasks, state.Tasks...)
		events = append(events, state.Events...)
	}
	var nt, nr int
	if e := source.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM tasks),(SELECT count(*) FROM resources)").Scan(&nt, &nr); e != nil || nt != len(tasks) || nr != len(files) {
		return 0, workspaceSnapshotConflict()
	}
	for id := range files {
		if e := copyResource(id); e != nil {
			return 0, e
		}
	}
	if len(tasks) == 0 {
		return 0, nil
	}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, e := tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS account_history_tasks(id TEXT PRIMARY KEY,sha TEXT NOT NULL)"); e != nil {
			return e
		}
		for _, v := range tasks {
			var t Task
			if json.Unmarshal([]byte(v.Value), &t) != nil {
				return workspaceSnapshotConflict()
			}
			switch t.Status {
			case "running", "queued", "pending", "submitting", "cancelling":
				return fmt.Errorf("任务仍在执行，请先完成任务")
			}
			t.CredentialID = ""
			t.Connection = nil
			t.Outcome = nil
			t.ResultURL = ""
			t.ProviderTaskID = ""
			t.ExecutionProtocol = 0
			t.extra = nil
			t.Request.ConnectionID = ""
			t.Request.SessionID = ""
			raw, e := json.Marshal(t)
			if e != nil {
				return e
			}
			value, e := workspaceObservation(string(raw), fmt.Sprintf("%x", sha256.Sum256([]byte(v.Value))))
			if e != nil {
				return e
			}
			scope, _ := json.Marshal([]string{t.Request.ApplicationID, "transferred", t.ID})
			if _, e = tx.ExecContext(ctx, "INSERT INTO tasks VALUES(?,?,?,?,?,?)", v.ID, string(scope), v.RequestID, v.Fingerprint, v.Status, value); e != nil {
				return e
			}
			if _, e = tx.ExecContext(ctx, "INSERT INTO account_history_tasks VALUES(?,?)", v.ID, fmt.Sprintf("%x", sha256.Sum256([]byte(value)))); e != nil {
				return e
			}
		}
		for _, v := range events {
			if _, e := tx.ExecContext(ctx, "INSERT INTO events(task_id,kind,value,created) VALUES(?,?,?,?)", v.TaskID, v.Kind, v.Value, v.Created); e != nil {
				return e
			}
		}
		return nil
	})
	return len(tasks), err
}

func mergedObservations(ctx context.Context, q workspaceQuery, ids map[string]bool) error {
	var n int
	if e := q.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='account_history_tasks'").Scan(&n); e != nil || n == 0 {
		return e
	}
	rows, e := q.QueryContext(ctx, "SELECT m.id,m.sha,t.value FROM account_history_tasks m LEFT JOIN tasks t ON t.id=m.id")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id, sha, value string
		if e = rows.Scan(&id, &sha, &value); e != nil || ids[id] || fmt.Sprintf("%x", sha256.Sum256([]byte(value))) != sha {
			return workspaceSnapshotConflict()
		}
		ids[id] = true
	}
	return rows.Err()
}
