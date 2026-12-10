package taskstore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestControllerStopProbeRetainsTerminalUnknownBeyondHistoryPage(t *testing.T) {
	s, _ := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	request, binding := integrationRequest("original-unknown")
	task, _, err := s.BeginIntegration(ctx, request, binding)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"failed", "cancelled", "interrupted"} {
		current, err := s.Task(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.Transition(ctx, task.ID, current.Status, func(v *Task) error { v.Status = status; return nil }); err != nil {
			t.Fatal(err)
		}
		items, err := s.ControllerBlockers(ctx)
		if err != nil || len(items) != 1 || items[0].ID != task.ID {
			t.Fatal("terminal status erased uncertainty", status, items, err)
		}
	}
	before, _ := s.Task(ctx, task.ID)
	for i := range 501 {
		filler := Task{ID: fmt.Sprintf("confirmed-%d", i), Request: Request{ApplicationID: "core", RequestID: fmt.Sprint(i)}, Status: "completed"}
		raw, _ := json.Marshal(filler)
		if _, err = s.db.ExecContext(ctx, "INSERT INTO tasks VALUES(?,?,?,?,?,?)", filler.ID, "filler", filler.Request.RequestID, "synthetic", filler.Status, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	items, err := s.ControllerBlockers(ctx)
	if err != nil || len(items) != 1 || items[0].ID != task.ID {
		t.Fatal("history page hid unknown result", items, err)
	}
	after, _ := s.Task(ctx, task.ID)
	x, _ := json.Marshal(before)
	y, _ := json.Marshal(after)
	if string(x) != string(y) {
		t.Fatal("read-only stop probe changed task")
	}
	if _, err = s.Settle(ctx, task, protocol.TaskOutcome{Status: "failed", Error: &protocol.TaskError{Code: "confirmed", Message: "synthetic confirmed failure"}}); err != nil {
		t.Fatal(err)
	}
	if items, err = s.ControllerBlockers(ctx); err != nil || len(items) != 0 {
		t.Fatal("confirmed outcome still blocked", items, err)
	}
}

func TestControllerStopProbeDoesNotTrustUnknownProtocolMarker(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	request, _ := integrationRequest("unknown-marker")
	task, _, err := s.Admit(ctx, request, json.RawMessage(`{"native_integration_owner":{"version":99}}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Transition(ctx, task.ID, "queued", func(v *Task) error { v.Status = "cancelled"; return nil }); err != nil {
		t.Fatal(err)
	}
	if items, err := s.ControllerBlockers(ctx); err != nil || len(items) != 1 {
		t.Fatal("unrecognized owner bypassed stop", items, err)
	}
}

func TestUnopenedControllerProbeNeverInitializesOrTakesWorkerLock(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	request, binding := integrationRequest("unopened")
	connection, _ := NewIntegrationConnection(binding)
	task, _, err := s.Admit(ctx, request, connection)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(root, "worker.lock")
	if err = os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	items, err := ReadControllerBlockers(ctx, root)
	if err != nil || len(items) != 1 || items[0].ID != task.ID {
		t.Fatal(items, err)
	}
	if _, err = os.Lstat(lock); !os.IsNotExist(err) {
		t.Fatal("read probe manufactured worker lock", err)
	}
	dbpath := filepath.Join(root, "core.sqlite3")
	if err = os.Rename(dbpath, dbpath+".preserved"); err != nil {
		t.Fatal(err)
	}
	if _, err = ReadControllerBlockers(ctx, root); err == nil {
		t.Fatal("missing database read as empty")
	}
	if _, err = os.Lstat(dbpath); !os.IsNotExist(err) {
		t.Fatal("missing database recreated", err)
	}
}

func TestControllerCompletionRequiresConfirmedNativeOutcomeOrExactLegacyStatus(t *testing.T) {
	for _, tc := range []struct {
		name     string
		protocol int
		outcome  *protocol.TaskOutcome
		blocked  bool
	}{
		{"legacy-completed", 0, nil, false},
		{"native-missing", 2, nil, true},
		{"native-interrupted", 2, &protocol.TaskOutcome{Status: "interrupted", RecordedAt: 1, Error: &protocol.TaskError{Code: "unknown"}}, true},
		{"native-invalid-failed", 2, &protocol.TaskOutcome{Status: "failed", RecordedAt: 1}, true},
		{"native-no-timestamp", 2, &protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{}`)}, true},
		{"native-confirmed", 2, &protocol.TaskOutcome{Status: "completed", RecordedAt: 1, Result: json.RawMessage(`{}`)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			request, binding := integrationRequest(tc.name)
			connection, _ := NewIntegrationConnection(binding)
			task := Task{ID: "imported", Request: request, Connection: connection, ExecutionProtocol: tc.protocol, Status: "completed", Outcome: tc.outcome}
			raw, _ := json.Marshal(task)
			if _, err := s.db.Exec("INSERT INTO tasks VALUES('imported','scope','request','fingerprint','completed',?)", string(raw)); err != nil {
				t.Fatal(err)
			}
			items, err := s.ControllerBlockers(context.Background())
			if err != nil || (len(items) > 0) != tc.blocked {
				t.Fatal("invalid completion classification", items, err)
			}
		})
	}
}
