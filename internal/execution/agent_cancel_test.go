package execution

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
)

func TestA2ACancelReceiptsAndLateCompletion(t *testing.T) {
	for _, scenario := range []string{"confirmed", "lost-response", "revoked"} {
		t.Run(scenario, func(t *testing.T) {
			var cancels, sends, cards atomic.Int32
			var late atomic.Bool
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.HasSuffix(r.URL.Path, "agent-card.json") {
					cards.Add(1)
					json.NewEncoder(w).Encode(a2a.AgentCard{Name: "cancel fixture", Version: "1", SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface(server.URL+"/rpc", a2a.TransportProtocolJSONRPC)}})
					return
				}
				var req struct {
					ID     any             `json:"id"`
					Method string          `json:"method"`
					Params json.RawMessage `json:"params"`
				}
				json.NewDecoder(r.Body).Decode(&req)
				task := &a2a.Task{ID: "original", ContextID: "same-context", Status: a2a.TaskStatus{State: a2a.TaskStateInputRequired}}
				if late.Load() {
					task.Status.State = a2a.TaskStateCompleted
					task.Artifacts = []*a2a.Artifact{{ID: "late", Parts: a2a.ContentParts{a2a.NewTextPart("late output")}}}
				}
				var result any = task
				switch req.Method {
				case "SendMessage":
					sends.Add(1)
					result = a2a.StreamResponse{Event: task}
				case "GetTask":
				case "CancelTask":
					cancels.Add(1)
					var input a2a.CancelTaskRequest
					if json.Unmarshal(req.Params, &input) != nil || input.ID != "original" {
						t.Error("cancel replaced original ID")
					}
					if scenario == "lost-response" {
						w.WriteHeader(502)
						return
					}
					task.Status.State = a2a.TaskStateCanceled
				default:
					t.Errorf("unexpected method %s", req.Method)
				}
				json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			}))
			defer server.Close()
			b, r, _ := standardFixture(t, server.URL, "a2a", "chat")
			var revoked atomic.Bool
			b.AuthorizeCredential = func(context.Context, string) error {
				if revoked.Load() {
					return context.Canceled
				}
				return nil
			}
			ctx := taskstore.WithCredential(context.Background(), "current-actor")
			task, err := b.Submit(ctx, r)
			if err != nil {
				t.Fatal(err)
			}
			waitAgent(t, b, task.ID, "waiting_input")
			until := time.Now().Add(time.Second)
			for time.Now().Before(until) {
				b.mu.Lock()
				active := b.active[task.ID] != nil
				b.mu.Unlock()
				if !active {
					break
				}
				time.Sleep(time.Millisecond)
			}
			revoked.Store(scenario == "revoked")
			stopped, err := b.Cancel(ctx, task.ID)
			if scenario == "revoked" {
				if err == nil || cancels.Load() != 0 {
					t.Fatal("revoked actor sent cancel")
				}
				return
			}
			if err != nil || stopped.Status != "cancelled" {
				t.Fatal(stopped.Status, err)
			}
			if scenario == "confirmed" {
				if stopped.Outcome == nil || stopped.Error == nil || stopped.Error.Code != "a2a_cancel_confirmed" {
					t.Fatal("remote acknowledgement missing", stopped.Error)
				}
			} else {
				if stopped.Outcome != nil {
					t.Fatal("lost response confirmed cancellation")
				}
			}
			if _, err = b.Cancel(ctx, task.ID); err != nil {
				t.Fatal(err)
			}
			if cancels.Load() != 1 || sends.Load() != 1 || cards.Load() != 1 {
				t.Fatal("cancel replayed or moved original", cancels.Load(), sends.Load(), cards.Load())
			}
			if scenario == "lost-response" {
				late.Store(true)
				if _, err = b.Reconcile(ctx, task.ID); err != nil {
					t.Fatal(err)
				}
				until = time.Now().Add(3 * time.Second)
				for time.Now().Before(until) {
					current, _ := b.Store.Task(ctx, task.ID)
					if current.Outcome != nil {
						if current.Outcome.Status != "completed" {
							t.Fatal("late completion lost", current.Error)
						}
						return
					}
					time.Sleep(time.Millisecond)
				}
				t.Fatal("late result was not reconciled")
			}
		})
	}
}
