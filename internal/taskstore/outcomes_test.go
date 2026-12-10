package taskstore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func runningOutcomeTask(t *testing.T, s *Store) Task {
	t.Helper()
	ctx := context.Background()
	task, _, err := s.Admit(WithCredential(ctx, "synthetic-original-key"), request("outcome-once"), json.RawMessage(`{"api_key":"synthetic-private-connection"}`))
	if err != nil {
		t.Fatal(err)
	}
	task, err = s.Transition(ctx, task.ID, "queued", func(task *Task) error {
		task.Status = "running"
		task.ProviderTaskID = "synthetic-provider-receipt"
		task.ResultURL = "https://private.invalid/upstream-result"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return task
}
func outcomeEvents(t *testing.T, s *Store, id string) int {
	t.Helper()
	rows, err := s.Events(context.Background(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range rows {
		if event.Kind == "task_outcome" {
			count++
		}
	}
	return count
}
func TestLateOutcomePreservesCancellationReceiptPartialTextAndImmutableBinding(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	snapshot := runningOutcomeTask(t, s)
	if err := s.AppendText(ctx, snapshot.ID, "partial 中文"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, snapshot.ID, "running", func(t *Task) error {
		t.Status = "cancelled"
		t.Error = &TaskError{Code: "remote_result_unconfirmed", Message: "check original"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	outcome := protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{"receipt":"synthetic-final-receipt","integer":9007199254740993}`)}
	task, err := s.Settle(ctx, snapshot, outcome)
	if err != nil || task.Status != "cancelled" || task.Outcome == nil || task.Outcome.Status != "completed" || task.Text != "partial 中文" || task.Error.Code != "stopped_result_retained" {
		t.Fatal("late acknowledgement lost", err)
	}
	public, err := json.Marshal(task.Public())
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"synthetic-private-connection", "synthetic-original-key", "https://private.invalid/upstream-result"} {
		if strings.Contains(string(public), private) {
			t.Fatal("private execution material escaped")
		}
	}
	if !strings.Contains(string(public), "9007199254740993") || task.Public().CanResume {
		t.Fatal("known result lost precision or remained resumable")
	}
	if _, err := s.Settle(ctx, snapshot, outcome); err != nil {
		t.Fatal("same acknowledgement did not replay", err)
	}
	if count := outcomeEvents(t, s, task.ID); count != 1 {
		t.Fatal("duplicate outcome event", count)
	}
	conflict := outcome
	conflict.Result = json.RawMessage(`{"different":true}`)
	if _, err := s.Settle(ctx, snapshot, conflict); err == nil {
		t.Fatal("settled outcome overwritten")
	}
	if err := s.FlushOutcomes(ctx); err != nil {
		t.Fatal("rejected outcome poisoned recovery", err)
	}
	for _, mutate := range []func(*Task){
		func(t *Task) { t.CredentialID = "replacement-key" },
		func(t *Task) { t.ExecutionProtocol = 0 },
		func(t *Task) { t.Outcome.Result = json.RawMessage(`{"forged":true}`) },
	} {
		if _, err := s.Transition(ctx, task.ID, "cancelled", func(t *Task) error { mutate(t); return nil }); err == nil {
			t.Fatal("immutable execution material mutated")
		}
	}
	receipt, err := s.Coordinate(ctx, snapshot.Request.ApplicationID, "stop", "known-result-stop")
	if err != nil || len(receipt.Blocked) != 0 {
		t.Fatal("confirmed outcome remained unknown blocker", err)
	}
}

func TestOutcomeJournalRecoversSQLFailureAndCommitBeforeCleanupWithoutReplay(t *testing.T) {
	ctx := context.Background()
	s, root := testStore(t)
	snapshot := runningOutcomeTask(t, s)
	outcome := protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{"kept":"original-result"}`)}
	if _, err := s.db.Exec("CREATE TRIGGER reject_outcome BEFORE INSERT ON events WHEN NEW.kind='task_outcome' BEGIN SELECT RAISE(ABORT,'synthetic event failure'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Settle(ctx, snapshot, outcome); err == nil {
		t.Fatal("SQL failure hidden")
	}
	journal, err := s.outcomePath(snapshot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(journal); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private acknowledgement missing", err)
	}
	task, err := s.Task(ctx, snapshot.ID)
	if err != nil || task.Status != "running" || task.Outcome != nil || outcomeEvents(t, s, task.ID) != 0 {
		t.Fatal("partial SQL publication", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.Recover(ctx); err == nil {
		t.Fatal("unsettled delivery failure was ignored")
	}
	if _, err := reopened.db.Exec("DROP TRIGGER reject_outcome"); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Recover(ctx); err != nil {
		t.Fatal("durable acknowledgement recovery", err)
	}
	task, err = reopened.Task(ctx, snapshot.ID)
	if err != nil || task.Status != "completed" || task.Outcome == nil || string(task.Result) != string(outcome.Result) {
		t.Fatal("recovery interrupted a known completed task", err)
	}
	if _, err := os.Lstat(journal); !os.IsNotExist(err) {
		t.Fatal("delivered receipt not cleaned", err)
	}
	// Simulate a crash after database commit and before the receipt unlink.
	binding, err := outcomeBinding(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := privatefile.JSON(journal, outcomeReceipt{Schema: 1, TaskID: task.ID, Binding: binding, Outcome: *task.Outcome}); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if count := outcomeEvents(t, reopened, task.ID); count != 1 {
		t.Fatal("committed outcome applied twice", count)
	}
}

func TestOutcomeReceiptsRejectSubstitutionAndKeepUnknownResultsBlocked(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	snapshot := runningOutcomeTask(t, s)
	outcome := protocol.TaskOutcome{Status: "interrupted", Result: json.RawMessage(`{"partial":"kept"}`), Error: &protocol.TaskError{Code: "remote_unconfirmed", Message: "check original receipt"}}
	forged := snapshot
	forged.CredentialID = "other-owner-key"
	if _, err := s.Settle(ctx, forged, outcome); err == nil {
		t.Fatal("substituted authority accepted")
	}
	if err := s.FlushOutcomes(ctx); err != nil {
		t.Fatal("rejected substitution created poisoned receipt", err)
	}
	legacy := snapshot
	legacy.ExecutionProtocol = 0
	if _, err := s.Settle(ctx, legacy, outcome); err == nil {
		t.Fatal("legacy task accepted native acknowledgement")
	}
	task, err := s.Settle(ctx, snapshot, outcome)
	if err != nil || task.Status != "interrupted" || task.Outcome.Status != "interrupted" || string(task.Result) != string(outcome.Result) || !task.Public().CanResume {
		t.Fatal("partial unknown outcome lost", err)
	}
	stop, err := s.Coordinate(ctx, snapshot.Request.ApplicationID, "stop", "unknown-outcome-stop")
	if err != nil || len(stop.Blocked) != 1 {
		t.Fatal("unknown execution declared safe", err)
	}
}

func TestOutcomeRetainedInDatabaseWhenPrivateJournalCannotBeWritten(t *testing.T) {
	ctx := context.Background()
	s, root := testStore(t)
	snapshot := runningOutcomeTask(t, s)
	s.root = filepath.Join(root, "synthetic-unavailable-journal")
	outcome := protocol.TaskOutcome{Status: "failed", Error: &protocol.TaskError{Code: "provider_rejected", Message: "known rejection"}}
	task, err := s.Settle(ctx, snapshot, outcome)
	s.root = root
	if err != nil || task.Status != "failed" || task.Outcome == nil || task.Outcome.Status != "failed" {
		t.Fatal("SQL could retain result but journal error discarded it", err)
	}
}
