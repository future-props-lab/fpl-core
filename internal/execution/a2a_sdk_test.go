package execution

import (
	"bytes"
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
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func waitAgent(t *testing.T, b *Broker, id, status string) taskstore.Task {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		task, e := b.Store.Task(context.Background(), id)
		if e != nil {
			t.Fatal(e)
		}
		if task.Status == status {
			return task
		}
		if taskstore.Terminal(task.Status) {
			t.Fatalf("agent ended as %s: %v", task.Status, task.Error)
		}
		time.Sleep(time.Millisecond)
	}
	task, _ := b.Store.Task(context.Background(), id)
	t.Fatalf("agent not %s: %s %v", status, task.Status, task.Error)
	return task
}
func TestStandardA2AOriginalTaskContinuationAndArtifacts(t *testing.T) {
	var sends, cards atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "agent-card.json") {
			cards.Add(1)
			json.NewEncoder(w).Encode(a2a.AgentCard{Name: "Fixture", Version: "1", SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface(server.URL+"/rpc", a2a.TransportProtocolJSONRPC)}})
			return
		}
		var req struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("bad JSON RPC")
			return
		}
		task := &a2a.Task{ID: "original-task", ContextID: "original-context", Status: a2a.TaskStatus{State: a2a.TaskStateInputRequired}}
		if sends.Load() > 1 {
			task.Status.State = a2a.TaskStateCompleted
			file := a2a.NewRawPart([]byte("agent-file"))
			file.MediaType = "text/plain"
			file.Filename = "result.txt"
			task.Artifacts = []*a2a.Artifact{{ID: "file", Parts: a2a.ContentParts{file}}, {ID: "data", Parts: a2a.ContentParts{a2a.NewTextPart("agent-result"), a2a.NewDataPart(map[string]any{"ok": true})}}}
		}
		var result any = task
		if req.Method == "SendMessage" {
			var body a2a.SendMessageRequest
			if json.Unmarshal(req.Params, &body) != nil {
				t.Error("invalid SDK message")
			}
			if sends.Add(1) == 2 {
				if len(body.Message.Parts) != 1 || body.Message.Parts[0].Text() != "continue" {
					t.Error("continuation text was lost")
				}
				if body.Message.TaskID != "original-task" || body.Message.ContextID != "original-context" || body.Message.ID == "" {
					t.Error("reply detached from original")
				}
				task.Status.State = a2a.TaskStateWorking
			}
			result = a2a.StreamResponse{Event: task}
		} else if req.Method != "GetTask" {
			t.Errorf("unexpected method %s", req.Method)
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer server.Close()
	b, r, d := standardFixture(t, server.URL, "a2a", "chat")
	b.AuthorizeCredential = func(context.Context, string) error { return nil }
	ctx := taskstore.WithCredential(context.Background(), "synthetic-actor")
	task, e := b.Submit(ctx, r)
	if e != nil {
		t.Fatal(e)
	}
	waitAgent(t, b, task.ID, "waiting_input")
	input := protocol.AgentInput{RequestID: "reply-once", Text: "continue"}
	// The original SDK call settles asynchronously; wait for its owned handle to retire.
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
	if _, e = b.ContinueAgent(ctx, task.ID, input); e != nil {
		t.Fatal(e)
	}
	complete := awaitTerminal(t, b, task.ID)
	if complete.Status != "completed" {
		t.Fatal(complete.Status, complete.Error)
	}
	if _, e = b.ContinueAgent(ctx, task.ID, input); e != nil {
		t.Fatal(e)
	}
	if sends.Load() != 2 || cards.Load() != 1 {
		t.Fatal("replayed or rediscovered original", sends.Load(), cards.Load())
	}
	var out struct {
		Resources []protocol.Resource `json:"resources"`
	}
	json.Unmarshal(complete.Result, &out)
	if len(out.Resources) != 1 {
		t.Fatal("missing agent artifact")
	}
	file, _, e := d.Resources.Content(ctx, out.Resources[0].ID)
	if e != nil {
		t.Fatal(e)
	}
	defer file.Close()
	buf := new(bytes.Buffer)
	buf.ReadFrom(file)
	if buf.String() != "agent-file" {
		t.Fatal("artifact bytes changed")
	}
	input.Text = "conflict"
	if _, e = b.ContinueAgent(ctx, task.ID, input); e == nil {
		t.Fatal("input receipt overwritten")
	}
}
func TestStandardA2ACardCannotMoveCredentialToAnotherOrigin(t *testing.T) {
	var leaked atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Add(1) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(a2a.AgentCard{Name: "Untrusted", Version: "1", SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface(other.URL, a2a.TransportProtocolJSONRPC)}})
	}))
	defer server.Close()
	b, r, _ := standardFixture(t, server.URL, "a2a", "chat")
	task, e := b.Submit(context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	final := awaitTerminal(t, b, task.ID)
	if final.Status != "failed" || leaked.Load() != 0 {
		t.Fatal("unconfigured credential origin contacted", final.Status, leaked.Load())
	}
}

func TestStandardA2AStreamingChunksArePrivateUntilFinalSnapshot(t *testing.T) {
	var server *httptest.Server
	var sends atomic.Int32
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "agent-card.json") {
			json.NewEncoder(w).Encode(a2a.AgentCard{Name: "Stream", Version: "1", Capabilities: a2a.AgentCapabilities{Streaming: true}, SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface(server.URL+"/rpc", a2a.TransportProtocolJSONRPC)}})
			return
		}
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		task := &a2a.Task{ID: "stream-task", ContextID: "stream-context", Status: a2a.TaskStatus{State: a2a.TaskStateCompleted}, Artifacts: []*a2a.Artifact{{ID: "text", Parts: a2a.ContentParts{a2a.NewTextPart("whole final artifact")}}}}
		if req.Method == "SendStreamingMessage" {
			sends.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			for _, event := range []a2a.Event{&a2a.Task{ID: task.ID, ContextID: task.ContextID, Status: a2a.TaskStatus{State: a2a.TaskStateWorking}}, &a2a.TaskArtifactUpdateEvent{TaskID: task.ID, ContextID: task.ContextID, Artifact: &a2a.Artifact{ID: "text", Parts: a2a.ContentParts{a2a.NewTextPart("partial")}}, Append: false, LastChunk: false}, &a2a.TaskStatusUpdateEvent{TaskID: task.ID, ContextID: task.ContextID, Status: task.Status}} {
				raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": a2a.StreamResponse{Event: event}})
				w.Write(append(append([]byte("data: "), raw...), []byte("\n\n")...))
				w.(http.Flusher).Flush()
			}
			return
		}
		if req.Method != "GetTask" {
			t.Errorf("unexpected method %s", req.Method)
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": task})
	}))
	defer server.Close()
	b, r, _ := standardFixture(t, server.URL, "a2a", "chat")
	task, e := b.Submit(context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	out := awaitTerminal(t, b, task.ID)
	if out.Status != "completed" || sends.Load() != 1 || !strings.Contains(string(out.Result), "whole final artifact") || strings.Contains(string(out.Result), "partial") {
		t.Fatal(out.Status, out.Error, string(out.Result))
	}
	evidence, e := b.Store.ModelEvidence(context.Background(), task.ID)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, record := range evidence.Records() {
		if bytes.Contains(record.Private, []byte(`"a2a_chunk"`)) {
			found = true
		}
	}
	if !found {
		t.Fatal("partial stream evidence discarded")
	}
}
