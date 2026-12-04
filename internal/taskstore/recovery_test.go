package taskstore

import (
	"context"
	"fmt"
	"testing"
)

func TestRecoveryKeepsReceiptsWithoutResubmitting(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	unknown, _, _ := s.Admit(ctx, request("unknown"), nil)
	known, _, _ := s.Admit(ctx, request("known"), nil)
	if _, err := s.Transition(ctx, unknown.ID, "queued", func(t *Task) error { t.Status = "running"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transition(ctx, known.ID, "queued", func(t *Task) error { t.Status = "processing"; t.ProviderTaskID = "provider-receipt"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	a, _ := s.Task(ctx, unknown.ID)
	b, _ := s.Task(ctx, known.ID)
	if a.Status != "interrupted" || b.Status != "recoverable" || b.ProviderTaskID != "provider-receipt" {
		t.Fatal("recovery lost uncertainty or provider receipt", a.Status, b.Status)
	}
	if _, created, err := s.Admit(ctx, request("unknown"), nil); err != nil || created {
		t.Fatal("retry submitted interrupted work", err)
	}
}
func TestStopUsesAllHistoryAndRetainsUnknownResultBlockers(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	unknown, _, _ := s.Admit(ctx, request("old-unknown"), nil)
	if _, err := s.Transition(ctx, unknown.ID, "queued", func(t *Task) error { t.Status = "running"; return nil }); err != nil {
		t.Fatal(err)
	}
	for index := range 510 {
		task, _, err := s.Admit(ctx, request(fmt.Sprintf("later-%d", index)), nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Transition(ctx, task.ID, "queued", func(t *Task) error { t.Status = "completed"; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	queued, _, err := s.Admit(ctx, request("not-issued"), nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.Coordinate(ctx, "bridge:notes", "stop", "operation")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Paused || len(result.Blocked) != 1 || result.Blocked[0].ID != unknown.ID {
		t.Fatal("old unknown result was ignored", result)
	}
	task, _ := s.Task(ctx, queued.ID)
	if task.Status != "cancelled" {
		t.Fatal("queued work not cancelled")
	}
	again, err := s.Coordinate(ctx, "bridge:notes", "stop", "operation")
	if err != nil || len(again.Blocked) != 1 {
		t.Fatal("stop proof not durable", err, again)
	}
	if _, err := s.Coordinate(ctx, "bridge:notes", "resume", "wrong-operation"); err == nil {
		t.Fatal("wrong operation resumed app")
	}
	if _, err := s.Coordinate(ctx, "bridge:notes", "resume", "operation"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Admit(ctx, request("new-after-resume"), nil); err != nil {
		t.Fatal(err)
	}
}
