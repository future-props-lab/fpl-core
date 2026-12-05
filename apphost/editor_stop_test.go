package apphost

import (
	"context"
	"errors"
	"testing"
	"time"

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
