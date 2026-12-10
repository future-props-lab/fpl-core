package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func historyTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(root, 0700)
	s, e := Create(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s, root
}
func historyTestSource(t *testing.T) (*Store, *HistorySnapshot, string, string) {
	s, root := historyTestStore(t)
	ctx := context.Background()
	r, _ := s.Records("original-account", "original-account")
	c, e := r.Create(ctx)
	if e != nil {
		t.Fatal(e)
	}
	rev := c.Revision
	_, e = r.AddMessage(ctx, c.ID, protocol.ConversationMessageIn{ExpectedRevision: &rev, Role: "user", Content: "原始消息 9007199254740993"})
	if e != nil {
		t.Fatal(e)
	}
	owned, _, e := r.AdmitOwnedRun(ctx, c.ID, json.RawMessage(`{"agent_id":"codex","agent_model":"synthetic","model_id":"model","mode":"agent"}`), strings.Repeat("a", 64), "old-process")
	if e != nil {
		t.Fatal(e)
	}
	_ = owned
	if _, e = s.db.ExecContext(ctx, `INSERT INTO amadeus_native_jobs VALUES('unknown-job','original-account','request','external.operation','hash','{}','unknown','old-worker','old-lease',NULL,NULL,NULL,'unknown','原结果未知',0,'2026-12-01 01:00:00','2026-12-01 01:00:00')`); e != nil {
		t.Fatal(e)
	}
	dir := filepath.Join(root, "workspaces", c.ID, "imports")
	if e = os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "original.txt"), []byte("原始附件\n"), 0600); e != nil {
		t.Fatal(e)
	}
	snapshot, e := ReadNativeHistory(ctx, root, "original-account")
	if e != nil {
		t.Fatal(e)
	}
	return s, snapshot, c.ID, root
}
func TestHistoryImportPreservesUnknownAndNeverAcquiresExecutorOwnership(t *testing.T) {
	source, snapshot, id, _ := historyTestSource(t)
	target, root := historyTestStore(t)
	ctx := context.Background()
	records, _ := target.Records("original-account", "original-account")
	current, e := records.Create(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = records.WriteFile(ctx, current.ID, "imports", "new-before.txt", bytes.NewBufferString("new own file before import"), ""); e != nil {
		t.Fatal(e)
	}
	binding := strings.Repeat("b", 64)
	receipt, e := target.ImportHistory(ctx, []*HistorySnapshot{snapshot}, binding, "original-account")
	if e != nil {
		t.Fatal(e)
	}
	if receipt.UnknownJobs != 1 || receipt.Files != 1 || receipt.Rows["amadeus_runs"] != 1 {
		t.Fatal(receipt)
	}
	for _, s := range []*Store{source, target} {
		var status string
		if e = s.db.QueryRowContext(ctx, "SELECT status FROM amadeus_native_jobs WHERE id='unknown-job'").Scan(&status); e != nil || status != "unknown" {
			t.Fatal("unknown job changed", status, e)
		}
		if e = s.db.QueryRowContext(ctx, "SELECT status FROM amadeus_runs WHERE conversation_id=?", id).Scan(&status); e != nil || status != "running" {
			t.Fatal("run status fabricated", status, e)
		}
	}
	if blockers, err := target.ServiceBlockers(ctx); err != nil || len(blockers) != 0 {
		t.Fatal("historical rows became live stop blockers", blockers, err)
	}
	var leases int
	if e = target.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_go_run_ownership").Scan(&leases); e != nil || leases != 0 {
		t.Fatal("import acquired a live lease")
	}
	if e = target.RecoverOwnedRuns(ctx, "new-process"); e != nil {
		t.Fatal(e)
	}
	if _, _, e = records.AdmitOwnedRun(ctx, id, json.RawMessage(`{}`), strings.Repeat("c", 64), "new-process"); e == nil {
		t.Fatal("historical run reissued")
	}
	if _, e = records.WriteFile(ctx, id, "imports", "original.txt", bytes.NewBufferString("overwrite"), ""); e == nil {
		t.Fatal("old attachment overwritten")
	}
	if _, e = target.db.ExecContext(ctx, "UPDATE amadeus_runs SET status='completed' WHERE conversation_id=?", id); e == nil {
		t.Fatal("historical SQL mutation accepted")
	}
	title := "new native content"
	rev := current.Revision
	if _, e = records.Patch(ctx, current.ID, protocol.ConversationPatch{ExpectedRevision: &rev, Title: &title}); e != nil {
		t.Fatal("unrelated current content fenced", e)
	}
	if _, e = records.WriteFile(ctx, current.ID, "imports", "new-after.txt", bytes.NewBufferString("new own file after import"), ""); e != nil {
		t.Fatal(e)
	}
	again, e := target.ImportHistory(ctx, []*HistorySnapshot{snapshot}, binding, "original-account")
	if e != nil || again.PlanSHA256 != receipt.PlanSHA256 {
		t.Fatal("same-source retry", e)
	}
	if e = VerifyHistory(ctx, root, binding, receipt.PlanSHA256); e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(filepath.Join(root, "workspaces", id, "imports/original.txt"))
	if e != nil || string(data) != "原始附件\n" {
		t.Fatal("file changed")
	}
}
func TestHistoryImportRefusesSourceChangeAndTargetConflictWithoutReplacingData(t *testing.T) {
	for _, kind := range []string{"source-row", "source-extra-file", "target-conflict", "ignored-insert"} {
		t.Run(kind, func(t *testing.T) {
			source, snapshot, id, sourceRoot := historyTestSource(t)
			target, root := historyTestStore(t)
			ctx := context.Background()
			switch kind {
			case "source-row":
				source.db.ExecContext(ctx, "UPDATE amadeus_conversations SET title='changed' WHERE id=?", id)
			case "source-extra-file":
				os.WriteFile(filepath.Join(sourceRoot, "workspaces", id, "imports/extra.txt"), []byte("new"), 0600)
			case "target-conflict":
				_, e := target.db.ExecContext(ctx, `INSERT INTO amadeus_conversations VALUES(?, 'original-account','original-account','code-agent',NULL,'keep existing',NULL,0,'2026-12-01 01:00:00','2026-12-01 01:00:00')`, id)
				if e != nil {
					t.Fatal(e)
				}
			case "ignored-insert":
				target.db.ExecContext(ctx, "CREATE TRIGGER ignore_message BEFORE INSERT ON amadeus_messages BEGIN SELECT RAISE(IGNORE);END")
			}
			if _, e := target.ImportHistory(ctx, []*HistorySnapshot{snapshot}, strings.Repeat("b", 64), "original-account"); e == nil {
				t.Fatal("unverified source/target published")
			}
			var n int
			target.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_runs").Scan(&n)
			if n != 0 {
				t.Fatal("partial SQL import escaped rollback")
			}
			if kind == "target-conflict" {
				var title string
				target.db.QueryRowContext(ctx, "SELECT title FROM amadeus_conversations WHERE id=?", id).Scan(&title)
				if title != "keep existing" {
					t.Fatal("existing content replaced")
				}
			}
			_ = root
		})
	}
}
func TestPublishedHistoryRejectsExtraFilesAndSQLTampering(t *testing.T) {
	for _, kind := range []string{"active-extra", "archive-extra", "sql-row", "plan-bytes"} {
		t.Run(kind, func(t *testing.T) {
			_, snapshot, id, _ := historyTestSource(t)
			target, root := historyTestStore(t)
			ctx := context.Background()
			binding := strings.Repeat("b", 64)
			r, e := target.ImportHistory(ctx, []*HistorySnapshot{snapshot}, binding, "original-account")
			if e != nil {
				t.Fatal(e)
			}
			switch kind {
			case "active-extra":
				os.WriteFile(filepath.Join(root, "workspaces", id, "imports/extra.txt"), []byte("extra"), 0600)
			case "archive-extra":
				os.WriteFile(filepath.Join(root, "history-originals", id, "imports/extra.txt"), []byte("extra"), 0600)
			case "sql-row":
				target.db.ExecContext(ctx, "DROP TRIGGER amadeus_runs_historical_update")
				target.db.ExecContext(ctx, "UPDATE amadeus_runs SET partial_text='tampered' WHERE conversation_id=?", id)
			case "plan-bytes":
				p := filepath.Join(root, historyPlanName)
				raw, _ := os.ReadFile(p)
				os.WriteFile(p, append(raw, ' '), 0600)
			}
			if e = VerifyHistory(ctx, root, binding, r.PlanSHA256); e == nil {
				t.Fatal("altered published history accepted", kind)
			}
		})
	}
}

