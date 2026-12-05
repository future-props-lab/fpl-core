package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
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

func TestModelWorkerDoesNotAdoptIntegrationOrUnknownControllers(t *testing.T) {
	d := &testDriver{execute: func(context.Context, Emit) (json.RawMessage, error) { return json.RawMessage(`{"resources":[]}`), nil }}
	b, input, _ := brokerFixtureWithRoot(t, d)
	ctx := context.Background()
	binding, err := taskstore.NewIntegrationConnection(taskstore.IntegrationBinding{Version: 1, Kind: "tool_api", Operation: "validate", ResourceID: "resource", Revision: 0})
	if err != nil {
		t.Fatal(err)
	}
	type held struct {
		task   taskstore.Task
		before []byte
	}
	items := []held{}
	cases := []struct {
		name, kind, model string
		connection        json.RawMessage
	}{
		{"owned integration", "integration", "tool_api", binding},
		{"imported integration", "integration", "tool_api", json.RawMessage(`{}`)},
		{"unknown version", "integration", "tool_api", json.RawMessage(`{"native_integration_owner":{"version":2,"kind":"tool_api","operation":"validate","resource_id":"resource","revision":0}}`)},
		{"unknown type", "model", "chat", json.RawMessage(`{"native_integration_owner":"future"}`)},
		{"null connection", "model", "chat", json.RawMessage(`null`)},
	}
	for i, tc := range cases {
		request := input
		request.RequestID = fmt.Sprintf("held-%d", i)
		request.Kind = tc.kind
		request.Model = tc.model
		request.ConnectionID = "resource"
		task, _, err := b.Store.Admit(ctx, request, tc.connection)
		if err != nil {
			t.Fatal(tc.name, err)
		}
		before, _ := json.Marshal(task)
		items = append(items, held{task, before})
	}
	nativeRequest := input
	nativeRequest.RequestID = "known-model"
	native, _, err := b.Store.Admit(ctx, nativeRequest, json.RawMessage(`{"kind":"openai"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = b.ResumeNativeQueue(ctx); err != nil {
		t.Fatal(err)
	}
	if awaitTerminal(t, b, native.ID).Status != "completed" {
		t.Fatal("known model did not run")
	}
	for _, item := range items {
		b.mu.Lock()
		b.scheduleLocked(item.task)
		if b.active[item.task.ID] != nil {
			b.mu.Unlock()
			t.Fatal("scheduled foreign worker")
		}
		b.mu.Unlock()
		// Exercise the final worker entry independently of the scheduler guard.
		b.wg.Add(1)
		b.run(ctx, item.task.ID)
		if _, err = b.Cancel(ctx, item.task.ID); err == nil {
			t.Fatal("model cancellation adopted another controller")
		}
		if item.task.Request.Kind == "model" {
			if _, err = b.Submit(ctx, item.task.Request); err == nil {
				t.Fatal("model submission adopted held receipt")
			}
		}
		after, err := b.Store.Task(ctx, item.task.ID)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(after)
		if !bytes.Equal(item.before, raw) {
			t.Fatal("foreign/unknown task record changed", string(item.before), string(raw))
		}
	}
	if d.calls.Load() != 1 {
		t.Fatal("foreign controller called model driver", d.calls.Load())
	}
}
