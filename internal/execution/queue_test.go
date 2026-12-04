package execution

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-kit/sqlite"
)

func TestOnlyProvablyUnissuedNativeQueueResumes(t *testing.T) {
	d := &testDriver{execute: func(context.Context, Emit) (json.RawMessage, error) { return json.RawMessage(`{"resources":[]}`), nil }}
	b, input, root := brokerFixtureWithRoot(t, d)
	ctx := context.Background()
	connection := json.RawMessage(`{"kind":"openai"}`)
	native, _, err := b.Store.Admit(ctx, input, connection)
	if err != nil {
		t.Fatal(err)
	}
	input.RequestID = "legacy"
	legacy, _, err := b.Store.Admit(ctx, input, connection)
	if err != nil {
		t.Fatal(err)
	}
	// Construct a persisted legacy fixture; runtime transitions may not rewrite
	// the execution protocol of an admitted task.
	db, err := sqlite.Open(ctx, filepath.Join(root, "core.sqlite3"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE tasks SET value=json_remove(value,'$.execution_protocol') WHERE id=?", legacy.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.ResumeNativeQueue(ctx); err != nil {
		t.Fatal(err)
	}
	if v := awaitTerminal(t, b, native.ID); v.Status != "completed" {
		t.Fatal("native queue not resumed", v.Status)
	}
	if v, err := b.Store.Task(ctx, legacy.ID); err != nil || v.Status != "queued" {
		t.Fatal("legacy queued work was automatically replayed", err)
	}
	if d.calls.Load() != 1 {
		t.Fatal("unexpected provider issuance", d.calls.Load())
	}
}
