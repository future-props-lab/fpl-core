package assistant

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/sqlite"
)

// OwnedAction is a process-held claim, not a public action ID. Its lease is
// persisted only as a digest and never sent to browsers, plugins or engines.
type OwnedAction struct {
	records                             Records
	id, conversation, boot, token, tool string
	arguments                           json.RawMessage
}

func (o OwnedAction) ToolName() string           { return o.tool }
func (o OwnedAction) Arguments() json.RawMessage { return append(json.RawMessage(nil), o.arguments...) }

func (r Records) ClaimApprovedAction(ctx context.Context, conversation, id, boot string, available func(string) bool) (OwnedAction, json.RawMessage, error) {
	if boot == "" || len(boot) > 200 || available == nil {
		return OwnedAction{}, nil, fault.New(503, "action_unavailable", "操作执行器未连接")
	}
	if err := r.authorizeMutation(ctx); err != nil {
		return OwnedAction{}, nil, err
	}
	original, err := r.action(ctx, r.store.db, conversation, id)
	if err != nil {
		return OwnedAction{}, nil, err
	}
	var prepared struct {
		Tool      string         `json:"tool_name"`
		Arguments map[string]any `json:"arguments"`
		Digest    string         `json:"arguments_sha256"`
		Status    string         `json:"status"`
		RunID     *string        `json:"run_id"`
	}
	decoder := json.NewDecoder(bytes.NewReader(original))
	decoder.UseNumber()
	if err = decoder.Decode(&prepared); err != nil {
		return OwnedAction{}, nil, err
	}
	digest, err := argumentsHash(prepared.Arguments)
	if err != nil {
		return OwnedAction{}, nil, err
	}
	if prepared.Arguments == nil || prepared.Status != "approved" || digest != prepared.Digest {
		return OwnedAction{}, nil, fault.New(409, "approval_conflict", "操作未获批准或已经执行")
	}
	if !available(prepared.Tool) {
		return OwnedAction{}, nil, fault.New(503, "action_unavailable", "此操作执行器尚未就绪")
	}
	args, err := json.Marshal(prepared.Arguments)
	if err != nil {
		return OwnedAction{}, nil, err
	}
	owned := OwnedAction{records: r, id: id, conversation: conversation, boot: boot, token: rand.Text(), tool: prepared.Tool, arguments: args}
	var out json.RawMessage
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error {
		c, err := r.get(ctx, tx, conversation)
		if err != nil {
			return err
		}
		if c.ExecutorKind == "legacy-pi" {
			return fault.New(409, "legacy_readonly", "旧内核对话只读")
		}
		current, err := r.action(ctx, tx, conversation, id)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, original) {
			return fault.New(409, "approval_conflict", "批准操作已经改变")
		}
		if prepared.RunID != nil && *prepared.RunID != "" {
			var count int
			if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_runs WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=? AND status IN ('running','waiting_approval')", *prepared.RunID, conversation, r.owner, r.user).Scan(&count); err != nil {
				return err
			}
			if count != 1 {
				return fault.New(409, "run_not_active", "运行已经结束，操作不可执行")
			}
		}
		if err = r.authorizeMutation(ctx); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "UPDATE amadeus_actions SET status='running',updated_at=? WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=? AND status='approved' AND arguments_sha256=?", r.store.timestamp(), id, conversation, r.owner, r.user, prepared.Digest)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return fault.New(409, "approval_conflict", "操作已经开始")
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO amadeus_go_action_ownership VALUES(?,?,?,?,?,?,NULL)", id, r.owner, r.user, leaseDigest(owned.token), boot, r.store.timestamp()); err != nil {
			return err
		}
		out, err = r.action(ctx, tx, conversation, id)
		return err
	})
	if err != nil {
		if confirmed, ok := owned.reconcileClaim(ctx, err); ok {
			return owned, confirmed, nil
		}
		return OwnedAction{}, nil, err
	}
	return owned, out, nil
}
func (o OwnedAction) state(ctx context.Context, q query) (string, bool, error) {
	if o.records.store == nil || o.token == "" {
		return "", false, fault.New(409, "action_ownership_lost", "操作不属于当前执行器")
	}
	var status string
	var retired *string
	err := q.QueryRowContext(ctx, `SELECT a.status,o.retired_at FROM amadeus_actions a JOIN amadeus_go_action_ownership o ON o.action_id=a.id WHERE a.id=? AND a.conversation_id=? AND a.owner_user_id=? AND a.user_id=? AND o.owner_user_id=a.owner_user_id AND o.user_id=a.user_id AND o.lease_digest=? AND o.boot_id=?`, o.id, o.conversation, o.records.owner, o.records.user, leaseDigest(o.token), o.boot).Scan(&status, &retired)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, fault.New(409, "action_ownership_lost", "操作归属已失效")
	}
	return status, retired != nil, err
}
func (o OwnedAction) CheckRunning(ctx context.Context) error {
	if o.records.store == nil {
		return fault.New(409, "action_ownership_lost", "操作归属缺失")
	}
	if err := o.records.authorizeMutation(ctx); err != nil {
		return err
	}
	status, retired, err := o.state(ctx, o.records.store.db)
	if err != nil {
		return err
	}
	if retired || status != "running" {
		return fault.New(409, "action_not_running", "操作不再运行")
	}
	return nil
}
func (o OwnedAction) reconcileClaim(ctx context.Context, cause error) (json.RawMessage, bool) {
	var uncertain *sqlite.CommitError
	if !errors.As(cause, &uncertain) {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	db, err := sqlite.Open(ctx, filepath.Join(o.records.store.root, "amadeus.sqlite3"), false)
	if err != nil {
		return nil, false
	}
	defer db.Close()
	status, retired, err := o.state(ctx, db)
	if err != nil || retired || status != "running" {
		return nil, false
	}
	out, err := o.records.action(ctx, db, o.conversation, o.id)
	return out, err == nil
}

func (o OwnedAction) Finish(ctx context.Context, status string, result json.RawMessage) (json.RawMessage, error) {
	if o.records.store == nil {
		return nil, fault.New(409, "action_ownership_lost", "操作归属缺失")
	}
	if status != "completed" && status != "failed" && status != "unknown" && status != "cancelled" {
		return nil, invalidInput()
	}
	if len(result) > 8<<20 || !json.Valid(result) {
		return nil, invalidInput()
	}
	var out json.RawMessage
	err := sqlite.Transaction(ctx, o.records.store.db, func(tx *sql.Tx) error {
		current, retired, err := o.state(ctx, tx)
		if err != nil {
			return err
		}
		if retired || current != "running" {
			return fault.New(409, "action_not_running", "操作已结算或结果已核对")
		}
		stamp := o.records.store.timestamp()
		if _, err = tx.ExecContext(ctx, "UPDATE amadeus_actions SET status=?,result_json=?,updated_at=? WHERE id=? AND status='running'", status, string(result), stamp, o.id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE amadeus_go_action_ownership SET retired_at=? WHERE action_id=? AND lease_digest=? AND boot_id=? AND retired_at IS NULL", stamp, o.id, leaseDigest(o.token), o.boot); err != nil {
			return err
		}
		out, err = o.records.action(ctx, tx, o.conversation, o.id)
		return err
	})
	return out, err
}

// RecoverOwnedActions requires the provider's exclusive startup boundary. Only
// explicitly Go-owned old claims become unknown; imported work is untouched.
func (s *Store) RecoverOwnedActions(ctx context.Context, boot string) error {
	if boot == "" {
		return fault.New(503, "action_ownership_lost", "启动归属缺失")
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		stamp := s.timestamp()
		if _, err := tx.ExecContext(ctx, `UPDATE amadeus_actions SET status='unknown',result_json='{"message":"Go执行器已中断，操作结果待核实；不会自动重试"}',updated_at=? WHERE status='running' AND EXISTS(SELECT 1 FROM amadeus_go_action_ownership o WHERE o.action_id=amadeus_actions.id AND o.owner_user_id=amadeus_actions.owner_user_id AND o.user_id=amadeus_actions.user_id AND o.boot_id<>? AND o.retired_at IS NULL)`, stamp, boot); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE amadeus_go_action_ownership SET retired_at=? WHERE boot_id<>? AND retired_at IS NULL", stamp, boot)
		return err
	})
}
