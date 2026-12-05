package apphost

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestLateHeartbeatCannotReopenClosedEditorOrAnEarlyClose(t *testing.T) {
	b, root := editorFixture(t)
	ctx := context.Background()
	id := "closed-editor-window-id"
	if _, err := b.session(ctx, "owner", editorInput{ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.session(ctx, "owner", editorInput{ID: id, Close: true}); err != nil {
		t.Fatal(err)
	}
	var e *fault.Error
	if _, err := b.session(ctx, "owner", editorInput{ID: id}); !errors.As(err, &e) || e.Code != "editor_session_closed" {
		t.Fatal("late heartbeat reopened closed lease", err)
	}
	if len(b.state.Sessions) != 0 {
		t.Fatal("closed lease resurrected")
	}
	if _, err := b.session(ctx, "owner", editorInput{ID: id, Close: true}); err != nil {
		t.Fatal("close not idempotent", err)
	}
	if _, err := b.session(ctx, "other", editorInput{ID: id, Close: true}); err == nil {
		t.Fatal("close changed owner")
	}
	before, err := os.ReadFile(filepath.Join(root, "hub-lifecycle.json"))
	if err != nil {
		t.Fatal(err)
	}
	early := "close-before-first-registration"
	if _, err := b.session(ctx, "owner", editorInput{ID: early, Close: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.session(ctx, "owner", editorInput{ID: early}); err == nil {
		t.Fatal("early close manufactured editor")
	}
	after, err := os.ReadFile(filepath.Join(root, "hub-lifecycle.json"))
	if err != nil || string(after) != string(before) {
		t.Fatal("closing an unknown lease manufactured durable state", err)
	}
	if _, err := b.session(ctx, "owner", editorInput{ID: "fresh-reopened-window-id"}); err != nil {
		t.Fatal("fresh lifecycle cannot register", err)
	}
}
func TestCancelledQueuedHeartbeatDoesNotRegisterAfterTheLock(t *testing.T) {
	b, _ := editorFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	b.mu.Lock()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		_, err := b.session(ctx, "owner", editorInput{ID: "cancelled-queued-heartbeat"})
		done <- err
	}()
	<-started
	cancel()
	b.mu.Unlock()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(b.state.Sessions) != 0 {
		t.Fatal("cancelled request created a ghost lease")
	}
}
func TestClosingDuringSaveStillRequiresDurableAcknowledgement(t *testing.T) {
	b, _ := editorFixture(t)
	ctx := context.Background()
	id := "unsaved-closing-editor-window"
	if _, err := b.session(ctx, "owner", editorInput{ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.command(ctx, "begin", "save-stop"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.session(ctx, "owner", editorInput{ID: id, Close: true}); err != nil {
		t.Fatal(err)
	}
	if len(b.state.Sessions) != 1 || len(b.closed) != 0 {
		t.Fatal("unsaved close erased lease")
	}
	state, err := b.command(ctx, "finish", "save-stop")
	if err != nil || state.Phase == "ready" {
		t.Fatal("unsaved close treated as saved", state, err)
	}
}
