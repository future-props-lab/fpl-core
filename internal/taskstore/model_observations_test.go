package taskstore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func issuedObservedModel(t *testing.T, s *Store, id string) Task {
	t.Helper()
	task := queuedModel(t, s, id)
	task, err := s.Transition(context.Background(), task.ID, "queued", func(task *Task) error { task.Status = "running"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func TestUnknownModelObservationRetainsExactEvidenceAndAcceptsLaterFinal(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	task := issuedObservedModel(t, s, "observed")
	private := json.RawMessage(`{"provider_task_id":"private-id","result_url":"https://private.invalid/media","id":9007199254740993,"whole":1.0}`)
	partial := json.RawMessage(`{"partial":9007199254740993,"whole":1.0}`)
	observation := ModelObservation{Private: private, Partial: partial, Problem: &TaskError{Code: "unknown", Message: "unknown"}, Interrupted: true}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := s.ObserveModel(ctx, task, observation); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	current, err := s.Task(ctx, task.ID)
	if err != nil || current.Status != "interrupted" || current.Outcome != nil || string(current.Result) != string(partial) {
		t.Fatal("unknown locked final outcome", current.Status, err)
	}
	evidence, err := s.ModelEvidence(ctx, task.ID)
	if err != nil || len(evidence.Records()) != 1 || string(evidence.Records()[0].Private) != string(private) {
		t.Fatal("exact observation or deduplication lost", err)
	}
	if raw, err := json.Marshal(evidence); err == nil || len(raw) > 0 {
		t.Fatal("private evidence serialized")
	}
	if strings.Contains(fmt.Sprintf("%+v %#v %s", evidence, observation, observation), "private-id") {
		t.Fatal("private evidence formatted")
	}
	public, _ := json.Marshal(current.Public())
	if strings.Contains(string(public), "private-id") || strings.Contains(string(public), "private.invalid") {
		t.Fatal("private observation escaped public task")
	}
	// Returned evidence is a copy, not a mutable journal or execution authority.
	changed := evidence.Records()
	changed[0].Private[0] = '!'
	changed[0].Problem.Code = "changed"
	if string(evidence.Records()[0].Private) != string(private) || evidence.Records()[0].Problem.Code != "unknown" {
		t.Fatal("evidence alias mutated journal")
	}
	final := protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{"confirmed":9007199254740993,"whole":1.0}`)}
	settled, err := s.Settle(ctx, task, final)
	if err != nil || settled.Outcome == nil || settled.Outcome.Status != "completed" {
		t.Fatal("later real acknowledgement blocked", err)
	}
	if err = s.FlushModelObservations(ctx); err != nil {
		t.Fatal(err)
	}
	current, _ = s.Task(ctx, task.ID)
	if string(current.Result) != string(final.Result) {
		t.Fatal("unknown overwrote known result")
	}
	if blocks, err := s.ControllerBlockers(ctx); err != nil || len(blocks) != 0 {
		t.Fatal("known outcome still blocked", blocks, err)
	}
}

func TestModelObservationSurvivesSQLFailureAndRestartWithoutReissue(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	task := issuedObservedModel(t, s, "outage")
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	observation := ModelObservation{Private: json.RawMessage(`{"provider_task_id":"retained"}`), Partial: json.RawMessage(`{"value":1.0}`), Problem: &TaskError{Code: "unknown", Message: "unknown"}, Interrupted: true}
	if _, err := s.ObserveModel(ctx, task, observation); err == nil {
		t.Fatal("SQL outage acknowledged")
	}
	path, _ := s.modelObservationsPath(task.ID)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("evidence not retained privately", err)
	}
	_ = s.lock.Close()
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = reopened.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	current, err := reopened.Task(ctx, task.ID)
	if err != nil || current.Outcome != nil || current.Status != "interrupted" || string(current.Result) != `{"value":1.0}` {
		t.Fatal("recovery lost unknown", err)
	}
	if _, err = reopened.Transition(ctx, task.ID, "interrupted", func(task *Task) error { task.Status = "queued"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.Transition(ctx, task.ID, "queued", func(task *Task) error { task.Status = "running"; return nil }); err == nil {
		t.Fatal("recovery granted second issue")
	}
	if _, err = reopened.Settle(ctx, task, protocol.TaskOutcome{Status: "failed", Error: &TaskError{Code: "confirmed", Message: "actual later confirmation"}}); err == nil {
		t.Fatal("manually queued issued task accepted an invalid status")
	}
}

func TestModelObservationRejectsForeignAndMalformedFilesAndKeepsCancelledState(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	task := issuedObservedModel(t, s, "cancelled-observation")
	if _, err := s.CancelModelTask(ctx, task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	obs := ModelObservation{Partial: json.RawMessage(`{"partial":true}`), Problem: &TaskError{Code: "unknown", Message: "unknown"}, Interrupted: true}
	current, err := s.ObserveModel(ctx, task, obs)
	if err != nil || current.Status != "cancelled" || current.Outcome != nil {
		t.Fatal("unknown erased cancel", err)
	}
	foreign := issuedObservedModel(t, s, "foreign")
	foreign.ID = task.ID
	if _, err = s.ObserveModel(ctx, foreign, obs); err == nil {
		t.Fatal("foreign binding accepted")
	}
	path, _ := s.modelObservationsPath(task.ID)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(`{"version":9}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ObserveModel(ctx, task, obs); err == nil {
		t.Fatal("unknown schema overwritten")
	}
	retained, _ := os.ReadFile(path)
	if string(retained) != `{"version":9}` {
		t.Fatal("malformed evidence altered")
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "foreign")
	if err = os.WriteFile(outside, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ObserveModel(ctx, task, obs); err == nil {
		t.Fatal("symlink evidence accepted")
	}
	retained, _ = os.ReadFile(outside)
	if string(retained) != "unchanged" {
		t.Fatal("outside file overwritten")
	}
}
