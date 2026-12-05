package assistantaction

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/assistant"
)

func actionFixture(t *testing.T) (Scope, assistant.Records, string) {
	return approvedActionFixture(t, json.RawMessage(`{"tool_name":"write_work_file","arguments":{"name":"out.txt","content":"committed output"}}`))
}
func approvedActionFixture(t *testing.T, proposal json.RawMessage) (Scope, assistant.Records, string) {
	t.Helper()
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	store, err := assistant.Create(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	records, _ := store.Records("owner", "owner")
	c, _ := records.Create(ctx)
	raw, err := records.Propose(ctx, c.ID, proposal)
	if err != nil {
		t.Fatal(err)
	}
	var a struct {
		ID  string `json:"id"`
		SHA string `json:"arguments_sha256"`
	}
	json.Unmarshal(raw, &a)
	body, _ := json.Marshal(map[string]any{"approve": true, "arguments_sha256": a.SHA})
	if _, err = records.Decide(ctx, c.ID, a.ID, body); err != nil {
		t.Fatal(err)
	}
	scope := Scope{AccountID: "owner", Conversation: c.ID, Authorize: func(context.Context) error { return nil }}
	scope.Claim = func(ctx context.Context, id string, available func(string) bool) (assistant.OwnedAction, json.RawMessage, error) {
		return records.ClaimApprovedAction(ctx, c.ID, id, "manager-boot", available)
	}
	return scope, records, a.ID
}
func TestActionOutlivesDisconnectedCallerAndSettlesOnce(t *testing.T) {
	scope, records, id := actionFixture(t)
	block := atomic.Bool{}
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	auth := func(ctx context.Context) error {
		if block.Load() {
			select {
			case entered <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	scope.Authorize = auth
	scope.Claim = func(ctx context.Context, id string, available func(string) bool) (assistant.OwnedAction, json.RawMessage, error) {
		owned, out, err := records.WithAuthorization(auth).ClaimApprovedAction(ctx, scope.Conversation, id, "boot", available)
		block.Store(true)
		return owned, out, err
	}
	m := New()
	defer m.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := m.Execute(ctx, scope, id); done <- err }()
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		t.Fatal("effect never began")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	m.mu.Lock()
	task := m.entries[key{scope.AccountID, scope.Conversation, id}]
	m.mu.Unlock()
	if task == nil {
		t.Fatal("effect lost ownership before release")
	}
	close(release)
	select {
	case <-task.done:
	case <-time.After(4 * time.Second):
		t.Fatal("disconnected effect did not settle")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	detail, err := records.Detail(context.Background(), scope.Conversation)
	if err != nil || len(detail.Actions) != 1 || !strings.Contains(string(detail.Actions[0]), `"status":"completed"`) {
		t.Fatal(detail, err)
	}
	files, err := records.FileList(context.Background(), scope.Conversation)
	if err != nil || len(files) != 1 || files[0].Name != "out.txt" {
		t.Fatal(files, err)
	}
	if _, err = m.Execute(context.Background(), scope, id); err == nil {
		t.Fatal("closed executor accepted replay")
	}
}
func TestCloseCancelsUncommittedPreparationAndWaitsForIt(t *testing.T) {
	scope, records, id := actionFixture(t)
	entered := make(chan struct{})
	scope.Claim = func(ctx context.Context, _ string, _ func(string) bool) (assistant.OwnedAction, json.RawMessage, error) {
		close(entered)
		<-ctx.Done()
		return assistant.OwnedAction{}, nil, ctx.Err()
	}
	m := New()
	done := make(chan error, 1)
	go func() { _, err := m.Execute(context.Background(), scope, id); done <- err }()
	<-entered
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	files, err := records.FileList(context.Background(), scope.Conversation)
	if err != nil || len(files) != 0 {
		t.Fatal("cancelled prepare wrote output", files, err)
	}
	detail, _ := records.Detail(context.Background(), scope.Conversation)
	if !strings.Contains(string(detail.Actions[0]), `"status":"approved"`) {
		t.Fatal("preparation claimed operation", string(detail.Actions[0]))
	}
}
