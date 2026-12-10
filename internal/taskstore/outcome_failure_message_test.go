package taskstore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestStoppedLocalFailureKeepsActualOutcomeWithoutClaimingRemoteRejection(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	task := preciseOutcomeTask(t, s)
	if _, err := s.Transition(ctx, task.ID, "running", func(t *Task) error { t.Status = "cancelled"; return nil }); err != nil {
		t.Fatal(err)
	}
	result := json.RawMessage(`{"remote_status":200,"partial":{"id":9007199254740993}}`)
	settled, err := s.Settle(ctx, task, protocol.TaskOutcome{Status: "failed", Result: result, Error: &protocol.TaskError{Code: "revision_conflict", Message: "local projection changed"}})
	if err != nil || settled.Status != "cancelled" || settled.Outcome == nil || settled.Outcome.Error.Code != "revision_conflict" || string(settled.Result) != string(result) {
		t.Fatal("actual local failure evidence changed", settled, err)
	}
	if settled.Error == nil || settled.Error.Code != "stopped_provider_rejected" || strings.Contains(settled.Error.Message, "供应商") || !strings.Contains(settled.Error.Message, "失败回执") {
		t.Fatal("failed local projection was described as remote rejection", settled.Error)
	}
}
