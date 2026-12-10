package taskstore

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"testing"
)

func queuedModel(t *testing.T, s *Store, id string) Task {
	t.Helper()
	r := Request{ApplicationID: "core", SessionID: "synthetic-model-session", RequestID: id, Kind: "model", Capability: "chat", Prompt: "synthetic"}
	task, _, err := s.AdmitResolved(context.Background(), r, r, json.RawMessage(`{"kind":"openai"}`))
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func TestModelStopRetainsIssuedUncertaintyAndAcceptsOnlyBoundUnissuedCancellation(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	queued := queuedModel(t, s, "never-issued")
	if _, err := s.CancelModelTask(ctx, queued.ID, "queued"); err != nil {
		t.Fatal(err)
	}
	if blocks, err := s.ControllerBlockers(ctx); err != nil || len(blocks) != 0 {
		t.Fatal("proved no-I/O cancellation blocked", blocks, err)
	}
	issued := queuedModel(t, s, "already-issued")
	running, err := s.Transition(ctx, issued.ID, "queued", func(v *Task) error { v.Status = "running"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CancelModelTask(ctx, issued.ID, "running"); err != nil {
		t.Fatal(err)
	}
	if blocks, err := s.ControllerBlockers(ctx); err != nil || len(blocks) != 1 || blocks[0].ID != issued.ID {
		t.Fatal("issued cancellation erased uncertainty", blocks, err)
	}
	if _, err = s.Settle(ctx, running, protocol.TaskOutcome{Status: "interrupted", Error: &TaskError{Code: "unknown", Message: "actual outcome not confirmed"}}); err != nil {
		t.Fatal(err)
	}
	if blocks, err := s.ControllerBlockers(ctx); err != nil || len(blocks) != 1 {
		t.Fatal("interrupted acknowledgement looked final", blocks, err)
	}
	next := queuedModel(t, s, "coordinate-never-issued")
	if _, err = s.Coordinate(ctx, "core", "stop", "synthetic-stop"); err != nil {
		t.Fatal(err)
	}
	value, err := s.Task(ctx, next.ID)
	if err != nil || !modelCancelledBeforeIssue(value) {
		t.Fatal("coordinator lost same-transaction no-I/O proof", err)
	}
}

func TestUnissuedCancellationProofCannotSurviveAnotherIssueOrFailedWrite(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	task := queuedModel(t, s, "cancel-proof")
	if _, err := s.CancelModelTask(ctx, task.ID, "queued"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, task.ID, "cancelled", func(v *Task) error { v.Status = "queued"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, task.ID, "queued", func(v *Task) error { v.Status = "running"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CancelModelTask(ctx, task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	value, _ := s.Task(ctx, task.ID)
	if modelCancelledBeforeIssue(value) || len(value.extra[modelUnissuedCancellation]) != 0 {
		t.Fatal("old no-I/O proof survived issuance")
	}
	if _, err := s.Transition(ctx, task.ID, "cancelled", func(v *Task) error { v.Status = "queued"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, task.ID, "queued", func(v *Task) error { v.Status = "running"; return nil }); err == nil {
		t.Fatal("old issued task obtained a second claim")
	}
	if _, err := s.CancelModelTask(ctx, task.ID, "queued"); err != nil {
		t.Fatal(err)
	}
	value, _ = s.Task(ctx, task.ID)
	if modelCancelledBeforeIssue(value) {
		t.Fatal("issued task reminted an unissued proof")
	}
	queued := queuedModel(t, s, "ignored-cancel")
	if _, err := s.db.Exec(`CREATE TRIGGER ignore_model_cancel BEFORE UPDATE ON tasks BEGIN SELECT RAISE(IGNORE); END;`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CancelModelTask(ctx, queued.ID, "queued"); err == nil {
		t.Fatal("ignored cancellation returned proof")
	}
	value, _ = s.Task(ctx, queued.ID)
	if value.Status != "queued" || len(value.extra[modelUnissuedCancellation]) != 0 {
		t.Fatal("failed write leaked cancellation proof")
	}
}

func TestQueuedHistoricalEvidenceCannotBeIssuedOrCancelledAsUnsent(t *testing.T) {
	mutations := []func(*Task){
		func(task *Task) { task.ProviderTaskID = "prior-provider-id" },
		func(task *Task) { task.ResultURL = "https://private.invalid/prior" },
		func(task *Task) { task.Text = "prior partial" },
		func(task *Task) { task.Result = json.RawMessage(`{"prior":1.0}`) },
		func(task *Task) { task.Progress = 30 },
		func(task *Task) { task.Error = &TaskError{Code: "unknown", Message: "unknown"} },
	}
	for index, mutate := range mutations {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			task := queuedModel(t, s, "old-queued")
			if _, err := s.Transition(ctx, task.ID, "queued", func(task *Task) error { mutate(task); return nil }); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Transition(ctx, task.ID, "queued", func(task *Task) error { task.Status = "running"; return nil }); err == nil {
				t.Fatal("historical evidence obtained new issue claim")
			}
			receipt, err := s.Coordinate(ctx, "core", "stop", "historical-stop")
			if err != nil || len(receipt.Blocked) == 0 {
				t.Fatal("historical evidence was called never-issued", receipt, err)
			}
		})
	}
}
