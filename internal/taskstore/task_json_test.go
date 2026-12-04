package taskstore

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTaskOpaqueHistorySurvivesAndNeverEntersPublicView(t *testing.T) {
	var task Task
	if err := json.Unmarshal([]byte(`{"id":"history","request":{"application_id":"core","request_id":"legacy"},"status":"interrupted","execution_protocol":2,"future_private_receipt":{"opaque":"keep-synthetic"}}`), &task); err != nil {
		t.Fatal(err)
	}
	task.ExecutionProtocol = 0
	raw, err := json.Marshal(task)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "keep-synthetic") || strings.Contains(string(raw), "execution_protocol") {
		t.Fatal("persisted extensions lost or omitted known field resurrected", string(raw))
	}
	public, err := json.Marshal(task.Public())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), "future_private_receipt") || strings.Contains(string(public), "keep-synthetic") {
		t.Fatal("private extension escaped public projection")
	}
}
