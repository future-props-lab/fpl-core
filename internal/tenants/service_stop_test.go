package tenants

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestServiceStopKeepsUnknownRecordsAndReopensAdmissionWhenBlocked(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	for _, dir := range []string{"accounts", "provisioning"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	a := protocol.Account{ID: "synthetic-account", Active: true, Legacy: true, Role: "admin"}
	if err := InitializeProfile(ctx, root, a.ID); err != nil {
		t.Fatal(err)
	}
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	tenant, err := m.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := tenant.Store.Admit(ctx, protocol.Execution{ApplicationID: "core", RequestID: "unknown", SessionID: "synthetic"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	issued, err := tenant.Store.Transition(ctx, task.ID, "queued", func(t *taskstore.Task) error { t.Status = "running"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tenant.Store.Transition(ctx, task.ID, "running", func(t *taskstore.Task) error { t.Status = "recoverable"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err = m.PrepareStop(ctx); err == nil || m.Stopping() {
		t.Fatal("unknown result ignored or refusal left manager fenced", err)
	}
	if _, err = m.Open(ctx, a); err != nil {
		t.Fatal("blocked stop made state unreadable", err)
	}
	if current, err := tenant.Store.Task(ctx, task.ID); err != nil || current.Status != "recoverable" {
		t.Fatal("stop changed unknown result", current.Status, err)
	}
	if _, err = tenant.Store.Transition(ctx, task.ID, "recoverable", func(t *taskstore.Task) error { t.Status = "cancelled"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err = m.PrepareStop(ctx); err == nil || m.Stopping() {
		t.Fatal("local cancellation was mistaken for a provider acknowledgement", err)
	}
	if _, err = tenant.Store.Settle(ctx, issued, protocol.TaskOutcome{Status: "failed", Error: &protocol.TaskError{Code: "confirmed_rejection", Message: "synthetic independently confirmed final receipt"}}); err != nil {
		t.Fatal(err)
	}
	if err = m.PrepareStop(ctx); err != nil || !m.Stopping() {
		t.Fatal(err)
	}
	if _, err = m.Open(ctx, a); err == nil {
		t.Fatal("new account access during confirmed stop")
	}
}
