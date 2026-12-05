package integrationrun

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
)

func TestProviderRevocationStopsOnlyLiveOwnedIntegration(t *testing.T) {
	m, tasks, _, _, id, authority := fixture(t, "http://127.0.0.1:1/unused")
	entered := make(chan struct{})
	m.deps.Preparer = prepareFunc(func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error) {
		return invokeFunc(func(ctx context.Context, _ func(context.Context) error) (Observation, error) {
			close(entered)
			<-ctx.Done()
			return Observation{Dispatched: true, Result: json.RawMessage(`{"actual_partial":true}`)}, ctx.Err()
		}), nil
	})
	task, h, err := m.Start(context.Background(), authority, request(id))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("driver not entered")
	}
	owned, err := m.CancelOwnedForRevocation(context.Background(), task.ID)
	if err != nil || !owned {
		t.Fatal(owned, err)
	}
	result := wait(t, h)
	if result.Task.Status != "cancelled" || result.Task.Outcome != nil || string(result.Task.Result) != `{"actual_partial":true}` {
		t.Fatal(result.Task)
	}
	if owned, err = m.CancelOwnedForRevocation(context.Background(), task.ID); err != nil || owned {
		t.Fatal("retired job re-adopted", owned, err)
	}
	// A matching persisted integration marker is insufficient to take over.
	binding := taskstore.IntegrationBinding{Version: 1, Kind: "tool_api", Operation: "call", ResourceID: id}
	connection, err := taskstore.NewIntegrationConnection(binding)
	if err != nil {
		t.Fatal(err)
	}
	imported, _, err := tasks.Admit(context.Background(), taskstore.Request{RequestID: "imported-revocation", ApplicationID: "core", Kind: "integration", Capability: "tools", ConnectionID: id, Model: "tool_api.call"}, connection)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(imported)
	if owned, err = m.CancelOwnedForRevocation(context.Background(), imported.ID); err != nil || owned {
		t.Fatal("imported marker supplied control power", owned, err)
	}
	current, err := tasks.Task(context.Background(), imported.ID)
	after, _ := json.Marshal(current)
	if err != nil || string(before) != string(after) {
		t.Fatal("unowned imported task was rewritten", err)
	}
}
