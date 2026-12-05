package execution

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestServiceStopChecksRetiredModelUncertaintyWithoutLiveWorker(t *testing.T) {
	d := &testDriver{execute: func(context.Context, Emit) (json.RawMessage, error) {
		return json.RawMessage(`{"partial":"observed"}`), &OutcomeError{Code: "unknown", Message: "response lost", Uncertain: true}
	}}
	b, r := brokerFixture(t, d)
	task, err := b.Submit(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	awaitTerminal(t, b, task.ID)
	deadline := time.After(3 * time.Second)
	for {
		b.mu.Lock()
		active := len(b.active)
		b.mu.Unlock()
		if active == 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("worker did not retire")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if blocks, err := b.PauseAdmission(context.Background()); err != nil || len(blocks) == 0 {
		t.Fatal("retired worker hid unknown model result", blocks, err)
	}
	if d.calls.Load() != 1 {
		t.Fatal("stop probe repeated model", d.calls.Load())
	}
}
