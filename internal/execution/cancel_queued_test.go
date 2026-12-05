package execution

import (
	"context"
	"encoding/json"
	"testing"
)

func TestQueueOnlyCancelDoesNotStartOrCancelAnIssuedDriver(t *testing.T) {
	d := &testDriver{execute: func(context.Context, Emit) (json.RawMessage, error) { t.Error("queued task executed"); return nil, nil }}
	b, q := brokerFixture(t, d)
	queued, _, err := b.Store.Admit(context.Background(), q, json.RawMessage(`{"kind":"openai"}`))
	if err != nil {
		t.Fatal(err)
	}
	done, err := b.CancelQueued(context.Background(), queued.ID)
	if err != nil || done.Status != "cancelled" || d.calls.Load() != 0 {
		t.Fatal(done.Status, err)
	}
	if _, err := b.CancelQueued(context.Background(), queued.ID); err == nil {
		t.Fatal("terminal task accepted as queue cancellation")
	}

	started, release := make(chan struct{}), make(chan struct{})
	driver := &testDriver{execute: func(ctx context.Context, _ Emit) (json.RawMessage, error) {
		close(started)
		select {
		case <-release:
			return json.RawMessage(`{}`), nil
		case <-ctx.Done():
			t.Error("queue-only cancellation interrupted issued work")
			return nil, ctx.Err()
		}
	}}
	active, input := brokerFixture(t, driver)
	task, err := active.Submit(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := active.CancelQueued(context.Background(), task.ID); err == nil {
		t.Fatal("issued task cancelled through queue-only API")
	}
	close(release)
	if done := awaitTerminal(t, active, task.ID); done.Status != "completed" || driver.calls.Load() != 1 {
		t.Fatal(done.Status)
	}
}
