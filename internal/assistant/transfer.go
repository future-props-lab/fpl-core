package assistant

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/workspacefiles"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"path/filepath"
)

// TransferConversations only operates on staged native profiles. Live worker
// ownership and approvals must never cross the change of account.
func TransferConversations(ctx context.Context, from, to, source, target string) (int, error) {
	if from == to || source == target || target == "" {
		return 0, historyConflict()
	}
	snap, e := ReadNativeHistory(ctx, from, source)
	if e != nil {
		return 0, e
	}
	n := len(snap.workspaces)
	if len(snap.artifacts) != 0 {
		return 0, fmt.Errorf("请先核对未结工具回执")
	}
	for ri := range snap.rows {
		r := &snap.rows[ri]
		if r.Table == "amadeus_runs" && r.text("status") == "waiting_approval" {
			for i, col := range r.Columns {
				if col == "status" {
					r.Values[i] = historyCell{Kind: "text", Value: "cancelled"}
				}
			}
		}
		switch r.Table {
		case "amadeus_runs", "amadeus_actions", "amadeus_questions", "amadeus_native_jobs", "amadeus_run_instructions":
			switch r.text("status") {
			case "completed", "succeeded", "failed", "cancelled", "canceled", "rejected", "answered", "expired", "dismissed", "unknown", "applied", "interrupted", "done":
			default:
				return 0, fmt.Errorf("存在待完成的助手操作")
			}
		}
	}
	db, e := sqlite.Open(ctx, filepath.Join(to, "amadeus.sqlite3"), false)
	if e != nil {
		return 0, e
	}
	defer db.Close()
	if e = Check(ctx, db); e != nil {
		return 0, e
	}
	for _, w := range snap.workspaces {
		if len(w.Files) == 0 {
			continue
		}
		rel := "workspaces/" + w.Conversation
		exists, e := privatefile.DirectoryExists(to, rel)
		if e != nil || exists {
			return 0, historyConflict()
		}
		dir, e := privatefile.OpenDirectory(to, rel, true)
		if e != nil {
			return 0, e
		}
		dir.Close()
		if e = workspacefiles.Copy(ctx, w.SourceRoot, filepath.Join(to, rel), w.Files); e != nil {
			return 0, e
		}
	}
	e = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, e := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); e != nil {
			return e
		}
		for _, r := range snap.rows {
			for i, col := range r.Columns {
				switch col {
				case "owner_user_id", "user_id":
					if r.text(col) == source {
						r.Values[i] = historyCell{"text", target}
					}
				case "active_owner_key":
					r.Values[i] = historyCell{Kind: "null"}
				case "model_id":
					if r.Table == "amadeus_conversations" {
						r.Values[i] = historyCell{Kind: "null"}
					}
				}
			}
			if e := historyInsert(ctx, tx, r); e != nil {
				return e
			}
		}
		return nil
	})
	return n, e
}
