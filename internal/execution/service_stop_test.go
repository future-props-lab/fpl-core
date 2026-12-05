package execution

import (
	"context"
	"encoding/json"
	"testing"

	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestServiceStopFencesAdmissionWithoutCancellingWorkers(t *testing.T) {
	ctx := context.Background()
	started := make(chan struct{})
	release := make(chan struct{})
	d := &testDriver{execute: func(ctx context.Context, _ Emit) (json.RawMessage, error) {
		close(started)
		select {
		case <-release:
			return json.RawMessage(`{}`), nil
		case <-ctx.Done():
			t.Error("stop probe cancelled existing work")
			return nil, ctx.Err()
		}
	}}
	b, r := brokerFixture(t, d)
	if blocks, err := b.PauseAdmission(ctx); err != nil || len(blocks) != 0 {
		t.Fatal(blocks, err)
	}
	if _, err := b.Submit(ctx, r); err == nil {
		t.Fatal("paused service admitted work")
	}
	if d.calls.Load() != 0 {
		t.Fatal("paused service called driver")
	}
	if err := b.ResumeAdmission(ctx); err != nil {
		t.Fatal(err)
	}
	task, err := b.Submit(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	blocks, err := b.PauseAdmission(ctx)
	if err != nil || len(blocks) == 0 {
		t.Fatal(blocks, err)
	}
	r.RequestID = "another"
	_, err = b.Submit(ctx, r)
	var f *fault.Error
	if !errors.As(err, &f) || f.Code != "worker_stopped" {
		t.Fatal(err)
	}
	if err = b.ResumeAdmission(ctx); err != nil {
		t.Fatal(err)
	}
	close(release)
	if done := awaitTerminal(t, b, task.ID); done.Status != "completed" || d.calls.Load() != 1 {
		t.Fatal(done.Status, d.calls.Load())
	}
}