func TestHistoricalActiveJobNeverBecomesThisProcessStopOwnership(t *testing.T) {
	source, _, id, sourceRoot := historyTestSource(t)
	ctx := context.Background()
	if _, e := source.db.ExecContext(ctx, "UPDATE amadeus_native_jobs SET status='running' WHERE id='unknown-job'"); e != nil {
		t.Fatal(e)
	}
	snapshot, e := ReadNativeHistory(ctx, sourceRoot, "original-account")
	if e != nil {
		t.Fatal(e)
	}
	target, _ := historyTestStore(t)
	if _, e = target.ImportHistory(ctx, []*HistorySnapshot{snapshot}, strings.Repeat("b", 64), "original-account"); e != nil {
		t.Fatal(e)
	}
	if blockers, e := target.ServiceBlockers(ctx); e != nil || len(blockers) != 0 {
		t.Fatal(blockers, e)
	}
	records, _ := target.Records("original-account", "original-account")
	current, e := records.Create(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = records.AdmitOwnedRun(ctx, current.ID, json.RawMessage(`{"agent_id":"codex","agent_model":"synthetic","model_id":"model","mode":"agent"}`), strings.Repeat("c", 64), "current-process"); e != nil {
		t.Fatal(e)
	}
	blockers, e := target.ServiceBlockers(ctx)
	if e != nil || len(blockers) != 1 || blockers[0].Kind != "assistant_active_run" {
		t.Fatal("live current lease lost", id, blockers, e)
	}
}
