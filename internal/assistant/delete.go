package assistant

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func workspacePath(id string) (string, error) {
	if id == "" || id == "." || id == ".." || len(id) > 200 || strings.ContainsAny(id, "/\\\x00") {
		return "", fault.New(409, "unsafe_path", "助手会话目录不安全")
	}
	return "workspaces/" + id, nil
}

// Delete reserves durable file cleanup in the same CAS transaction as the
// original relational deletion. Working files are removed after the commit;
// an interruption retains a receipt, not an untracked orphan or replayed task.
func (r Records) Delete(ctx context.Context, id string, expected *int64) error {
	if e := r.requireWritableHistory(id); e != nil {
		return e
	}
	unlock := r.store.lockWorkspace(id)
	defer unlock()
	if expected == nil || *expected < 0 {
		return invalidInput()
	}
	if _, err := r.get(ctx, r.store.db, id); err != nil {
		return err
	}
	relative, err := workspacePath(id)
	if err != nil {
		return err
	}
	if _, err = privatefile.DirectoryExists(r.store.root, relative); err != nil {
		return fault.New(409, "unsafe_path", "助手会话目录不安全或不可读取")
	}
	if err = r.authorizeMutation(ctx); err != nil {
		return err
	}
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error {
		c, err := r.get(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.Revision != *expected {
			return conflict(c, *expected)
		}
		var active int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_runs WHERE conversation_id=? AND active_owner_key IS NOT NULL", id).Scan(&active); err != nil {
			return err
		}
		if active != 0 {
			return fault.New(409, "action_running", "请先停止正在执行的操作")
		}
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_actions WHERE conversation_id=? AND status='running'", id).Scan(&active); err != nil {
			return err
		}
		if active != 0 {
			return fault.New(409, "action_running", "请先停止正在执行的操作")
		}
		var receipts int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_go_workspace_deletions WHERE conversation_id=?", id).Scan(&receipts); err != nil {
			return err
		}
		if receipts != 0 {
			return fault.New(409, "workspace_receipt_conflict", "会话目录已有删除回执，须先核对来源")
		}
		stamp := r.store.timestamp()
		if _, err = tx.ExecContext(ctx, "INSERT INTO amadeus_go_workspace_deletions VALUES(?,?,?,?,'pending',?,?)", id, r.owner, r.user, *expected, stamp, stamp); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM amadeus_conversations WHERE id=? AND owner_user_id=? AND user_id=? AND revision=?", id, r.owner, r.user, *expected)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fault.New(409, "revision_conflict", "对话版本已改变")
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err = r.store.cleanupWorkspace(ctx, id); err != nil {
		return &fault.Error{Status: 503, Code: "conversation_deleted_cleanup_pending", Detail: "对话记录已删除，工作文件清理等待核对", Current: json.RawMessage(`{"deleted":true,"cleanup_pending":true}`)}
	}
	return nil
}
func (s *Store) cleanupWorkspace(ctx context.Context, id string) error {
	var status string
	err := s.db.QueryRowContext(ctx, "SELECT status FROM amadeus_go_workspace_deletions WHERE conversation_id=?", id).Scan(&status)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if status == "complete" {
		return nil
	}
	var live int
	if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_conversations WHERE id=?", id).Scan(&live); err != nil {
		return err
	}
	if live != 0 {
		return fault.New(409, "workspace_cleanup_conflict", "待清理目录重新出现会话，未删除文件")
	}
	relative, err := workspacePath(id)
	if err != nil {
		return err
	}
	if err = privatefile.RemoveDirectory(s.root, relative); err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, "UPDATE amadeus_go_workspace_deletions SET status='complete',updated_at=? WHERE conversation_id=? AND status='pending' AND NOT EXISTS(SELECT 1 FROM amadeus_conversations WHERE id=?)", s.timestamp(), id, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var current string
		if err = s.db.QueryRowContext(ctx, "SELECT status FROM amadeus_go_workspace_deletions WHERE conversation_id=?", id).Scan(&current); err != nil {
			return err
		}
		if current != "complete" {
			return fault.New(409, "workspace_cleanup_conflict", "工作目录清理状态已改变")
		}
	}
	return nil
}

// RecoverWorkspaceDeletions runs under the provider's startup/profile lock.
// It executes only committed cleanup receipts, never recovers native jobs.
func (s *Store) RecoverWorkspaceDeletions(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT conversation_id FROM amadeus_go_workspace_deletions WHERE status='pending' ORDER BY created_at,conversation_id")
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = s.cleanupWorkspace(ctx, id); err != nil {
			return fault.New(503, "assistant_cleanup_pending", "助手已提交的文件清理尚未完成，未创建替代存储")
		}
	}
	return nil
}
