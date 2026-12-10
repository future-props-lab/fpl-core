package execution

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type observedTestDriver struct {
	testDriver
	observed func(context.Context, func(taskstore.ModelObservation) error) (json.RawMessage, error)
}

func (d *observedTestDriver) ExecuteObserved(ctx context.Context, _ protocol.Execution, _ catalog.Connection, _ Emit, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	d.calls.Add(1)
	return d.observed(ctx, observe)
}

func TestObservedDriverRetainsPrivateReceiptBeforeContinuingAndCanSettleLater(t *testing.T) {
	d := &observedTestDriver{}
	d.observed = func(ctx context.Context, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
		authority, ok := CurrentModelAuthority(ctx)
		if !ok || authority.TaskID() == "" || authority.Check(ctx) != nil {
			return nil, errors.New("missing live model authority")
		}
		if _, err := json.Marshal(authority); err == nil {
			return nil, errors.New("model authority serialized")
		}
		if err := observe(taskstore.ModelObservation{Private: json.RawMessage(`{"prepared":{"seed":9007199254740993}}`)}); err != nil {
			return nil, err
		}
		if err := observe(taskstore.ModelObservation{Private: json.RawMessage(`{"provider_task_id":"private-test-id"}`)}); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"partial":1.0}`), &OutcomeError{Code: "unknown", Message: "unknown", Uncertain: true}
	}
	b, input := brokerFixture(t, d)
	task, err := b.Submit(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	current := awaitTerminal(t, b, task.ID)
	if current.Outcome != nil || current.Status != "interrupted" {
		t.Fatal("observation blocked eventual confirmation", current.Status)
	}
	evidence, err := b.Store.ModelEvidence(context.Background(), task.ID)
	if err != nil || len(evidence.Records()) != 3 {
		t.Fatal("ordered observations lost", err)
	}
	if _, err = b.Submit(context.Background(), input); err != nil || d.calls.Load() != 1 {
		t.Fatal("observation replayed a model", err)
	}
	// Only an independently confirmed final receipt can clear the stop blocker.
	issued := task
	issued.Status = "running"
	if _, err = b.Store.Settle(context.Background(), issued, protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{"confirmed":true}`)}); err != nil {
		t.Fatal(err)
	}
	if blocks, err := b.PauseAdmission(context.Background()); err != nil || len(blocks) != 0 {
		t.Fatal("confirmed outcome remained blocked", blocks, err)
	}
}

func TestFailedObservationRetentionStopsDriverAndMemoryEvidenceRetries(t *testing.T) {
	d := &observedTestDriver{}
	var root string
	var b *Broker
	continued := false
	observed := make(chan struct{})
	d.observed = func(ctx context.Context, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
		defer close(observed)
		// A non-file destination prevents journaling without affecting SQLite.
		entries, err := b.Store.Tasks(context.Background(), true)
		if err != nil {
			return nil, err
		}
		if len(entries) != 1 {
			return nil, errors.New("unexpected fixture tasks")
		}
		path := filepath.Join(root, ".model-observations-v1-"+entries[0].ID+".json")
		if err = os.Mkdir(path, 0700); err != nil {
			return nil, err
		}
		err = observe(taskstore.ModelObservation{Private: json.RawMessage(`{"provider_task_id":"known-before-storage-failure"}`)})
		if err == nil {
			continued = true
			return nil, errors.New("unexpected journal acknowledgement")
		}
		return nil, err
	}
	var input protocol.Execution
	b, input, root = brokerFixtureWithRoot(t, d)
	task, err := b.Submit(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-observed:
	case <-time.After(5 * time.Second):
		t.Fatal("driver did not observe fixture task")
	}
	// Close joins the worker and makes the pending evidence stable for repair.
	if err = b.Close(); err == nil {
		t.Fatal("unretained evidence was acknowledged")
	}
	if continued || b.PendingOutcomes() == 0 {
		t.Fatal("journal failure allowed continuation or lost pending evidence")
	}
	path := filepath.Join(root, ".model-observations-v1-"+task.ID+".json")
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = b.retryOutcomes(context.Background()); err != nil {
		t.Fatal(err)
	}
	evidence, err := b.Store.ModelEvidence(context.Background(), task.ID)
	if err != nil || len(evidence.Records()) < 1 || string(evidence.Records()[0].Private) != `{"provider_task_id":"known-before-storage-failure"}` {
		t.Fatal("private evidence was discarded on failed storage", err)
	}
	if d.calls.Load() != 1 {
		t.Fatal("repair replayed external call")
	}
}
