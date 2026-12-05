package execution

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestLateProviderSuccessAfterCancellationRetainsResultAndNeverReissues(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	d := &testDriver{execute: func(ctx context.Context, emit Emit) (json.RawMessage, error) {
		if err := emit("partial text"); err != nil {
			return nil, err
		}
		close(started)
		<-release
		return json.RawMessage(`{"receipt":"synthetic-paid-confirmation","integer":9007199254740993}`), nil
	}}
	b, input := brokerFixture(t, d)
	task, err := b.Submit(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := b.Cancel(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	task, err = b.Store.Task(context.Background(), task.ID)
	if err != nil || task.Status != "cancelled" || task.Text != "partial text" || task.Outcome == nil || task.Outcome.Status != "completed" || !json.Valid(task.Result) {
		t.Fatal("late paid receipt lost", err)
	}
	if replay, err := b.Submit(context.Background(), input); err != nil || replay.ID != task.ID {
		t.Fatal("cancelled receipt not found", err)
	}
	if d.calls.Load() != 1 {
		t.Fatal("cancelled paid call reissued", d.calls.Load())
	}
}

func TestKnownOutcomeSQLFailureRetriesOnlyLocalDelivery(t *testing.T) {
	d := &testDriver{execute: func(context.Context, Emit) (json.RawMessage, error) {
		return json.RawMessage(`{"receipt":"synthetic-confirmed-result"}`), nil
	}}
	b, input, root := brokerFixtureWithRoot(t, d)
	db, err := sqlite.Open(context.Background(), filepath.Join(root, "core.sqlite3"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TRIGGER reject_broker_outcome BEFORE INSERT ON events WHEN NEW.kind='task_outcome' BEGIN SELECT RAISE(ABORT,'synthetic outcome delivery failure'); END"); err != nil {
		t.Fatal(err)
	}
	task, err := b.Submit(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for b.PendingOutcomes() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if b.PendingOutcomes() != 1 || d.calls.Load() != 1 {
		t.Fatal("failed delivery did not retain acknowledgement")
	}
	if _, err := db.Exec("DROP TRIGGER reject_broker_outcome"); err != nil {
		t.Fatal(err)
	}
	task = awaitTerminal(t, b, task.ID)
	deadline = time.Now().Add(5 * time.Second)
	for b.PendingOutcomes() != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if task.Status != "completed" || task.Outcome == nil || task.Outcome.Status != "completed" || d.calls.Load() != 1 || b.PendingOutcomes() != 0 {
		t.Fatal("delivery retry reissued or lost original call")
	}
	rows, err := b.Store.Events(context.Background(), task.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	outcomes := 0
	for _, row := range rows {
		if row.Kind == "task_outcome" {
			outcomes++
		}
	}
	if outcomes != 1 {
		t.Fatal("duplicate acknowledgement events", outcomes)
	}
}
