package integrationrun

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type unavailableHistory struct {
	Repository
	fail atomic.Bool
}

func (r *unavailableHistory) RecordValidation(ctx context.Context, fact integrations.ValidationFact) (protocol.IntegrationCheck, error) {
	if r.fail.Load() {
		return protocol.IntegrationCheck{}, fault.New(503, "synthetic_history_unavailable", "synthetic unavailable")
	}
	return r.Repository.RecordValidation(ctx, fact)
}

func TestValidationReconcileOnlyProjectsSavedKnownObservation(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, "private actual preview")
	}))
	defer server.Close()
	m, tasks, _, _, id, authority := fixture(t, server.URL)
	history := &unavailableHistory{Repository: m.deps.Repository}
	history.fail.Store(true)
	m.deps.Repository = history
	r := request(id)
	r.Operation = "validate"
	task, handle, err := m.Start(context.Background(), authority, r)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err = handle.Wait(ctx); err == nil {
		t.Fatal("history storage failure acknowledged")
	}
	before, err := tasks.Task(ctx, task.ID)
	if err != nil || before.Outcome != nil || before.Status != "interrupted" {
		t.Fatal(before, err)
	}
	history.fail.Store(false)
	if err = m.Reconcile(ctx, authority, task.ID); err != nil {
		t.Fatal(err)
	}
	if err = m.Reconcile(ctx, authority, task.ID); err != nil {
		t.Fatal("known reconciliation not idempotent", err)
	}
	current, err := m.Task(ctx, authority, task.ID)
	if err != nil || current.Outcome == nil || current.Outcome.Status != "completed" || calls.Load() != 1 {
		t.Fatal("reconciliation reissued or lost actual result", current, calls.Load(), err)
	}
	raw, _ := json.Marshal(current)
	if strings.Contains(string(raw), "private actual preview") {
		t.Fatal("private validation preview leaked into task history", string(raw))
	}
	if _, err = m.Events(ctx, authority, task.ID, 0); err != nil {
		t.Fatal(err)
	}
	attempts, err := tasks.IntegrationValidationAttempts(ctx, 0)
	if err != nil || len(attempts.Items) != 0 {
		t.Fatal("known receipt still listed as unknown", attempts, err)
	}
	if err = m.Close(); err != nil {
		t.Fatal("reconciled storage failure persisted in lifecycle", err)
	}
}

func TestUnknownValidationReconcilePreservesPartialAndNeverInventsFinalReceipt(t *testing.T) {
	m, tasks, _, _, id, authority := fixture(t, "http://127.0.0.1:1/unused")
	var calls atomic.Int32
	m.deps.Preparer = prepareFunc(func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error) {
		return invokeFunc(func(context.Context, func(context.Context) error) (Observation, error) {
			calls.Add(1)
			return Observation{Dispatched: true, Preview: "private actual partial"}, nil
		}), nil
	})
	r := request(id)
	r.Operation = "validate"
	task, handle, err := m.Start(context.Background(), authority, r)
	if err != nil {
		t.Fatal(err)
	}
	_ = wait(t, handle)
	if err = m.Reconcile(context.Background(), authority, task.ID); err == nil {
		t.Fatal("unknown external validation acknowledged as done")
	}
	read, err := tasks.Task(context.Background(), task.ID)
	if err != nil || read.Outcome != nil || read.Status != "interrupted" || calls.Load() != 1 {
		t.Fatal("unknown validation got a final receipt or replay", read, calls.Load(), err)
	}
	evidence, err := tasks.IntegrationReport(context.Background(), task.ID)
	if err != nil || !strings.Contains(string(evidence.Value), "private actual partial") {
		t.Fatal("private partial lost", err)
	}
	// A separately confirmed final acknowledgement remains deliverable. The
	// public reconciliation route cannot create one from this unknown report.
	if _, err = tasks.SettleIntegrationReport(context.Background(), evidence, protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{"summary":"synthetic separately confirmed final receipt"}`)}); err != nil {
		t.Fatal("unknown temporary fact locked out a genuine final acknowledgement", err)
	}
}
