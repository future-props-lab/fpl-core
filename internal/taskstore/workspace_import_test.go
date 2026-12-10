package taskstore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func workspaceFixture(t *testing.T) (*WorkspaceSnapshot, *Store, Task) {
	t.Helper()
	s, root := testStore(t)
	ctx := context.Background()
	if _, err := s.SaveConfig(ctx, "catalog", json.RawMessage(`{"large":9007199254740993,"whole":1.0,"providers":[]}`), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveConfig(ctx, "credential:test", json.RawMessage(`"old-ciphertext"`), 0); err != nil {
		t.Fatal(err)
	}
	r := request("handover-original")
	r.ApplicationID = "dsh-visual-workshop"
	r.ResourceIDs = []string{"original-resource"}
	task, _, err := s.Admit(ctx, r, json.RawMessage(`{"original":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Event(ctx, task.ID, "original", json.RawMessage(`{"number":9007199254740993}`)); err != nil {
		t.Fatal(err)
	}
	raw := []byte("original resource bytes")
	sha := sourceConfigHash(raw)
	if err = os.Mkdir(filepath.Join(root, "artifacts"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "artifacts", sha), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RecordResource(ctx, protocol.Resource{ID: "original-resource", ApplicationID: r.ApplicationID, ByteSize: int64(len(raw)), SHA256: sha}); err != nil {
		t.Fatal(err)
	}
	path, _ := s.outcomePath(task.ID)
	if err = os.WriteFile(path, []byte(`{"unconfirmed":"original pending bytes"}`), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.SnapshotWorkspace(ctx, r.ApplicationID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(snapshot.Close)
	return snapshot, s, task
}
func workspaceTarget(t *testing.T) (*Store, string) {
	t.Helper()
	s, root := testStore(t)
	if err := os.Mkdir(filepath.Join(root, "artifacts"), 0700); err != nil {
		t.Fatal(err)
	}
	return s, root
}
func workspaceBinding() WorkspaceImportBinding {
	return WorkspaceImportBinding{strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)}
}
func workspaceTransform(id string, raw json.RawMessage) (json.RawMessage, error) {
	if id == "credential:test" {
		return json.RawMessage(`"new-ciphertext"`), nil
	}
	return raw, nil
}
func TestWorkspaceImportPreservesAnEmptyApplicationTaskNamespace(t *testing.T) {
	source, _ := testStore(t)
	if _, err := source.SaveConfig(context.Background(), "catalog", json.RawMessage(`{"providers":[]}`), 0); err != nil {
		t.Fatal(err)
	}
	snapshot, err := source.SnapshotWorkspace(context.Background(), "dsh-thought-workshop")
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	target, _ := workspaceTarget(t)
	receipt, err := target.ImportWorkspace(context.Background(), snapshot, workspaceBinding(), workspaceTransform)
	if err != nil || receipt.Tasks != 0 || receipt.Configs != 1 {
		t.Fatal(receipt, err)
	}
	if err = target.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err = target.VerifiedWorkspaceObservations(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func TestWorkspaceImportKeepsIdentityOfEvidenceAndNeverOwnsExecution(t *testing.T) {
	snapshot, source, task := workspaceFixture(t)
	target, root := workspaceTarget(t)
	ctx := context.Background()
	out, err := target.ImportWorkspace(ctx, snapshot, workspaceBinding(), workspaceTransform)
	if err != nil || out.State != "committed_observation_only" {
		t.Fatal(out, err)
	}
	saved, err := target.Task(ctx, task.ID)
	if err != nil || saved.Status != task.Status || saved.Request.RequestID != task.Request.RequestID || ExecutionOwner(saved) != UnknownOwner {
		t.Fatal("source task acquired execution", err)
	}
	if err = target.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = target.Transition(ctx, task.ID, task.Status, func(t *Task) error { t.Status = "completed"; return nil }); err == nil {
		t.Fatal("read-only task was settled")
	}
	receipt, err := target.Coordinate(ctx, task.Request.ApplicationID, "stop", "own-stop")
	if err != nil || len(receipt.Blocked) != 0 {
		t.Fatal("preserved source job became a live worker", err)
	}
	blockers, err := target.ControllerBlockers(ctx)
	if err != nil || len(blockers) != 0 {
		t.Fatal("immutable source evidence prevents independent stop", err)
	}
	active, err := target.Task(ctx, task.ID)
	if err != nil || active.Status != task.Status {
		t.Fatal("stop mutated original state", err)
	}
	original, _ := source.Task(ctx, task.ID)
	if original.Status != task.Status || hasWorkspaceObservation(original) {
		t.Fatal("source task changed")
	}
	events, err := target.Events(ctx, task.ID, 0)
	if err != nil || len(events) != 1 || string(events[0].Value) != `{"number":9007199254740993}` {
		t.Fatal("original event changed", err)
	}
	cfg, err := target.Config(ctx, "catalog", nil)
	if err != nil || !strings.Contains(string(cfg.Value), "9007199254740993") {
		t.Fatal("configuration precision lost", err)
	}
	p, err := readWorkspacePlan(root)
	if err != nil || len(p.Original.Artifacts) != 1 {
		t.Fatal("unknown outcome bytes lost", err)
	}
	if _, err = os.Stat(filepath.Join(root, p.Original.Artifacts[0].Name)); !os.IsNotExist(err) {
		t.Fatal("pending source evidence entered live outcome scanner")
	}
	file, err := os.ReadFile(filepath.Join(root, "artifacts", sourceConfigHash([]byte("original resource bytes"))))
	if err != nil || string(file) != "original resource bytes" {
		t.Fatal("resource closure lost", err)
	}
	// An edited catalog is legitimate after activation, but never overwritten by
	// an explicit repeated migration; observation proof remains independently valid.
	if _, err = target.SaveConfig(ctx, "catalog", json.RawMessage(`{"edited":true}`), cfg.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = target.VerifiedWorkspaceObservations(ctx); err != nil {
		t.Fatal("catalog edit invalidated source evidence", err)
	}
	if _, err = target.ImportWorkspace(ctx, snapshot, workspaceBinding(), workspaceTransform); err == nil {
		t.Fatal("re-import overwrote current model configuration")
	}
}
func TestWorkspaceImportFrozenPlanSurvivesSQLFaultAndConcurrentRetry(t *testing.T) {
	for _, mode := range []string{"ignore", "rewrite", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			snapshot, _, _ := workspaceFixture(t)
			target, root := workspaceTarget(t)
			ctx := context.Background()
			trigger := `CREATE TRIGGER deny_workspace BEFORE INSERT ON tasks BEGIN SELECT RAISE(IGNORE); END`
			if mode == "rewrite" {
				trigger = `CREATE TRIGGER deny_workspace AFTER INSERT ON tasks BEGIN UPDATE tasks SET status='completed' WHERE id=NEW.id; END`
			}
			if mode == "unknown" {
				trigger = `CREATE TABLE handover_parent(id TEXT PRIMARY KEY);CREATE TABLE handover_child(id TEXT REFERENCES handover_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER deny_workspace AFTER INSERT ON tasks BEGIN INSERT INTO handover_child VALUES('missing'); END`
			}
			if _, err := target.db.Exec(trigger); err != nil {
				t.Fatal(err)
			}
			out, err := target.ImportWorkspace(ctx, snapshot, workspaceBinding(), workspaceTransform)
			if err == nil || out.State != "unconfirmed" {
				t.Fatal("SQL fault falsely acknowledged", out, err)
			}
			if mode == "unknown" {
				var ce *sqlite.CommitError
				if !errors.As(err, &ce) {
					t.Fatal("commit uncertainty lost", err)
				}
			}
			before, err := os.ReadFile(filepath.Join(root, workspacePlanName))
			if err != nil {
				t.Fatal(err)
			}
			var count int
			target.db.QueryRow("SELECT count(*) FROM tasks").Scan(&count)
			if count != 0 {
				t.Fatal("partial writes escaped")
			}
			if _, err = target.db.Exec("DROP TRIGGER deny_workspace"); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			fail := make(chan error, 6)
			for range 6 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, e := target.ImportWorkspace(ctx, snapshot, workspaceBinding(), func(string, json.RawMessage) (json.RawMessage, error) {
						return nil, errors.New("must reuse frozen ciphertext")
					})
					if e != nil {
						fail <- e
					}
				}()
			}
			wg.Wait()
			close(fail)
			for e := range fail {
				t.Fatal(e)
			}
			after, _ := os.ReadFile(filepath.Join(root, workspacePlanName))
			if string(before) != string(after) {
				t.Fatal("retry regenerated private plan")
			}
		})
	}
}
func TestWorkspaceObservationProofMissingChangedAndForgedNeverBypassesStop(t *testing.T) {
	for _, mode := range []string{"missing", "task", "event", "forged", "receipt"} {
		t.Run(mode, func(t *testing.T) {
			snapshot, _, task := workspaceFixture(t)
			target, root := workspaceTarget(t)
			ctx := context.Background()
			if _, err := target.ImportWorkspace(ctx, snapshot, workspaceBinding(), workspaceTransform); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "missing":
				os.Remove(filepath.Join(root, workspacePlanName))
			case "task":
				target.db.Exec("UPDATE tasks SET status='completed' WHERE id=?", task.ID)
			case "event":
				target.db.Exec("UPDATE events SET kind='changed' WHERE task_id=?", task.ID)
			case "receipt":
				target.db.Exec("DELETE FROM configs WHERE id=?", workspaceReceiptKey)
			case "forged":
				r := request("forged")
				r.ApplicationID = task.Request.ApplicationID
				raw, _ := json.Marshal(Task{ID: "forged", Request: r, Status: "queued", ExecutionProtocol: 2})
				v, _ := workspaceObservation(string(raw), strings.Repeat("d", 64))
				target.db.Exec("INSERT INTO tasks VALUES(?,?,?,?,?,?)", "forged", "forged", r.RequestID, "synthetic", "queued", v)
			}
			if _, err := target.VerifiedWorkspaceObservations(ctx); err == nil {
				t.Fatal("changed proof accepted")
			}
			if _, err := target.ControllerBlockers(ctx); err == nil {
				t.Fatal("unsafe stop probe acknowledged")
			}
			if err := target.Recover(ctx); err == nil {
				t.Fatal("corrupt source proof recovered as native work")
			}
		})
	}
}
