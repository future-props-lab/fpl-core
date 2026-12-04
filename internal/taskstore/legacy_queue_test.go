package taskstore

import (
	"context"
	"encoding/json"
	"testing"
)

func TestRecoveryDoesNotTreatLegacyQueuedAsProvablyUnissued(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	legacy, _, err := s.Admit(ctx, request("legacy-queue"), nil)
	if err != nil {
		t.Fatal(err)
	}
	native, _, err := s.Admit(ctx, request("native-queue"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE tasks SET value=json_remove(value,'$.execution_protocol') WHERE id=?", legacy.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	legacy, err = s.Task(ctx, legacy.ID)
	if err != nil || legacy.Status != "interrupted" || legacy.Error == nil || legacy.Error.Code != "legacy_queue_unconfirmed" {
		t.Fatal("legacy queue remained falsely ready", err)
	}
	native, err = s.Task(ctx, native.ID)
	if err != nil || native.Status != "queued" || native.ExecutionProtocol != 2 {
		t.Fatal("native unissued work lost", err)
	}
	stop, err := s.Coordinate(ctx, legacy.Request.ApplicationID, "stop", "legacy-queue-stop")
	if err != nil || len(stop.Blocked) != 1 || stop.Blocked[0].ID != legacy.ID {
		t.Fatal("legacy queue declared safe", err)
	}
}

func TestLegacySafeCancelledClaimCannotBypassCurrentExecutionProof(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	legacy, _, err := s.Admit(ctx, request("legacy-safe-claim"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE tasks SET status='cancelled',value=json_set(json_remove(value,'$.execution_protocol'),'$.status','cancelled') WHERE id=?", legacy.ID); err != nil {
		t.Fatal(err)
	}
	claim, _ := json.Marshal(map[string]any{"paused": true, "operation": "historical-stop", "safe_cancelled": []string{legacy.ID}})
	if _, err := s.db.Exec("INSERT INTO configs VALUES(?,0,?)", "lifecycle:"+legacy.Request.ApplicationID, string(claim)); err != nil {
		t.Fatal(err)
	}
	stop, err := s.Coordinate(ctx, legacy.Request.ApplicationID, "stop", "historical-stop")
	if err != nil || len(stop.Blocked) != 1 || stop.Blocked[0].ID != legacy.ID {
		t.Fatal("legacy safe flag substituted for execution proof", err)
	}
	config, err := s.Config(ctx, "lifecycle:"+legacy.Request.ApplicationID, nil)
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Safe []string `json:"safe_cancelled"`
	}
	if err := json.Unmarshal(config.Value, &state); err != nil || len(state.Safe) != 0 {
		t.Fatal("unverified legacy proof retained", err)
	}
}
