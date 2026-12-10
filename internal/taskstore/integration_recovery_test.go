package taskstore

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestIntegrationEvidenceSurvivesRestartWithoutReacquiringExecution(t *testing.T) {
	s, root := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	request, binding := integrationRequest("restart")
	_, owner, err := s.BeginIntegration(ctx, request, binding)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owner.Issue(ctx); err != nil {
		t.Fatal(err)
	}
	report := json.RawMessage(`{"response":{"id":9007199254740993},"known":true}`)
	if err = owner.Observe(ctx, report); err != nil {
		t.Fatal(err)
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
	fact, err := reopened.IntegrationReport(ctx, owner.ID())
	if err != nil || fact.Phase != "observed" || !fact.Issued || string(fact.Value) != string(report) || fact.Task.Status != "interrupted" {
		t.Fatal("recovery evidence changed", err)
	}
	if raw, err := json.Marshal(fact); err == nil || len(raw) > 0 {
		t.Fatal("private recovery evidence serialized")
	}
	if _, next, err := reopened.BeginIntegration(ctx, request, binding); err != nil || next != nil {
		t.Fatal("restart reacquired execution", err)
	}
	if err = reopened.AcknowledgeIntegration(ctx, owner.ID()); err == nil {
		t.Fatal("unknown result was released without a known receipt")
	}
}

func TestIntegrationAcknowledgementUsesFilesystemFallbackWhenDatabaseFails(t *testing.T) {
	s, root := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	request, binding := integrationRequest("storage-failure")
	_, owner, err := s.BeginIntegration(ctx, request, binding)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owner.Issue(ctx); err != nil {
		t.Fatal(err)
	}
	// Fail only SQLite; this process still holds the worker lock and owns the
	// live attempt, so it may retain the actual acknowledgement privately.
	if err = s.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = owner.Observe(ctx, json.RawMessage(`{"actual":"kept"}`)); err == nil {
		t.Fatal("closed database accepted report")
	}
	actual := json.RawMessage(`{"actual":"kept","id":9007199254740993}`)
	if _, err = owner.Settle(ctx, protocol.TaskOutcome{Status: "completed", Result: actual}); err == nil {
		t.Fatal("undelivered database outcome was acknowledged")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = reopened.FlushOutcomes(ctx); err != nil {
		t.Fatal(err)
	}
	task, err := reopened.Task(ctx, owner.ID())
	if err != nil || task.Status != "completed" || task.Outcome == nil || string(task.Result) != string(actual) {
		t.Fatal("actual result was lost", task.Status, err)
	}
	if err = reopened.AcknowledgeIntegration(ctx, owner.ID()); err != nil {
		t.Fatal(err)
	}
	fact, err := reopened.IntegrationReport(ctx, owner.ID())
	if err != nil || fact.Phase != "settled" {
		t.Fatal("delivered recovery did not close private journal", err)
	}
}
