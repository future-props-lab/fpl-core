package integrationrun

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
)

func TestKnownReconcileAfterConfigurationChangeDoesNotRemainUnknown(t *testing.T) {
	for _, action := range []string{"update", "delete"} {
		t.Run(action, func(t *testing.T) {
			m, tasks, repo, config, id, authority := fixture(t, "http://127.0.0.1:1/unused")
			history := &unavailableHistory{Repository: m.deps.Repository}
			history.fail.Store(true)
			m.deps.Repository = history
			var calls atomic.Int32
			m.deps.Preparer = prepareFunc(func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error) {
				return invokeFunc(func(context.Context, func(context.Context) error) (Observation, error) {
					calls.Add(1)
					return Observation{Dispatched: true, Complete: true, OK: true, Preview: "synthetic confirmed response"}, nil
				}), nil
			})
			r := request(id)
			r.Operation = "validate"
			task, handle, err := m.Start(context.Background(), authority, r)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err = handle.Wait(ctx); err == nil {
				t.Fatal("history fault not injected")
			}
			history.fail.Store(false)
			body := json.RawMessage(`{"expected_revision":0}`)
			if action == "update" {
				body = json.RawMessage(`{"name":"Changed","url":"http://127.0.0.1:1/unused","expected_revision":0}`)
			}
			if _, err = config.Mutate(ctx, "tool-apis", action, id, body); err != nil {
				t.Fatal(err)
			}
			if err = m.Reconcile(ctx, authority, task.ID); err != nil {
				t.Fatal(err)
			}
			stored, err := tasks.Task(ctx, task.ID)
			if err != nil || stored.Outcome == nil || stored.Outcome.Status != "failed" || calls.Load() != 1 {
				t.Fatal("known remote fact remained unknown or replayed", stored, calls.Load(), err)
			}
			stop, err := tasks.Coordinate(ctx, "core", "stop", "review-known-reconcile")
			if err != nil || len(stop.Blocked) != 0 {
				t.Fatal("known failed projection blocked stop", stop, err)
			}
			if action == "update" {
				current, err := repo.Record(ctx, "tool-apis", id)
				if err != nil || current["revision"] != int64(1) || current["name"] != "Changed" || current["status"] != "unchecked" {
					t.Fatal("old observation overwrote new config", current, err)
				}
			}
			if err = m.Close(); err != nil {
				t.Fatal("repaired local failure still broke lifecycle", err)
			}
		})
	}
}
