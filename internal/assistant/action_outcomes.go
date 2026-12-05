package assistant

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func (o OwnedAction) outcomeReceipt(status string, result json.RawMessage) (actionOutcomeReceipt, error) {
	var receipt actionOutcomeReceipt
	if o.records.store == nil || o.token == "" || o.boot == "" {
		return receipt, fault.New(409, "action_ownership_lost", "操作归属缺失")
	}
	if !validOutcomeStatus(status) {
		return receipt, invalidInput()
	}
	normalized, err := actionResult(result)
	if err != nil {
		return receipt, err
	}
	var arguments map[string]any
	decoder := json.NewDecoder(bytes.NewReader(o.arguments))
	decoder.UseNumber()
	if decoder.Decode(&arguments) != nil || arguments == nil {
		return receipt, fault.New(409, "action_ownership_lost", "原批准输入不可用")
	}
	digest, err := argumentsHash(arguments)
	if err != nil {
		return receipt, err
	}
	receipt = actionOutcomeReceipt{Schema: actionOutcomeSchema, ActionID: o.id, Conversation: o.conversation, Owner: o.records.owner, User: o.records.user, Boot: o.boot, Lease: leaseDigest(o.token), Tool: o.tool, ArgumentsSHA: digest, Status: status, Result: normalized, RecordedAt: o.records.store.timestamp()}
	return receipt, nil
}
func (o OwnedAction) finishOutcome(ctx context.Context, status string, result json.RawMessage) (json.RawMessage, error) {
	receipt, err := o.outcomeReceipt(status, result)
	if err != nil {
		return nil, err
	}
	store := o.records.store
	path, err := actionOutcomePath(store.root, o.id)
	if err != nil {
		return nil, err
	}
	lock := actionOutcomeLock(store.root, o.id)
	lock.Lock()
	defer lock.Unlock()
	// Reject a known SQL conflict first. If SQL is unavailable, retain the
	// live owner's actual observation before any filesystem operation can fail.
	current, settled, err := store.inspectActionOutcome(ctx, store.db, receipt)
	if err != nil {
		var problem *fault.Error
		if errors.As(err, &problem) {
			return nil, err
		}
	}
	if err == nil && settled {
		if _, err = os.Lstat(path); os.IsNotExist(err) {
			return current, nil
		}
	}
	if err = store.rememberActionOutcome(receipt); err != nil {
		return nil, err
	}
	return store.flushActionOutcomeLocked(ctx, receipt)
}

// FlushOutcome only retries local delivery of this action's retained result.
// The manager keeps the original private handle; no action ID can mint one.
func (o OwnedAction) FlushOutcome(ctx context.Context) error {
	if o.records.store == nil {
		return fault.New(409, "action_ownership_lost", "操作归属缺失")
	}
	store := o.records.store
	lock := actionOutcomeLock(store.root, o.id)
	lock.Lock()
	defer lock.Unlock()
	receipt, exists := store.actionOutcomePending(o.id)
	if !exists {
		return nil
	}
	if receipt.Lease != leaseDigest(o.token) || receipt.Boot != o.boot {
		return fault.New(409, "action_ownership_lost", "动作交付归属已改变")
	}
	_, err := store.flushActionOutcomeLocked(ctx, receipt)
	return err
}
func (s *Store) flushActionOutcomeLocked(ctx context.Context, receipt actionOutcomeReceipt) (json.RawMessage, error) {
	path, err := actionOutcomePath(s.root, receipt.ActionID)
	if err != nil {
		return nil, err
	}
	var journalErr error
	if _, err = os.Lstat(path); err == nil {
		prior, err := readActionOutcome(path)
		if err != nil {
			return nil, err
		}
		if !sameActionOutcome(prior, receipt) {
			return nil, fault.New(409, "action_outcome_conflict", "动作已有不同的确认结果回执")
		}
	} else if !os.IsNotExist(err) {
		journalErr = err
	} else {
		journalErr = writeActionOutcome(path, receipt)
	}
	out, err := s.applyActionOutcome(ctx, receipt)
	if err != nil {
		return nil, errors.Join(journalErr, err)
	}
	if journalErr == nil {
		if err = removeActionOutcome(s.root, path); err != nil {
			return out, err
		}
	}
	s.forgetActionOutcome(receipt)
	return out, nil
}

