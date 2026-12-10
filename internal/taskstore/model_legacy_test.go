package taskstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func legacyUnknownModel(t *testing.T, s *Store, name string, preMarker bool) (Task, []byte) {
	t.Helper()
	ctx := context.Background()
	issued := issuedObservedModel(t, s, name)
	if preMarker {
		if _, err := s.db.Exec("UPDATE tasks SET value=json_remove(value,'$.go_model_issued_once_v1') WHERE id=?", issued.ID); err != nil {
			t.Fatal(err)
		}
		var err error
		issued, err = s.Task(ctx, issued.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	outcome := protocol.TaskOutcome{Status: "interrupted", Result: json.RawMessage(`{"partial":9007199254740993,"whole":1.0}`), Error: &TaskError{Code: "execution_interrupted", Message: "old unknown, not a confirmed rejection"}}
	if _, err := s.Settle(ctx, issued, outcome); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := s.db.QueryRow("SELECT value FROM tasks WHERE id=?", issued.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return issued, raw
}
func requireLegacyCode(t *testing.T, err error, code string) {
	t.Helper()
	var p *fault.Error
	if !errors.As(err, &p) || p.Code != code {
		t.Fatalf("want %s got %v", code, err)
	}
}
func TestLegacyUnknownAuditConvertPreservesExactBytesWithoutReissuing(t *testing.T) {
	for _, preMarker := range []bool{false, true} {
		t.Run(map[bool]string{false: "issued-marker", true: "pre-marker"}[preMarker], func(t *testing.T) {
			s, root := testStore(t)
			ctx := context.Background()
			issued, original := legacyUnknownModel(t, s, "old", preMarker)
			audit, err := s.AuditLegacyModelInterruption(ctx, issued.ID)
			if err != nil || !audit.Summary().Eligible {
				t.Fatal(audit.Summary(), err)
			}
			if _, err = json.Marshal(audit); err == nil {
				t.Fatal("opaque audit serialized")
			}
			current, _ := s.Task(ctx, issued.ID)
			if current.Outcome == nil {
				t.Fatal("audit mutated old immutable fact")
			}
			converted, err := s.ConvertLegacyModelInterruption(ctx, audit)
			if err != nil || converted.State != "converted" {
				t.Fatal(converted, err)
			}
			name, _ := s.legacyModelFile(issued.ID)
			path := filepath.Join(root, name)
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("archive not private", err)
			}
			dir, err := s.legacyModelDirectory()
			if err != nil {
				t.Fatal(err)
			}
			archive, raw, err := readLegacyModelArchive(ctx, dir, name)
			dir.Close()
			if err != nil || !bytes.Equal(archive.OriginalTask, original) || legacyModelHash(raw) != converted.ArchiveSHA256 {
				t.Fatal("original bytes changed", err)
			}
			var originalFields map[string]json.RawMessage
			json.Unmarshal(original, &originalFields)
			if !bytes.Equal(archive.OriginalOutcome, originalFields["execution_outcome"]) {
				t.Fatal("original immutable receipt bytes changed")
			}
			task, err := s.Task(ctx, issued.ID)
			if err != nil || task.Outcome != nil || task.Status != "interrupted" || !modelEverIssued(task) || !bytes.Equal(task.Result, issuedResult(t, original)) {
				t.Fatal("conversion granted execution or lost partial", err)
			}
			if _, err = s.ConvertLegacyModelInterruption(ctx, audit); err != nil {
				t.Fatal("idempotent explicit retry", err)
			}
			var events int
			s.db.QueryRow("SELECT count(*) FROM events WHERE task_id=? AND kind='task_legacy_model_review'", task.ID).Scan(&events)
			if events != 1 {
				t.Fatal("duplicate conversion", events)
			}
			if err = s.Recover(ctx); err != nil {
				t.Fatal("completed conversion blocked startup", err)
			}
			if _, err = s.Transition(ctx, task.ID, "interrupted", func(v *Task) error { v.Status = "queued"; return nil }); err != nil {
				t.Fatal(err)
			}
			if _, err = s.Transition(ctx, task.ID, "queued", func(v *Task) error { v.Status = "running"; return nil }); err == nil {
				t.Fatal("conversion granted new issue")
			}
			if _, err = s.Transition(ctx, task.ID, "queued", func(v *Task) error { v.Status = "interrupted"; return nil }); err != nil {
				t.Fatal(err)
			}
			final := protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{"confirmed":9007199254740993,"whole":1.0}`)}
			if _, err = s.Settle(ctx, issued, final); err != nil {
				t.Fatal("bound later confirmation rejected", err)
			}
			if err = s.CheckLegacyModelConversions(ctx); err != nil {
				t.Fatal("later confirmation invalidated history", err)
			}
			if blocks, err := s.ControllerBlockers(ctx); err != nil || len(blocks) != 0 {
				t.Fatal("known result remained blocked", blocks, err)
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if err = reopened.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err = reopened.ResumeLegacyModelInterruption(ctx, task.ID, converted.ArchiveSHA256); err != nil {
				t.Fatal("restart reconciliation", err)
			}
		})
	}
}
func issuedResult(t *testing.T, raw []byte) json.RawMessage {
	t.Helper()
	var task Task
	if json.Unmarshal(raw, &task) != nil {
		t.Fatal("fixture")
	}
	return task.Result
}
func TestLegacyAuditRejectsOtherOwnersConfirmedOutcomesAndPrecision(t *testing.T) {
	for _, which := range []string{"integration", "unknown-owner", "failed", "completed", "no-time", "precision", "bad-proof", "live", "recoverable"} {
		t.Run(which, func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			issued, _ := legacyUnknownModel(t, s, which, false)
			task, _ := s.Task(ctx, issued.ID)
			switch which {
			case "integration":
				task.Request.Kind = "integration"
			case "unknown-owner":
				task.Connection = json.RawMessage(`null`)
			case "failed":
				task.Outcome.Status = "failed"
			case "completed":
				task.Outcome.Status = "completed"
				task.Outcome.Error = nil
			case "no-time":
				task.Outcome.RecordedAt = 0
			case "precision":
				task.extra[outcomePrecisionKey] = json.RawMessage(`{"review":true}`)
			case "bad-proof":
				task.extra[modelIssuedOnce] = json.RawMessage(`{"version":99}`)
			case "live":
				task.Status = "running"
			case "recoverable":
				task.Status = "recoverable"
			}
			raw, _ := json.Marshal(task)
			if _, err := s.db.Exec("UPDATE tasks SET status=?,value=? WHERE id=?", task.Status, string(raw), task.ID); err != nil {
				t.Fatal(err)
			}
			audit, err := s.AuditLegacyModelInterruption(ctx, task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if audit.Summary().Eligible {
				t.Fatal("ineligible legacy record authorized", which)
			}
			if _, err = s.ConvertLegacyModelInterruption(ctx, audit); err == nil {
				t.Fatal("blocked audit converted")
			}
			actual, _ := s.Task(ctx, task.ID)
			if actual.Outcome == nil {
				t.Fatal("blocked record changed")
			}
		})
	}
}
func TestLegacyAuditBlocksActiveReceiptAndCrossStorePermit(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	issued, _ := legacyUnknownModel(t, s, "receipt", false)
	path, _ := s.outcomePath(issued.ID)
	if err := os.WriteFile(path, []byte("unknown reserved receipt"), 0600); err != nil {
		t.Fatal(err)
	}
	audit, err := s.AuditLegacyModelInterruption(ctx, issued.ID)
	if err != nil || audit.Summary().Code != "legacy_model_active_receipt_pending" {
		t.Fatal(audit.Summary(), err)
	}
	os.Remove(path)
	audit, err = s.AuditLegacyModelInterruption(ctx, issued.ID)
	if err != nil {
		t.Fatal(err)
	}
	foreign, _ := testStore(t)
	if _, err = foreign.ConvertLegacyModelInterruption(ctx, audit); err == nil {
		t.Fatal("foreign root used opaque audit")
	}
	name, _ := s.legacyModelFile(issued.ID)
	if _, err = os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
		t.Fatal("read-only audit wrote intent", err)
	}
}
func TestLegacyConversionIgnoreAbortRetainsIntentAndBlocksRecoverUntilExplicitResume(t *testing.T) {
	for _, statement := range []string{"IGNORE", "ABORT,'rollback'"} {
		t.Run(statement, func(t *testing.T) {
			s, root := testStore(t)
			ctx := context.Background()
			issued, original := legacyUnknownModel(t, s, "rollback", true)
			audit, err := s.AuditLegacyModelInterruption(ctx, issued.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec("CREATE TRIGGER reject_conversion BEFORE INSERT ON events WHEN NEW.kind='task_legacy_model_review' BEGIN SELECT RAISE(" + statement + "); END;"); err != nil {
				t.Fatal(err)
			}
			got, err := s.ConvertLegacyModelInterruption(ctx, audit)
			if err == nil || got.State != "pending" {
				t.Fatal("failed event acknowledged", got, err)
			}
			var actual []byte
			s.db.QueryRow("SELECT value FROM tasks WHERE id=?", issued.ID).Scan(&actual)
			if !bytes.Equal(actual, original) {
				t.Fatal("SQL rollback changed immutable receipt")
			}
			requireLegacyCode(t, s.Recover(ctx), "legacy_model_conversion_pending")
			s.db.Exec("DROP TRIGGER reject_conversion")
			s.Close()
			reopened, err := Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			requireLegacyCode(t, reopened.Recover(ctx), "legacy_model_conversion_pending")
			got, err = reopened.ResumeLegacyModelInterruption(ctx, issued.ID, audit.Summary().ArchiveSHA256)
			if err != nil || got.State != "converted" {
				t.Fatal("explicit resume", got, err)
			}
			if err = reopened.Recover(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestLegacyConversionDeferredCommitUnknownIsReadOnlyFencedAcrossRestart(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	issued, original := legacyUnknownModel(t, s, "unknown-commit", true)
	audit, err := s.AuditLegacyModelInterruption(ctx, issued.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`CREATE TABLE legacy_parent(id INTEGER PRIMARY KEY);CREATE TABLE legacy_child(id INTEGER REFERENCES legacy_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER uncertain_conversion AFTER INSERT ON events WHEN NEW.kind='task_legacy_model_review' BEGIN INSERT INTO legacy_child VALUES(77); END;`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ConvertLegacyModelInterruption(ctx, audit)
	var uncertain *sqlite.CommitError
	if !errors.As(err, &uncertain) || got.State != "pending" {
		t.Fatal("commit ambiguity lost", got, err)
	}
	requireLegacyCode(t, s.CheckLegacyModelConversions(ctx), "legacy_model_conversion_pending")
	s.Close()
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var raw []byte
	reopened.db.QueryRow("SELECT value FROM tasks WHERE id=?", issued.ID).Scan(&raw)
	if !bytes.Equal(raw, original) {
		t.Fatal("failed commit changed original")
	}
	requireLegacyCode(t, reopened.Recover(ctx), "legacy_model_conversion_pending")
	reopened.db.Exec("DROP TRIGGER uncertain_conversion")
	if _, err = reopened.ResumeLegacyModelInterruption(ctx, issued.ID, audit.Summary().ArchiveSHA256); err != nil {
		t.Fatal(err)
	}
}
func TestLegacyArchiveFailureNeverClearsSQLAndUnknownArchiveCannotBeAdopted(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	issued, original := legacyUnknownModel(t, s, "fs-failure", false)
	audit, err := s.AuditLegacyModelInterruption(ctx, issued.ID)
	if err != nil {
		t.Fatal(err)
	}
	name, _ := s.legacyModelFile(issued.ID)
	path := filepath.Join(root, name)
	outside := filepath.Join(t.TempDir(), "foreign")
	os.WriteFile(outside, []byte("unchanged"), 0600)
	os.Symlink(outside, path)
	if _, err = s.ConvertLegacyModelInterruption(ctx, audit); err == nil {
		t.Fatal("foreign archive adopted")
	}
	var actual []byte
	s.db.QueryRow("SELECT value FROM tasks WHERE id=?", issued.ID).Scan(&actual)
	if !bytes.Equal(actual, original) {
		t.Fatal("failed archive changed original")
	}
	if raw, _ := os.ReadFile(outside); string(raw) != "unchanged" {
		t.Fatal("outside archive modified")
	}
	os.Remove(path)
	if _, err = s.ConvertLegacyModelInterruption(ctx, audit); err != nil {
		t.Fatal(err)
	}
	os.Remove(path)
	requireLegacyCode(t, s.CheckLegacyModelConversions(ctx), "legacy_model_archive_missing")
	if _, err = s.ConvertLegacyModelInterruption(ctx, audit); err == nil {
		t.Fatal("converted task missing archive acknowledged")
	}
}
func TestLegacyConcurrentExplicitConversionIsExactlyOnceAndAuditIsCASBound(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	issued, _ := legacyUnknownModel(t, s, "concurrent", true)
	audit, err := s.AuditLegacyModelInterruption(ctx, issued.ID)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			if _, err := s.ConvertLegacyModelInterruption(ctx, audit); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	var n int
	s.db.QueryRow("SELECT count(*) FROM events WHERE task_id=? AND kind='task_legacy_model_review'", issued.ID).Scan(&n)
	if n != 1 {
		t.Fatal("duplicate conversion", n)
	}
	next, _ := legacyUnknownModel(t, s, "changed", true)
	stale, err := s.AuditLegacyModelInterruption(ctx, next.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Transition(ctx, next.ID, "interrupted", func(v *Task) error { v.Text = "later evidence"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ConvertLegacyModelInterruption(ctx, stale); err == nil {
		t.Fatal("stale audit rewrote later evidence")
	}
}

func TestLegacyHistoryPrivateCopyAndCancelledDecisionRemainAfterActualConfirmation(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	issued := issuedObservedModel(t, s, "cancelled-history")
	if _, err := s.CancelModelTask(ctx, issued.ID, "running"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Settle(ctx, issued, protocol.TaskOutcome{Status: "interrupted", Result: json.RawMessage(`{"partial":1.0}`), Error: &TaskError{Code: "execution_interrupted"}}); err != nil {
		t.Fatal(err)
	}
	audit, err := s.AuditLegacyModelInterruption(ctx, issued.ID)
	if err != nil || !audit.Summary().Eligible {
		t.Fatal(audit.Summary(), err)
	}
	if _, err = s.ConvertLegacyModelInterruption(ctx, audit); err != nil {
		t.Fatal(err)
	}
	history, err := s.LegacyModelHistory(ctx, issued.ID)
	if err != nil || history.ArchiveSHA256() != audit.Summary().ArchiveSHA256 {
		t.Fatal(err)
	}
	if _, err = json.Marshal(history); err == nil {
		t.Fatal("private history implicitly serialized")
	}
	raw := history.OriginalTask()
	raw[0] = '!'
	if !json.Valid(history.OriginalTask()) || !json.Valid(history.OriginalOutcome()) {
		t.Fatal("caller mutated retained history")
	}
	final := protocol.TaskOutcome{Status: "failed", Error: &TaskError{Code: "confirmed_rejection"}}
	task, err := s.Settle(ctx, issued, final)
	if err != nil || task.Status != "cancelled" || task.Outcome == nil || task.Outcome.Status != "failed" {
		t.Fatal("confirmation erased cancellation", err)
	}
	if err = s.CheckLegacyModelConversions(ctx); err != nil {
		t.Fatal(err)
	}
}
func TestLegacyContextCancellationAndWrongResumeDigestDoNotChangeOriginal(t *testing.T) {
	s, root := testStore(t)
	issued, original := legacyUnknownModel(t, s, "cancelled-maintenance", true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.AuditLegacyModelInterruption(ctx, issued.ID); err == nil {
		t.Fatal("cancelled audit acknowledged")
	}
	audit, err := s.AuditLegacyModelInterruption(context.Background(), issued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ConvertLegacyModelInterruption(ctx, audit); err == nil {
		t.Fatal("cancelled conversion acknowledged")
	}
	var current []byte
	s.db.QueryRow("SELECT value FROM tasks WHERE id=?", issued.ID).Scan(&current)
	if !bytes.Equal(current, original) {
		t.Fatal("cancel changed original")
	}
	name, _ := s.legacyModelFile(issued.ID)
	if _, err = os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
		t.Fatal("cancellation wrote intent", err)
	}
	if _, err = s.ConvertLegacyModelInterruption(context.Background(), audit); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ResumeLegacyModelInterruption(context.Background(), issued.ID, "wrong"); err == nil {
		t.Fatal("wrong resume digest accepted")
	}
}

func TestLegacyTaskWriteIgnoreHasNoAcknowledgedConversion(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	issued, original := legacyUnknownModel(t, s, "ignore-task", false)
	audit, err := s.AuditLegacyModelInterruption(ctx, issued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER ignore_task_conversion BEFORE UPDATE ON tasks BEGIN SELECT RAISE(IGNORE); END;`); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ConvertLegacyModelInterruption(ctx, audit); err == nil || got.State != "pending" {
		t.Fatal("ignored task update acknowledged", got, err)
	}
	var raw []byte
	s.db.QueryRow("SELECT value FROM tasks WHERE id=?", issued.ID).Scan(&raw)
	if !bytes.Equal(raw, original) {
		t.Fatal("ignored update changed original")
	}
	var count int
	s.db.QueryRow("SELECT count(*) FROM events WHERE kind='task_legacy_model_review'").Scan(&count)
	if count != 0 {
		t.Fatal("ignored update wrote fake event")
	}
}

func TestLegacyUnknownArchiveIsNotRewrittenOrSilentlyRecovered(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	issued, _ := legacyUnknownModel(t, s, "bad-archive", true)
	audit, err := s.AuditLegacyModelInterruption(ctx, issued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ConvertLegacyModelInterruption(ctx, audit); err != nil {
		t.Fatal(err)
	}
	name, _ := s.legacyModelFile(issued.ID)
	path := filepath.Join(root, name)
	bad := []byte(`{"version":99,"unknown":"preserve"}`)
	if err = os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.Recover(ctx); err == nil {
		t.Fatal("unknown archive silently accepted")
	}
	if _, err = s.ResumeLegacyModelInterruption(ctx, issued.ID, audit.Summary().ArchiveSHA256); err == nil {
		t.Fatal("unknown archive adopted")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(after, bad) {
		t.Fatal("unknown archive overwritten")
	}
}

func TestLegacyConversionPreservesExactDynamicRequestNumbers(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	r := Request{ApplicationID: "core", SessionID: "synthetic", RequestID: "precise-legacy", Kind: "model", Capability: "chat", Prompt: "synthetic", Parameters: map[string]any{"id": json.Number("9007199254740993"), "whole": json.Number("1.0")}}
	task, _, err := s.AdmitResolved(ctx, r, r, json.RawMessage(`{"kind":"openai"}`))
	if err != nil {
		t.Fatal(err)
	}
	task, err = s.Transition(ctx, task.ID, "queued", func(v *Task) error { v.Status = "running"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Settle(ctx, task, protocol.TaskOutcome{Status: "interrupted", Error: &TaskError{Code: "execution_interrupted"}}); err != nil {
		t.Fatal(err)
	}
	audit, err := s.AuditLegacyModelInterruption(ctx, task.ID)
	if err != nil || !audit.Summary().Eligible {
		t.Fatal(audit.Summary(), err)
	}
	if _, err = s.ConvertLegacyModelInterruption(ctx, audit); err != nil {
		t.Fatal(err)
	}
	current, err := s.Task(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(current.Request.Parameters)
	if !bytes.Contains(raw, []byte("9007199254740993")) || !bytes.Contains(raw, []byte("1.0")) {
		t.Fatal("maintenance rounded request", string(raw))
	}
}
