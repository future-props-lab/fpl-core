package execution

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestKnownOutcomeDeliveryDoesNotWaitForPrivateObservationStorage(t *testing.T) {
	b, input, root := brokerFixtureWithRoot(t, &testDriver{})
	task, _, err := b.Store.AdmitResolved(context.Background(), input, input, json.RawMessage(`{"kind":"openai"}`))
	if err != nil {
		t.Fatal(err)
	}
	task, err = b.Store.Transition(context.Background(), task.ID, "queued", func(task *taskstore.Task) error { task.Status = "running"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".model-observations-v1-"+task.ID+".json")
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	b.retainObservation(task, taskstore.ModelObservation{Private: json.RawMessage(`{"provider_task_id":"actual-observed"}`)})
	b.mu.Lock()
	row := b.pending[task.ID]
	row.Outcome = protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{"confirmed":9007199254740993}`)}
	row.Version++
	b.pending[task.ID] = row
	b.mu.Unlock()
	if err = b.retryOutcomes(context.Background()); err == nil {
		t.Fatal("private evidence failure was silently discarded")
	}
	current, err := b.Store.Task(context.Background(), task.ID)
	if err != nil || current.Outcome == nil || current.Outcome.Status != "completed" {
		t.Fatal("known acknowledgement was blocked by unrelated private journal failure", err)
	}
	if b.PendingOutcomes() != 1 {
		t.Fatal("failed private evidence was dropped")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = b.retryOutcomes(context.Background()); err != nil || b.PendingOutcomes() != 0 {
		t.Fatal("private evidence could not be delivered after repair", err)
	}
	evidence, err := b.Store.ModelEvidence(context.Background(), task.ID)
	if err != nil || len(evidence.Records()) != 1 {
		t.Fatal("confirmed task lost original private observation", err)
	}
}