// inspectActionOutcome proves both the original approval and the private
// process claim. Imported IDs/unknown owners cannot acquire a delivery lease.
func (s *Store) inspectActionOutcome(ctx context.Context, q query, receipt actionOutcomeReceipt) (json.RawMessage, bool, error) {
	var status, tool, args, digest, lease, boot string
	var result, retired sql.NullString
	err := q.QueryRowContext(ctx, `SELECT a.status,a.tool_name,a.arguments_json,a.arguments_sha256,a.result_json,o.lease_digest,o.boot_id,o.retired_at FROM amadeus_actions a JOIN amadeus_go_action_ownership o ON o.action_id=a.id WHERE a.id=? AND a.conversation_id=? AND a.owner_user_id=? AND a.user_id=? AND o.owner_user_id=a.owner_user_id AND o.user_id=a.user_id`, receipt.ActionID, receipt.Conversation, receipt.Owner, receipt.User).Scan(&status, &tool, &args, &digest, &result, &lease, &boot, &retired)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, fault.New(409, "action_ownership_lost", "动作确认回执归属不存在")
	}
	if err != nil {
		return nil, false, err
	}
	var arguments map[string]any
	decoder := json.NewDecoder(strings.NewReader(args))
	decoder.UseNumber()
	if decoder.Decode(&arguments) != nil || arguments == nil {
		return nil, false, fault.New(409, "action_outcome_binding_conflict", "原批准输入无效")
	}
	actual, err := argumentsHash(arguments)
	if err != nil {
		return nil, false, err
	}
	if receipt.Lease != lease || receipt.Boot != boot || receipt.Tool != tool || receipt.ArgumentsSHA != digest || actual != digest {
		return nil, false, fault.New(409, "action_outcome_binding_conflict", "动作确认回执与原批准输入或执行归属不匹配")
	}
	records := Records{store: s, owner: receipt.Owner, user: receipt.User}
	if retired.Valid {
		existing, err := actionResult(json.RawMessage(result.String))
		if err != nil || !result.Valid || status != receipt.Status || !bytes.Equal(existing, receipt.Result) {
			return nil, false, fault.New(409, "action_outcome_conflict", "动作已有不同的已确认结果")
		}
		out, err := records.action(ctx, q, receipt.Conversation, receipt.ActionID)
		return out, true, err
	}
	if status != "running" {
		return nil, false, fault.New(409, "action_not_running", "动作已退出运行，确认结果保留待核对")
	}
	return nil, false, nil
}
func actionOutcomeWriteOne(ctx context.Context, tx *sql.Tx, statement string, args ...any) error {
	result, err := tx.ExecContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return fault.New(503, "operation_unconfirmed", "动作结果或执行归属写入未确认")
	}
	return nil
}
func (s *Store) applyActionOutcome(ctx context.Context, receipt actionOutcomeReceipt) (out json.RawMessage, err error) {
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		current, done, err := s.inspectActionOutcome(ctx, tx, receipt)
		if err != nil {
			return err
		}
		if done {
			out = current
			return nil
		}
		stamp := s.timestamp()
		if err = actionOutcomeWriteOne(ctx, tx, `UPDATE amadeus_actions SET status=?,result_json=?,updated_at=? WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=? AND status='running' AND arguments_sha256=?`, receipt.Status, string(receipt.Result), stamp, receipt.ActionID, receipt.Conversation, receipt.Owner, receipt.User, receipt.ArgumentsSHA); err != nil {
			return err
		}
		if err = actionOutcomeWriteOne(ctx, tx, `UPDATE amadeus_go_action_ownership SET retired_at=? WHERE action_id=? AND owner_user_id=? AND user_id=? AND lease_digest=? AND boot_id=? AND retired_at IS NULL`, stamp, receipt.ActionID, receipt.Owner, receipt.User, receipt.Lease, receipt.Boot); err != nil {
			return err
		}
		records := Records{store: s, owner: receipt.Owner, user: receipt.User}
		out, err = records.action(ctx, tx, receipt.Conversation, receipt.ActionID)
		return err
	})
	return out, err
}

// FlushActionOutcomes only delivers observations already retained by a live
// Go-owned action. It never claims approved/imported work or repeats effects.
// Call before startup recovery projects old unconfirmed running claims unknown.
func (s *Store) FlushActionOutcomes(ctx context.Context) error {
	for _, receipt := range s.pendingActionOutcomes() {
		lock := actionOutcomeLock(s.root, receipt.ActionID)
		lock.Lock()
		_, err := s.flushActionOutcomeLocked(ctx, receipt)
		lock.Unlock()
		if err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), actionOutcomePrefix) {
			continue
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		id := strings.TrimSuffix(strings.TrimPrefix(entry.Name(), actionOutcomePrefix), ".json")
		path, err := actionOutcomePath(s.root, id)
		if err != nil {
			return err
		}
		if filepath.Base(path) != entry.Name() {
			return fault.New(422, "invalid_action_outcome", "动作确认回执名称无效")
		}
		lock := actionOutcomeLock(s.root, id)
		lock.Lock()
		err = func() error {
			receipt, err := readActionOutcome(path)
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if receipt.ActionID != id {
				return fault.New(409, "action_outcome_binding_conflict", "动作确认回执编号不匹配")
			}
			if err = s.rememberActionOutcome(receipt); err != nil {
				return err
			}
			_, err = s.flushActionOutcomeLocked(ctx, receipt)
			return err
		}()
		lock.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}
