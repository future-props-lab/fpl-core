package execution

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
)

func TestWorkspaceHandoverRestartAndIdempotentSubmitCannotReplaySourceQueue(t *testing.T) {
	ctx := context.Background()
	driver := &testDriver{execute: func(context.Context, Emit) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }}
	source, input, _ := brokerFixtureWithRoot(t, driver)
	input.ApplicationID = "dsh-visual-workshop"
	original, _, err := source.Store.Admit(ctx, input, json.RawMessage(`{"kind":"openai"}`))
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := source.Store.SnapshotWorkspace(ctx, input.ApplicationID)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	target, err := taskstore.Initialize(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	key, err := secrets.Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	binding := taskstore.WorkspaceImportBinding{AccountSHA256: strings.Repeat("a", 64), PublicationSHA256: strings.Repeat("b", 64), TargetKeyDomain: strings.Repeat("c", 64)}
	_, err = target.ImportWorkspace(ctx, snapshot, binding, func(_ string, v json.RawMessage) (json.RawMessage, error) { return v, nil })
	if err != nil {
		t.Fatal(err)
	}
	if err = target.Close(); err != nil {
		t.Fatal(err)
	}
	target, err = taskstore.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if err = target.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	broker := New(target, catalog.Catalog{Store: target, Cipher: key}, driver)
	if err = broker.ResumeNativeQueue(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = broker.Submit(ctx, input); err == nil {
		t.Fatal("source queue acquired model authority")
	}
	if _, err = broker.Cancel(ctx, original.ID); err == nil {
		t.Fatal("source unknown task was cancelled as native")
	}
	items, err := broker.PauseAdmission(ctx)
	if err != nil || len(items) != 0 {
		t.Fatal("preserved unknown job became live stop blocker", err)
	}
	broker.Close()
	if driver.calls.Load() != 0 {
		t.Fatal("paid operation replayed after handover", driver.calls.Load())
	}
	after, err := target.Task(ctx, original.ID)
	if err != nil || after.Status != original.Status || after.ID != original.ID {
		t.Fatal("source recovery state changed", err)
	}
}
