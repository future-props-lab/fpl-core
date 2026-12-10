package taskstore

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestConfirmedRecoverableOutcomesBecomeTerminalWithoutOverridingCancellation(t *testing.T) {
	for _, prior := range []string{"recoverable", "cancelled", "interrupted"} {
		for _, final := range []string{"completed", "failed"} {
			t.Run(prior+"/"+final, func(t *testing.T) {
				s, _ := testStore(t)
				ctx := context.Background()
				issued := runningOutcomeTask(t, s)
				if _, err := s.Transition(ctx, issued.ID, "running", func(task *Task) error { task.Status = prior; return nil }); err != nil {
					t.Fatal(err)
				}
				outcome := protocol.TaskOutcome{Status: final, Result: json.RawMessage(`{"actual":9007199254740993}`)}
				if final == "failed" {
					outcome.Error = &TaskError{Code: "confirmed_failure", Message: "actual final acknowledgement"}
				}
				got, err := s.Settle(ctx, issued, outcome)
				if err != nil {
					t.Fatal(err)
				}
				expected := prior
				if prior == "recoverable" {
					expected = final
				}
				if got.Status != expected || got.Outcome == nil || got.Outcome.Status != final || !Terminal(got.Status) {
					t.Fatal("confirmed outcome stranded an active task or erased cancellation", got.Status)
				}
			})
		}
	}
}
