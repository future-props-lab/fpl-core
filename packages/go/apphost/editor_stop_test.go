package apphost

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestControlledStopWaitsForSaveAndResumesOnlyCompletedLeases(t *testing.T) {
	b, root := editorFixture(t)
	ctx := context.Background()
	window := "isolated-stop-editor-window"
	if _, err := b.session(context.Background(), "owner", editorInput{ID: window}); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	err := b.PrepareStop(short, "first-stop")
	var f *fault.Error
	if !errors.As(err, &f) || f.Code != "editor_not_saved" || b.Ready() {
		t.Fatal(err)
	}
	if err = b.Resume(ctx); err != nil || !b.Ready() {
		t.Fatal(err)
	}
	b.mu.Lock()
	_, retained := b.state.Sessions[window]
	b.mu.Unlock()
	if !retained {
		t.Fatal("failed save lost editor identity")
	}
	finished := make(chan error, 1)
	go func() { finished <- b.PrepareStop(ctx, "saved-stop") }()
	deadline := time.Now().Add(time.Second)
	for {
		b.mu.Lock()
		saving := b.state.Operation == "saved-stop"
		b.mu.Unlock()
		if saving {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("save barrier not published")
		}
		time.Sleep(time.Millisecond)
	}
	saved := true
	if _, err = b.session(context.Background(), "owner", editorInput{ID: window, Operation: "saved-stop", Saved: &saved}); err != nil {
		t.Fatal(err)
	}
	if err = <-finished; err != nil {
		t.Fatal(err)
	}
	reopened, err := openEditors(root, b.coordinate)
	if err != nil {
		t.Fatal(err)
	}
	if err = reopened.resumeCompleted(ctx); err != nil || !reopened.Ready() {
		t.Fatal(err)
	}
	if len(reopened.state.Sessions) != 0 {
		t.Fatal("completed old editor leases retained on clean restart")
	}
}

func TestExplicitDiscardReleasesRetainedEditorLeases(t *testing.T) {
	b, root := editorFixture(t)
	ctx := context.Background()
	window := "isolated-discarded-editor"
	if _, err := b.session(ctx, "owner", editorInput{ID: window}); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := b.PrepareStop(short, "discard-stop"); err == nil {
		t.Fatal("unsaved editor was stopped without an explicit discard")
	}
	if err := b.DiscardSaves(ctx, "discard-stop"); err != nil {
		t.Fatal(err)
	}
	if err := b.PrepareStop(ctx, "discard-stop"); err != nil {
		t.Fatal(err)
	}
	if b.state.Phase != "ready" || len(b.state.Sessions) != 0 {
		t.Fatalf("discard did not release the retained editor lease: phase=%s sessions=%v", b.state.Phase, b.state.Sessions)
	}
	if b.state.LastDiscard == nil || b.state.LastDiscard.Operation != "discard-stop" || b.state.LastDiscard.Sessions != 1 {
		t.Fatal("discard decision was not recorded", b.state.LastDiscard)
	}
	reopened, err := openEditors(root, b.coordinate)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.state.LastDiscard == nil || reopened.state.LastDiscard.Sessions != 1 {
		t.Fatal("discard record did not survive reopening")
	}
}

func TestStopReportsActualSaveFailureWithoutDiscardingLease(t *testing.T) {
	b, _ := editorFixture(t)
	ctx := context.Background()
	window := "isolated-failed-editor"
	if _, e := b.session(ctx, "owner", editorInput{ID: window}); e != nil {
		t.Fatal(e)
	}
	if _, e := b.command(ctx, "begin", "failed-stop"); e != nil {
		t.Fatal(e)
	}
	saved := false
	if _, e := b.session(ctx, "owner", editorInput{ID: window, Operation: "failed-stop", Saved: &saved, Error: "画布存在保存冲突，请先选择要使用的版本"}); e != nil {
		t.Fatal(e)
	}
	e := b.PrepareStop(ctx, "failed-stop")
	var f *fault.Error
	if !errors.As(e, &f) || f.Code != "editor_save_failed" || !strings.Contains(f.Detail, "画布存在保存冲突") {
		t.Fatal("original save error was hidden", e)
	}
	if b.Ready() || len(b.state.Sessions) != 1 || b.state.Sessions[window].Ack != "" {
		t.Fatal("failure bypassed unsaved editor protection")
	}
}

func TestLocalStopAndReopenDoNotConsultTaskLedgers(t *testing.T) {
	b, root := editorFixture(t)
	b.coordinate = func(context.Context, string, string) (protocol.LifecycleReceipt, error) {
		t.Fatal("ordinary shutdown or restart touched Core task admission")
		return protocol.LifecycleReceipt{}, nil
	}
	b.settle = func(context.Context) ([]protocol.LifecycleBlocker, error) {
		t.Fatal("ordinary shutdown inspected workshop tasks")
		return nil, nil
	}
	ctx := context.Background()
	if err := b.PrepareStop(ctx, "ordinary-stop"); err != nil || b.state.Phase != "ready" {
		t.Fatal(b.state.Phase, err)
	}
	reopened, err := openEditors(root, b.coordinate)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.resumeCompleted(ctx); err != nil || !reopened.Ready() {
		t.Fatal(err)
	}
}

func TestClosedWindowHistoryDoesNotConsumeActiveWindowCapacity(t *testing.T) {
	b, _ := editorFixture(t)
	for i := 0; i < 10000; i++ {
		b.closed[fmt.Sprintf("old-window-%d", i)] = "owner"
	}
	if _, err := b.session(context.Background(), "owner", editorInput{ID: "new-active-editor-window"}); err != nil {
		t.Fatal(err)
	}
}
