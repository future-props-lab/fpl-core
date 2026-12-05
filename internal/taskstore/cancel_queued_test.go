package taskstore

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
)

func TestQueueOnlyCancellationRequiresSameTransactionNativeUnissuedProof(t *testing.T) {
	for _, field := range []string{"issued", "provider", "result_url", "outcome", "text", "result", "progress", "error", "legacy", "unknown-owner"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			task := queuedModel(t, s, "one")
			var value any
			path := ""
			switch field {
			case "issued":
				path = "$.go_model_issued_once_v1"
				value = `{"version":77}`
			case "provider":
				path = "$.provider_task_id"
				value = `"old-provider-id"`
			case "result_url":
				path = "$.result_url"
				value = `"private-existing-result"`
			case "outcome":
				path = "$.execution_outcome"
				value = `{"status":"interrupted","result":null,"error":null,"recorded_at":1}`
			case "text":
				path = "$.text"
				value = `"partial existing text"`
			case "result":
				path = "$.result"
				value = `{"partial":true}`
			case "progress":
				path = "$.progress"
				value = `1`
			case "error":
				path = "$.error"
				value = `{"code":"unknown","message":"uncertain"}`
			case "legacy":
				path = "$.execution_protocol"
				value = `1`
			case "unknown-owner":
				path = "$.connection"
				value = `null`
			}
			if _, err := s.db.Exec(`UPDATE tasks SET value=json_set(value,?,json(?)) WHERE id=?`, path, value, task.ID); err != nil {
				t.Fatal(err)
			}
			before, err := s.Task(ctx, task.ID)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(before)
			if _, err := s.CancelQueuedModelTask(ctx, task.ID); err == nil {
				t.Fatal("queued status erased prior evidence")
			}
			after, err := s.Task(ctx, task.ID)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := json.Marshal(after)
			if !bytes.Equal(raw, got) {
				t.Fatal("refused cancel changed original record")
			}
		})
	}
	s, _ := testStore(t)
	task := queuedModel(t, s, "actual-unissued")
	done, err := s.CancelQueuedModelTask(context.Background(), task.ID)
	if err != nil || !modelCancelledBeforeIssue(done) {
		t.Fatal("no durable non-issuance proof", err)
	}
}
