package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func queuedCancelClient(t *testing.T, task protocol.Task) (*Client, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/identity/introspect" {
			json.NewEncoder(w).Encode(Session{Account: protocol.Account{ID: "canonical-account", Active: true}, Audience: "dsh-test", Kind: "browser"})
			return
		}
		var in struct {
			Session, Method string
			Params          struct {
				ID     string
				Queued bool `json:"queued_only"`
			}
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.Session != "private-session" || in.Method != "task.cancel" || !in.Params.Queued || in.Params.ID != "core-task" {
			w.WriteHeader(400)
			return
		}
		calls.Add(1)
		json.NewEncoder(w).Encode(task)
	}))
	t.Cleanup(server.Close)
	c, err := New(server.URL, "dsh-test", strings.Repeat("x", 43))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.CloseIdleConnections)
	return c, calls
}
func queuedCancelTask() protocol.Task {
	return protocol.Task{ID: "core-task", Status: "cancelled", Request: protocol.Execution{ApplicationID: "dsh-test", RequestID: "original", Kind: "model", Parameters: map[string]any{"exact": json.Number("9007199254740993"), "whole": json.Number("1.0"), "nested": map[string]any{"original": "kept"}}}}
}
func TestQueueCancellationCapabilityClonesAndConsumesOnce(t *testing.T) {
	c, calls := queuedCancelClient(t, queuedCancelTask())
	cap, err := c.CancelQueued(context.Background(), "private-session", "core-task")
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || cap.AccountID() != "canonical-account" {
		t.Fatal("not one exact RPC")
	}
	copyTask := cap.Task()
	copyTask.Request.Parameters["exact"] = 0
	copyTask.Request.Parameters["nested"].(map[string]any)["original"] = "changed"
	if fmt.Sprint(cap.Task().Request.Parameters["exact"]) != "9007199254740993" || cap.Task().Request.Parameters["nested"].(map[string]any)["original"] != "kept" {
		t.Fatal("read exposed private mutable state")
	}
	if _, err = json.Marshal(cap); err == nil {
		t.Fatal("cap serialized")
	}
	var old QueuedCancellation
	if json.Unmarshal([]byte(`{}`), &old) == nil {
		t.Fatal("cap restored from DTO")
	}
	if strings.Contains(fmt.Sprintf("%+v", cap), "canonical-account") {
		t.Fatal("formatted private cap")
	}
	request := cap.Task().Request
	for _, scope := range []struct{ account, app, id string }{{"legacy-owner", "dsh-test", "core-task"}, {"canonical-account", "other-app", "core-task"}, {"canonical-account", "dsh-test", "other-task"}} {
		if _, err = cap.Consume(scope.account, scope.app, scope.id, request); err == nil {
			t.Fatal("foreign scope consumed")
		}
	}
	changed := request
	changed.Prompt = "other"
	if _, err = cap.Consume("canonical-account", "dsh-test", "core-task", changed); err == nil {
		t.Fatal("changed request consumed")
	}
	var wg sync.WaitGroup
	var won atomic.Int32
	for range 8 {
		wg.Add(1)
		go func(copy QueuedCancellation) {
			defer wg.Done()
			if task, err := copy.Consume("canonical-account", "dsh-test", "core-task", request); err == nil {
				won.Add(1)
				if fmt.Sprint(task.Request.Parameters["whole"]) != "1.0" {
					t.Error("number lost")
				}
			}
		}(cap)
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatal("cap copies consumed more than once", won.Load())
	}
}
func TestQueueCancellationCapabilityRejectsUncertainOrForeignResponse(t *testing.T) {
	for _, mode := range []string{"foreign-app", "foreign-task", "pending", "outcome", "progress", "provider", "text", "result", "error", "resume"} {
		t.Run(mode, func(t *testing.T) {
			task := queuedCancelTask()
			switch mode {
			case "foreign-app":
				task.Request.ApplicationID = "other-app"
			case "foreign-task":
				task.ID = "other-task"
			case "pending":
				task.Status = "pending"
			case "outcome":
				task.Outcome = &protocol.TaskOutcome{Status: "failed", RecordedAt: 1}
			case "progress":
				task.Progress = 1
			case "provider":
				task.ProviderTaskID = "issued"
			case "text":
				task.Text = "partial"
			case "result":
				task.Result = json.RawMessage(`{"partial":true}`)
			case "error":
				task.Error = &protocol.TaskError{Code: "cancelled"}
			case "resume":
				task.CanResume = true
			}
			c, _ := queuedCancelClient(t, task)
			cap, err := c.CancelQueued(context.Background(), "private-session", "core-task")
			if err == nil || cap.AccountID() != "" {
				t.Fatal("unconfirmed response minted cap")
			}
		})
	}
}
