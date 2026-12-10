package apphost

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func editorFixture(t *testing.T) (*EditorBarrier, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	if err := initializeEditors(root); err != nil {
		t.Fatal(err)
	}
	b, err := openEditors(root, func(context.Context, string, string) (protocol.LifecycleReceipt, error) {
		return protocol.LifecycleReceipt{Blocked: []protocol.LifecycleBlocker{}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b.Configure(func(method, path string) bool { return method == "PUT" && path == "/v1/thought-workshop/notes/note" }, func(context.Context) ([]protocol.LifecycleBlocker, error) { return []protocol.LifecycleBlocker{}, nil })
	return b, root
}
func TestEditorBarrierRequiresEveryDurableSaveAndKeepsDisconnectedWindows(t *testing.T) {
	b, root := editorFixture(t)
	ctx := context.Background()
	first, second := "isolated-editor-window-one", "isolated-editor-window-two"
	for _, id := range []string{first, second} {
		if _, err := b.session(context.Background(), "owner", editorInput{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.session(context.Background(), "other", editorInput{ID: first}); err == nil {
		t.Fatal("editor owner changed")
	}
	if _, err := b.command(ctx, "begin", "operation"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.session(context.Background(), "owner", editorInput{ID: "new-editor-during-stop"}); err == nil {
		t.Fatal("new window admitted during stop")
	}
	saved := true
	if _, err := b.session(context.Background(), "owner", editorInput{ID: first, Operation: "operation", Saved: &saved}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.session(context.Background(), "owner", editorInput{ID: second, Operation: "wrong", Saved: &saved, Close: true}); err != nil {
		t.Fatal(err)
	}
	result, err := b.command(ctx, "finish", "operation")
	if err != nil || result.Phase == "ready" || len(result.Blocked) != 1 {
		t.Fatal("missing save receipt accepted", result, err)
	}
	reloaded, err := openEditors(root, b.coordinate)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.Configure(b.flush, b.settle)
	b = reloaded
	result, err = b.command(ctx, "finish", "operation")
	if err != nil || result.Phase == "ready" || len(result.Blocked) != 1 {
		t.Fatal("restart discarded unsaved window", result, err)
	}
	if _, err := b.session(context.Background(), "owner", editorInput{ID: second, Operation: "operation", Saved: &saved}); err != nil {
		t.Fatal(err)
	}
	result, err = b.command(ctx, "finish", "operation")
	if err != nil || result.Phase != "ready" {
		t.Fatal("all saves not accepted", result, err)
	}
	if _, err := b.command(ctx, "resume", "foreign-operation"); err == nil {
		t.Fatal("foreign operation resumed barrier")
	}
	if _, err := b.command(ctx, "resume", "operation"); err != nil {
		t.Fatal(err)
	}
	if len(b.state.Sessions) != 0 {
		t.Fatal("successfully stopped sessions retained on reopen")
	}
}
func TestEditorBarrierFlushIsOwnerBoundAndCannotRaceInFlightWrite(t *testing.T) {
	b, _ := editorFixture(t)
	ctx := context.Background()
	id := "isolated-editor-window-one"
	if _, err := b.session(context.Background(), "owner", editorInput{ID: id}); err != nil {
		t.Fatal(err)
	}
	p := Principal{Account: protocol.Account{ID: "owner"}}
	r := httptest.NewRequest("PUT", "http://127.0.0.1:9363/v1/thought-workshop/notes/note", nil)
	done, err := b.admit(p, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.command(ctx, "begin", "stop"); err != nil {
		t.Fatal(err)
	}
	saved := true
	b.session(context.Background(), "owner", editorInput{ID: id, Operation: "stop", Saved: &saved})
	state, err := b.command(ctx, "finish", "stop")
	if err != nil || state.Phase == "ready" || len(state.Blocked) != 1 || state.Blocked[0].Kind != "writes_inflight" {
		t.Fatal("inflight write ignored", state, err)
	}
	if _, err := b.admit(p, r); err == nil {
		t.Fatal("unregistered flush accepted")
	}
	r.Header.Set("X-FPL-Editor-Session", id)
	if _, err := b.admit(Principal{Account: protocol.Account{ID: "other"}}, r); err == nil {
		t.Fatal("foreign owner flushed")
	}
	flush, err := b.admit(p, r)
	if err != nil {
		t.Fatal(err)
	}
	flush()
	done()
	state, err = b.command(ctx, "finish", "stop")
	if err != nil || state.Phase != "ready" {
		t.Fatal(state, err)
	}
	if _, err := b.admit(p, r); err == nil {
		t.Fatal("write admitted after stop")
	}
}
func TestEditorBarrierUnknownProviderWorkNeverReportsReady(t *testing.T) {
	b, _ := editorFixture(t)
	ctx := context.Background()
	b.Configure(b.flush, func(context.Context) ([]protocol.LifecycleBlocker, error) {
		return []protocol.LifecycleBlocker{{Kind: "core_submission_unknown"}}, nil
	})
	if _, err := b.command(ctx, "begin", "stop"); err != nil {
		t.Fatal(err)
	}
	state, err := b.command(ctx, "finish", "stop")
	if err != nil || state.Phase != "blocked" || len(state.Blocked) != 1 {
		t.Fatal("unknown work declared safe", state, err)
	}
}
