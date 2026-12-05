package assistant

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func workspaceFixture(t *testing.T, root, id string) string {
	t.Helper()
	path := filepath.Join(root, "workspaces", id)
	if err := os.MkdirAll(filepath.Join(path, "outputs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "outputs", "owned.txt"), []byte("synthetic private output"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestDeleteConversationCASActiveRunAndUnknownJobPreservation(t *testing.T) {
	ctx := context.Background()
	s, r, root := fixture(t)
	c, err := r.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	folder := workspaceFixture(t, root, c.ID)
	seedRun(t, s, c)
	requireCode(t, r.Delete(ctx, c.ID, revision(0)), "action_running")
	if _, err = os.Stat(folder); err != nil {
		t.Fatal("active workspace removed", err)
	}
	if _, err = s.db.ExecContext(ctx, "UPDATE amadeus_runs SET active_owner_key=NULL,status='cancelled' WHERE id='run'"); err != nil {
		t.Fatal(err)
	}
	requireCode(t, r.Delete(ctx, c.ID, revision(1)), "revision_conflict")
	denied := errors.New("revoked after local preparation")
	if err = r.WithAuthorization(func(context.Context) error { return denied }).Delete(ctx, c.ID, revision(0)); !errors.Is(err, denied) {
		t.Fatal(err)
	}
	if err = r.Delete(ctx, c.ID, revision(0)); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(folder); !os.IsNotExist(err) {
		t.Fatal("working files remain", err)
	}
	for _, table := range []string{"conversations", "runs", "messages", "actions", "questions", "run_events", "run_instructions"} {
		var n int
		if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_"+table).Scan(&n); err != nil || n != 0 {
			t.Fatal("original cascade incomplete", table, n, err)
		}
	}
	var status, worker, lease string
	var rev int
	if err = s.db.QueryRowContext(ctx, "SELECT status,worker_id,lease_id,revision FROM amadeus_native_jobs WHERE id='native'").Scan(&status, &worker, &lease, &rev); err != nil || status != "unknown" || worker != "old-worker" || lease != "old-lease" || rev != 1 {
		t.Fatal("unknown paid receipt changed", err)
	}
	if err = s.db.QueryRowContext(ctx, "SELECT status FROM amadeus_go_workspace_deletions WHERE conversation_id=?", c.ID).Scan(&status); err != nil || status != "complete" {
		t.Fatal("cleanup receipt not durable", status, err)
	}
	requireCode(t, r.Delete(ctx, c.ID, revision(0)), "not_found")
}
func TestDeleteRejectsForeignScopeUnsafeWorkspaceAndRollsBackReceipt(t *testing.T) {
	ctx := context.Background()
	s, r, root := fixture(t)
	c, _ := r.Create(ctx)
	folder := workspaceFixture(t, root, c.ID)
	foreign, _ := s.Records("another-account", "another-account")
	requireCode(t, foreign.Delete(ctx, c.ID, revision(0)), "not_found")
	if _, err := s.db.ExecContext(ctx, "CREATE TRIGGER deletion_failure BEFORE DELETE ON amadeus_conversations BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
		t.Fatal(err)
	}
	if err := r.Delete(ctx, c.ID, revision(0)); err == nil {
		t.Fatal("failed metadata delete succeeded")
	}
	var n int
	s.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_go_workspace_deletions").Scan(&n)
	if n != 0 {
		t.Fatal("rollback left a cleanup intent")
	}
	if _, err := os.Stat(filepath.Join(folder, "outputs", "owned.txt")); err != nil {
		t.Fatal("SQL failure removed files", err)
	}
	s.db.ExecContext(ctx, "DROP TRIGGER deletion_failure")
	os.RemoveAll(folder)
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(outside, "keep"), []byte("keep"), 0600)
	os.Symlink(outside, folder)
	requireCode(t, r.Delete(ctx, c.ID, revision(0)), "unsafe_path")
	if _, err := r.Detail(ctx, c.ID); err != nil {
		t.Fatal("unsafe directory removed metadata", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatal("external content changed", err)
	}
}
func TestDeleteCommittedReceiptRecoversAfterRestartWithoutReplayingJobs(t *testing.T) {
	ctx := context.Background()
	s, r, root := fixture(t)
	c, _ := r.Create(ctx)
	folder := workspaceFixture(t, root, c.ID)
	if err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		stamp := s.timestamp()
		if _, err := tx.ExecContext(ctx, "INSERT INTO amadeus_go_workspace_deletions VALUES(?,?,?,0,'pending',?,?)", c.ID, "account-a", "account-a", stamp, stamp); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM amadeus_conversations WHERE id=?", c.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err = os.Stat(folder); err != nil {
		t.Fatal("ordinary Open performed implicit cleanup", err)
	}
	if err = reopened.RecoverWorkspaceDeletions(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(folder); !os.IsNotExist(err) {
		t.Fatal("committed cleanup did not recover", err)
	}
	if err = reopened.RecoverWorkspaceDeletions(ctx); err != nil {
		t.Fatal("recovery not idempotent", err)
	}
}
func TestCleanupDoesNotDeleteReintroducedConversation(t *testing.T) {
	ctx := context.Background()
	s, r, root := fixture(t)
	c, _ := r.Create(ctx)
	folder := workspaceFixture(t, root, c.ID)
	stamp := s.timestamp()
	if _, err := s.db.ExecContext(ctx, "INSERT INTO amadeus_go_workspace_deletions VALUES(?,?,?,0,'pending',?,?)", c.ID, "account-a", "account-a", stamp, stamp); err != nil {
		t.Fatal(err)
	}
	requireCode(t, s.RecoverWorkspaceDeletions(ctx), "assistant_cleanup_pending")
	if _, err := os.Stat(filepath.Join(folder, "outputs", "owned.txt")); err != nil {
		t.Fatal("conflicting live workspace removed", err)
	}
}
func TestAssistantCleanupSchemaRequiresExplicitUpgradeAndPreservesSourcePrefix(t *testing.T) {
	for prefix := len(SourceMigrations()); prefix < len(Migrations()); prefix++ {
		t.Run(fmt.Sprintf("prefix-%d", prefix), func(t *testing.T) { testAssistantUpgradePrefix(t, prefix) })
	}
}
func testAssistantUpgradePrefix(t *testing.T, prefix int) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	db, err := sqlite.Create(ctx, filepath.Join(root, "amadeus.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	if err = sqlite.Apply(ctx, db, "amadeus", Migrations()[:prefix]); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO amadeus_conversations VALUES('source-conversation','account-a','account-a','code-agent',NULL,'Retained source title',NULL,0,'2026-12-05 00:00:00','2026-12-05 00:00:00')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if opened, err := Open(ctx, root); err == nil {
		opened.Close()
		t.Fatal("old registry silently upgraded")
	}
	db, err = sqlite.Open(ctx, filepath.Join(root, "amadeus.sqlite3"), false)
	if err != nil {
		t.Fatal(err)
	}
	if err = Initialize(ctx, db); err != nil {
		t.Fatal(err)
	}
	db.Close()
	opened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	records, _ := opened.Records("account-a", "account-a")
	detail, err := records.Detail(ctx, "source-conversation")
	if err != nil || detail.Conversation.Title != "Retained source title" {
		t.Fatal("upgrade replaced source records", err)
	}
	original, all := SourceMigrations(), Migrations()
	for i, m := range original {
		if all[i].ID != m.ID || all[i].SQL != m.SQL {
			t.Fatal("source migration changed")
		}
	}
}
