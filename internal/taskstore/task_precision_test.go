package taskstore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestTaskDynamicNumbersSurvivePersistedReadAndTransition(t *testing.T) {
	var task Task
	raw := []byte(`{"id":"synthetic","request":{"request_id":"proof","application_id":"core","kind":"model","parameters":{"id":9007199254740993,"whole":1.0,"negative":-9007199254740993,"nested":[{"huge":123456789012345678901234567890}]},"tools":[{"id":9007199254740993}]},"connection":{},"status":"queued","opaque":{"whole":1.0}}`)
	if err := json.Unmarshal(raw, &task); err != nil {
		t.Fatal(err)
	}
	parameters, err := json.Marshal(task.Request.Parameters)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{`"id":9007199254740993`, `"whole":1.0`, `"negative":-9007199254740993`, `"huge":123456789012345678901234567890`} {
		if !strings.Contains(string(parameters), text) {
			t.Fatal("dynamic number changed", string(parameters))
		}
	}
	source := string(raw)
	if err := task.UnmarshalJSON([]byte(`null`)); err == nil {
		t.Fatal("null task accepted")
	}
	encoded, _ := json.Marshal(task)
	if !strings.Contains(string(encoded), `"opaque":{"whole":1.0}`) {
		t.Fatal("invalid decode changed prior task", string(encoded), source)
	}
	s, _ := testStore(t)
	ctx := context.Background()
	r := request("numeric-durable")
	r.Parameters = task.Request.Parameters
	admitted, _, err := s.Admit(ctx, r, json.RawMessage(`{"kind":"synthetic"}`))
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := s.Task(ctx, admitted.ID)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := fingerprint(admitted.Request)
	after, _ := fingerprint(loaded.Request)
	if before != after {
		t.Fatal("read changed request binding")
	}
	changed, err := s.Transition(ctx, loaded.ID, "queued", func(t *Task) error { t.Status = "running"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	after, _ = fingerprint(changed.Request)
	if before != after {
		t.Fatal("transition changed request binding")
	}
	replay, created, err := s.Admit(ctx, r, json.RawMessage(`{"changed":"unused-on-replay"}`))
	if err != nil || created || replay.ID != loaded.ID {
		t.Fatal("precise request did not replay", replay.ID, created, err)
	}
}
