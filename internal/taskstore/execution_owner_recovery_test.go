package taskstore

import (
	"context"
	"encoding/json"
	"testing"
)

func TestStopDoesNotAdoptUnknownTaskControllers(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	for index, connection := range []string{
		`{"native_integration_owner":null}`,
		`{"native_integration_owner":{"version":2}}`,
		`{}`,
	} {
		r := request(string(rune('a' + index)))
		r.Kind = "integration"
		task, _, err := s.Admit(ctx, r, json.RawMessage(connection))
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			result, err := s.Coordinate(ctx, r.ApplicationID, "stop", "operation")
			if err != nil || len(result.Blocked) != index+1 {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			current, err := s.Task(ctx, task.ID)
			if err != nil || current.Status != "queued" || current.Error != nil {
				t.Fatal("unknown task was rewritten", current, err)
			}
		}
		if _, err := s.Coordinate(ctx, r.ApplicationID, "resume", "operation"); err != nil {
			t.Fatal(err)
		}
	}
}
