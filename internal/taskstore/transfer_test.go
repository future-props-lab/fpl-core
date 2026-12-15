package taskstore

import (
	"context"
	"encoding/json"
	"testing"
)

func TestMergedTasksStayObservational(t *testing.T) {
	ctx := context.Background()
	a, _ := testStore(t)
	b, _ := testStore(t)
	input := request("unknown")
	input.ApplicationID = "dsh-video-editor"
	task, _, e := a.Admit(ctx, input, json.RawMessage(`{"test":"opaque"}`))
	if e != nil {
		t.Fatal(e)
	}
	task.Status = "unknown"
	raw, e := json.Marshal(task)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.db.Exec("UPDATE tasks SET status='unknown',value=? WHERE id=?", string(raw), task.ID); e != nil {
		t.Fatal(e)
	}
	if n, e := b.MergeHistory(ctx, a, input.ApplicationID, nil); n != 1 || e != nil {
		t.Fatal(n, e)
	}
	ids, e := b.VerifiedWorkspaceObservations(ctx)
	if e != nil || !ids[task.ID] {
		t.Fatal(e)
	}
	items, e := b.ApplicationTasks(ctx, input.ApplicationID)
	if e != nil || len(items) != 1 || items[0].Status != "unknown" || string(items[0].Connection) != "null" {
		t.Fatal("task projection invalid", e)
	}
	if _, e = b.db.Exec("UPDATE tasks SET value=json_set(value,'$.status','running')"); e != nil {
		t.Fatal(e)
	}
	if _, e = b.VerifiedWorkspaceObservations(ctx); e == nil {
		t.Fatal("changed observation")
	}
}
