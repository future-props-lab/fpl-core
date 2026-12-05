package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func approvedFile(t *testing.T, r Records, conversation, tool, content string) string {
	t.Helper()
	args, _ := json.Marshal(map[string]any{"tool_name": tool, "arguments": map[string]any{"name": "approved.txt", "content": content}})
	raw, err := r.Propose(context.Background(), conversation, args)
	if err != nil {
		t.Fatal(err)
	}
	var action struct {
		ID  string `json:"id"`
		SHA string `json:"arguments_sha256"`
	}
	json.Unmarshal(raw, &action)
	body, _ := json.Marshal(map[string]any{"approve": true, "arguments_sha256": action.SHA})
	if _, err = r.Decide(context.Background(), conversation, action.ID, body); err != nil {
		t.Fatal(err)
	}
	return action.ID
}
func TestApprovedWorkFileClaimIsSingleUseAndRetainsKnownResultAfterSettlementFailure(t *testing.T) {
	store, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	id := approvedFile(t, r, c.ID, "write_work_file", "批准正文")
	var wins atomic.Int32
	var wg sync.WaitGroup
	var owned OwnedAction
	var mu sync.Mutex
	for range 8 {
		wg.Go(func() {
			claim, _, err := r.ClaimApprovedAction(ctx, c.ID, id, "boot", WorkFileAction)
			if err == nil {
				wins.Add(1)
				mu.Lock()
				owned = claim
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("claim winners", wins.Load())
	}
	raw, _ := json.Marshal(owned)
	if string(raw) != "{}" {
		t.Fatal("private lease exposed", string(raw))
	}
	blockers, err := store.ServiceBlockers(ctx)
	if err != nil || len(blockers) != 1 || blockers[0].Kind != "assistant_active_action" {
		t.Fatal(blockers, err)
	}
	if err = r.Delete(ctx, c.ID, revision(c.Revision)); err == nil {
		t.Fatal("deleted executing workspace")
	}
	result, err := owned.ExecuteWorkFile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	file, _, err := r.OpenFile(ctx, c.ID, "outputs", "approved.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(file)
	file.Close()
	if string(data) != "批准正文" {
		t.Fatal(string(data))
	}
	if _, err = store.db.ExecContext(ctx, "CREATE TRIGGER reject_action_finish BEFORE UPDATE OF retired_at ON amadeus_go_action_ownership BEGIN SELECT RAISE(ABORT,'synthetic settlement failure'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err = owned.Finish(ctx, "completed", result); err == nil {
		t.Fatal("settlement failure accepted")
	}
	if _, _, err = r.ClaimApprovedAction(ctx, c.ID, id, "next", WorkFileAction); err == nil {
		t.Fatal("unknown result replayed")
	}
	if err = store.RecoverOwnedActions(ctx, "next"); err == nil {
		t.Fatal("failed retirement recovery accepted")
	}
	if _, err = store.db.ExecContext(ctx, "DROP TRIGGER reject_action_finish"); err != nil {
		t.Fatal(err)
	}
	if err = store.RecoverOwnedActions(ctx, "next"); err != nil {
		t.Fatal(err)
	}
	action, err := r.action(ctx, store.db, c.ID, id)
	if err != nil || !strings.Contains(string(action), `"status":"completed"`) || !strings.Contains(string(action), `"name":"approved.txt"`) {
		t.Fatal(string(action), err)
	}
	if _, _, err = r.ClaimApprovedAction(ctx, c.ID, id, "next", WorkFileAction); err == nil {
		t.Fatal("recovered confirmed action replayed")
	}
	if _, err = owned.ExecuteWorkFile(ctx); err == nil {
		t.Fatal("retired lease wrote again")
	}
}
func TestActionFileCASLateAuthorityAndOwnedOnlyRecovery(t *testing.T) {
	store, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	id := approvedFile(t, r, c.ID, "write_script", "script正文")
	owned, _, err := r.ClaimApprovedAction(ctx, c.ID, id, "boot", WorkFileAction)
	if err != nil {
		t.Fatal(err)
	}
	result, err := owned.ExecuteWorkFile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owned.Finish(ctx, "completed", result); err != nil {
		t.Fatal(err)
	}
	id2 := approvedFile(t, r, c.ID, "write_script", "must not replace")
	second, _, err := r.ClaimApprovedAction(ctx, c.ID, id2, "boot", WorkFileAction)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = second.ExecuteWorkFile(ctx); err == nil {
		t.Fatal("file version conflict overwritten")
	}
	if _, err = second.Finish(ctx, "failed", json.RawMessage(`{"code":"revision_conflict"}`)); err != nil {
		t.Fatal(err)
	}
	// An imported running action has no Go ownership and is not recovered.
	foreign := approvedFile(t, r, c.ID, "write_work_file", "unknown source")
	if _, err = store.db.ExecContext(ctx, "UPDATE amadeus_actions SET status='running' WHERE id=?", foreign); err != nil {
		t.Fatal(err)
	}
	allowed := true
	r = r.WithAuthorization(func(context.Context) error {
		if !allowed {
			return errors.New("revoked")
		}
		return nil
	})
	thirdID := approvedFile(t, r, c.ID, "write_work_file", "never publish")
	third, _, err := r.ClaimApprovedAction(ctx, c.ID, thirdID, "boot", WorkFileAction)
	if err != nil {
		t.Fatal(err)
	}
	allowed = false
	if _, err = third.ExecuteWorkFile(ctx); err == nil {
		t.Fatal("late revoked file write")
	}
	if err = store.RecoverOwnedActions(ctx, "new-boot"); err != nil {
		t.Fatal(err)
	}
	raw, err := r.action(ctx, store.db, c.ID, foreign)
	if err != nil || !strings.Contains(string(raw), `"status":"running"`) {
		t.Fatal("imported action changed", string(raw), err)
	}
	if _, _, err = r.OpenFile(ctx, c.ID, "outputs", "approved.txt"); err == nil {
		t.Fatal("revoked write published")
	}
}
func TestActionClaimRequiresIndependentCommitAndAvailableExecutor(t *testing.T) {
	store, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	id := approvedFile(t, r, c.ID, "write_work_file", "once")
	if _, _, err := r.ClaimApprovedAction(ctx, c.ID, id, "boot", func(string) bool { return false }); err == nil {
		t.Fatal("unavailable executor claimed")
	}
	owned, _, err := r.ClaimApprovedAction(ctx, c.ID, id, "boot", WorkFileAction)
	if err != nil {
		t.Fatal(err)
	}
	lost := &sqlite.CommitError{Cause: errors.New("synthetic lost ack")}
	if _, ok := owned.reconcileClaim(ctx, lost); !ok {
		t.Fatal("durable claim not confirmed")
	}
	forged := owned
	forged.token = "not committed"
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE amadeus_go_action_ownership SET lease_digest=? WHERE action_id=?", leaseDigest(forged.token), id); err != nil {
		t.Fatal(err)
	}
	if _, ok := forged.reconcileClaim(ctx, lost); ok {
		t.Fatal("uncommitted lease executed")
	}
	tx.Rollback()
	if _, err = owned.Finish(ctx, "unknown", json.RawMessage(`{"message":"not submitted"}`)); err != nil {
		t.Fatal(err)
	}
	if _, ok := owned.reconcileClaim(ctx, lost); ok {
		t.Fatal("retired lease revived")
	}
}
