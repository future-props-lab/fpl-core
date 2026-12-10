package assistantaction

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type scriptFunc func(context.Context, protocol.AssistantScriptPlan, func(context.Context, string) error, func(context.Context) error) (protocol.AssistantScriptResult, error)

func (scriptFunc) ScriptAvailable() bool { return true }
func (f scriptFunc) RunScript(ctx context.Context, plan protocol.AssistantScriptPlan, output func(context.Context, string) error, check func(context.Context) error) (protocol.AssistantScriptResult, error) {
	return f(ctx, plan, output, check)
}
func TestDisconnectedScriptStreamDoesNotCancelSubmittedEffect(t *testing.T) {
	hash := sha256.Sum256([]byte("printf proof"))
	proposal, _ := json.Marshal(map[string]any{"tool_name": "run_script", "arguments": map[string]any{"kind": "shell", "command": "printf proof", "sha256": hex.EncodeToString(hash[:])}})
	scope, records, id := approvedActionFixture(t, proposal)
	release := make(chan struct{})
	progress := make(chan string, 1)
	scope.Scripts = scriptFunc(func(ctx context.Context, plan protocol.AssistantScriptPlan, output func(context.Context, string) error, check func(context.Context) error) (protocol.AssistantScriptResult, error) {
		if err := check(ctx); err != nil {
			return protocol.AssistantScriptResult{}, err
		}
		if err := output(ctx, "first"); err != nil {
			return protocol.AssistantScriptResult{}, err
		}
		select {
		case <-release:
		case <-ctx.Done():
			return protocol.AssistantScriptResult{ExitCode: -1, Output: "first"}, ctx.Err()
		}
		output(ctx, "tail")
		return protocol.AssistantScriptResult{Output: "firsttail"}, nil
	})
	m := New()
	defer m.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := m.Stream(ctx, scope, id, func(text string) error { progress <- text; return nil })
		done <- err
	}()
	select {
	case text := <-progress:
		if text != "first" {
			t.Fatal(text)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("no live progress")
	}
	m.mu.Lock()
	task := m.entries[key{scope.AccountID, scope.Conversation, id}]
	m.mu.Unlock()
	if task == nil {
		t.Fatal("script ended before stream disconnected")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
	select {
	case <-task.done:
	case <-time.After(4 * time.Second):
		t.Fatal("submitted script did not finish")
	}
	detail, err := records.Detail(context.Background(), scope.Conversation)
	if err != nil || !strings.Contains(string(detail.Actions[0]), `"status":"completed"`) || !strings.Contains(string(detail.Actions[0]), `"output":"firsttail"`) {
		t.Fatal(detail, err)
	}
}
func TestUnconfirmedScriptKeepsPartialOutputAndCannotBeReplayed(t *testing.T) {
	hash := sha256.Sum256([]byte("printf proof"))
	proposal, _ := json.Marshal(map[string]any{"tool_name": "run_script", "arguments": map[string]any{"kind": "shell", "command": "printf proof", "sha256": hex.EncodeToString(hash[:])}})
	scope, records, id := approvedActionFixture(t, proposal)
	scope.Scripts = scriptFunc(func(context.Context, protocol.AssistantScriptPlan, func(context.Context, string) error, func(context.Context) error) (protocol.AssistantScriptResult, error) {
		return protocol.AssistantScriptResult{ExitCode: -1, Output: "confirmed partial"}, fault.New(503, "operation_unconfirmed", "unknown")
	})
	m := New()
	defer m.Close()
	out, err := m.Execute(context.Background(), scope, id)
	if err != nil || !strings.Contains(string(out), `"status":"unknown"`) || !strings.Contains(string(out), "confirmed partial") {
		t.Fatal(string(out), err)
	}
	if _, err = m.Execute(context.Background(), scope, id); err == nil {
		t.Fatal("unknown script replayed")
	}
	detail, _ := records.Detail(context.Background(), scope.Conversation)
	if len(detail.Actions) != 1 {
		t.Fatal(detail)
	}
}
