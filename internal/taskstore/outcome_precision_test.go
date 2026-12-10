package taskstore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func preciseOutcomeTask(t *testing.T, s *Store) Task {
	t.Helper()
	ctx := context.Background()
	r := request("precise-outcome")
	r.Parameters = map[string]any{"id": json.Number("9007199254740993"), "whole": json.Number("1.0")}
	task, _, err := s.Admit(WithCredential(ctx, "owned-key"), r, json.RawMessage(`{"kind":"synthetic"}`))
	if err != nil {
		t.Fatal(err)
	}
	task, err = s.Transition(ctx, task.ID, "queued", func(t *Task) error { t.Status = "running"; t.ProviderTaskID = "private-provider"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	return task
}
func TestNewOutcomeReceiptBindsExactNumbersAndRecoversWithoutReplay(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	task := preciseOutcomeTask(t, s)
	if _, err := s.db.Exec(`CREATE TRIGGER hold_precise_outcome BEFORE INSERT ON events WHEN NEW.kind='task_outcome' BEGIN SELECT RAISE(ABORT,'hold'); END`); err != nil {
		t.Fatal(err)
	}
	outcome := protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{"exact":9007199254740993}`)}
	if _, err := s.Settle(ctx, task, outcome); err == nil {
		t.Fatal("SQL outcome failure hidden")
	}
	path, _ := s.outcomePath(task.ID)
	receipt, err := readOutcome(path)
	if err != nil || receipt.Schema != 2 {
		t.Fatal(receipt, err)
	}
	binding, _ := outcomeBinding(task)
	if receipt.Binding != binding {
		t.Fatal("new receipt used rounded binding")
	}
	if _, err := s.db.Exec(`DROP TRIGGER hold_precise_outcome`); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushOutcomes(ctx); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.Task(ctx, task.ID)
	if err != nil || loaded.Status != "completed" || string(loaded.Result) != string(outcome.Result) || loaded.Outcome == nil {
		t.Fatal("confirmed exact result lost", loaded.Status, err)
	}
	parameters, _ := json.Marshal(loaded.Request.Parameters)
	if !strings.Contains(string(parameters), `9007199254740993`) || !strings.Contains(string(parameters), `1.0`) {
		t.Fatal(string(parameters))
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("delivered new receipt retained", err)
	}
}
func TestOldExactOutcomeRemainsDeliverableButRoundedCollisionRequiresReview(t *testing.T) {
	for _, mode := range []string{"exact-schema1", "rounded-schema1", "forged-schema2"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			task := preciseOutcomeTask(t, s)
			path, _ := s.outcomePath(task.ID)
			binding, _ := outcomeBinding(task)
			schema := 1
			if mode != "exact-schema1" {
				binding, _ = legacyOutcomeBinding(task)
			}
			if mode == "forged-schema2" {
				schema = 2
			}
			receipt := outcomeReceipt{Schema: schema, TaskID: task.ID, Binding: binding, Outcome: protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{"confirmed":"keep-private-original"}`), RecordedAt: 1}}
			if err := privatefile.JSON(path, receipt); err != nil {
				t.Fatal(err)
			}
			original, _ := os.ReadFile(path)
			err := s.FlushOutcomes(ctx)
			if mode == "forged-schema2" {
				var problem *fault.Error
				if !errors.As(err, &problem) || problem.Code != "outcome_binding_conflict" {
					t.Fatal("new schema borrowed rounded compatibility", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := s.Task(ctx, task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "exact-schema1" {
				if loaded.Status != "completed" || loaded.Outcome == nil || string(loaded.Result) != string(receipt.Outcome.Result) {
					t.Fatal("old exact confirmation dropped", loaded.Status)
				}
				return
			}
			if loaded.Status != "recoverable" || loaded.Outcome != nil || loaded.Error == nil || loaded.Error.Code != outcomePrecisionCode || loaded.Public().CanResume {
				t.Fatal("rounded confirmation became exact success/resumable", loaded.Status, loaded.Error)
			}
			kept, _ := os.ReadFile(path)
			if string(kept) != string(original) {
				t.Fatal("ambiguous accepted receipt was rewritten/deleted")
			}
			params, _ := json.Marshal(loaded.Request.Parameters)
			if !strings.Contains(string(params), `9007199254740993`) || !strings.Contains(string(params), `1.0`) {
				t.Fatal("review rewrote original input", string(params))
			}
			if err = s.FlushOutcomes(ctx); err != nil {
				t.Fatal(err)
			}
			events, err := s.Events(ctx, task.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			reviews := 0
			for _, event := range events {
				if event.Kind == "task_outcome_review" {
					reviews++
				}
				if strings.Contains(string(event.Value), "keep-private-original") {
					t.Fatal("private ambiguous result published as public event")
				}
			}
			if reviews != 1 {
				t.Fatal("review event duplicated", reviews)
			}
			public, _ := json.Marshal(loaded.Public())
			if strings.Contains(string(public), outcomePrecisionKey) || strings.Contains(string(public), "keep-private-original") {
				t.Fatal("private review payload escaped")
			}
			replay, created, err := s.Admit(ctx, task.Request, task.Connection)
			if err != nil || created || replay.ID != task.ID {
				t.Fatal("review admitted new execution", created, err)
			}
			if _, err = s.Settle(ctx, task, receipt.Outcome); err == nil {
				t.Fatal("direct settle silently promoted rounded receipt")
			}
			kept, _ = os.ReadFile(path)
			if string(kept) != string(original) {
				t.Fatal("direct settle discarded old confirmation")
			}
		})
	}
}

func TestOutcomeIgnoredSQLNeverAcknowledgesOrDeletesAcceptedReceipt(t *testing.T) {
	for _, statement := range []string{
		`CREATE TRIGGER ignore_outcome BEFORE UPDATE ON tasks BEGIN SELECT RAISE(IGNORE); END`,
		`CREATE TRIGGER ignore_outcome BEFORE INSERT ON events WHEN NEW.kind='task_status' BEGIN SELECT RAISE(IGNORE); END`,
		`CREATE TRIGGER ignore_outcome BEFORE INSERT ON events WHEN NEW.kind='task_outcome' BEGIN SELECT RAISE(IGNORE); END`,
	} {
		t.Run(statement, func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			task := preciseOutcomeTask(t, s)
			if _, err := s.db.Exec(statement); err != nil {
				t.Fatal(err)
			}
			outcome := protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{"accepted":"keep"}`)}
			if _, err := s.Settle(ctx, task, outcome); err == nil {
				t.Fatal("ignored SQL was acknowledged")
			}
			current, err := s.Task(ctx, task.ID)
			if err != nil || current.Status != "running" || current.Outcome != nil {
				t.Fatal("ignored SQL partially published outcome", current.Status, err)
			}
			path, _ := s.outcomePath(task.ID)
			receipt, err := readOutcome(path)
			if err != nil || receipt.Schema != 2 || string(receipt.Outcome.Result) != string(outcome.Result) {
				t.Fatal("known result was discarded", receipt, err)
			}
			if _, err = s.db.Exec(`DROP TRIGGER ignore_outcome`); err != nil {
				t.Fatal(err)
			}
			if err = s.FlushOutcomes(ctx); err != nil {
				t.Fatal(err)
			}
			current, err = s.Task(ctx, task.ID)
			if err != nil || current.Status != "completed" || outcomeEvents(t, s, task.ID) != 1 {
				t.Fatal("retained result not delivered once", current.Status, err)
			}
		})
	}
}
func TestLegacyPrecisionReviewSurvivesRestartAndKeepsConfirmedFile(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	task := preciseOutcomeTask(t, s)
	path, _ := s.outcomePath(task.ID)
	binding, _ := legacyOutcomeBinding(task)
	receipt := outcomeReceipt{Schema: 1, TaskID: task.ID, Binding: binding, Outcome: protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{"original":"private-result"}`), RecordedAt: 1}}
	if err := privatefile.JSON(path, receipt); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushOutcomes(ctx); err != nil {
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
	if err = reopened.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	loaded, err := reopened.Task(ctx, task.ID)
	if err != nil || loaded.Status != "recoverable" || loaded.Public().CanResume || loaded.Outcome != nil {
		t.Fatal("restart lost precision review", loaded.Status, err)
	}
	kept, err := readOutcome(path)
	if err != nil || !equalOutcome(kept.Outcome, receipt.Outcome) {
		t.Fatal("restart lost accepted old confirmation", kept, err)
	}
	if count := outcomeEvents(t, reopened, task.ID); count != 0 {
		t.Fatal("ambiguous result was published as exact", count)
	}
}
