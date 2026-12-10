package assistantturn

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type fakeConnection struct {
	execute func(context.Context, codeagents.DialogueCallbacks) (codeagents.DialogueOutcome, error)
}

func TestConcurrentStartsHaveOneNativeChildAndCloseReapsIt(t *testing.T) {
	scope, _ := fixture(t)
	var calls atomic.Int32
	entered := make(chan struct{})
	m := New(resolver(fakeConnection{execute: func(ctx context.Context, _ codeagents.DialogueCallbacks) (codeagents.DialogueOutcome, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-ctx.Done()
		return codeagents.DialogueOutcome{}, ctx.Err()
	}}), basicPrepare)
	defer m.Close()
	var wg sync.WaitGroup
	var admitted atomic.Int32
	for range 8 {
		wg.Go(func() {
			if _, err := m.Start(context.Background(), scope, json.RawMessage(rawInput)); err == nil {
				admitted.Add(1)
			}
		})
	}
	wg.Wait()
	wait(t, entered)
	if admitted.Load() != 1 || calls.Load() != 1 {
		t.Fatal("duplicate native admission", admitted.Load(), calls.Load())
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if active, err := scope.Records.Active(context.Background()); err != nil || active != nil {
		t.Fatal("close returned before settlement", active, err)
	}
	history, err := scope.Records.History(context.Background(), scope.Conversation)
	if err != nil || len(history) != 1 || runStatus(history[0]) != "interrupted" {
		t.Fatal(history, err)
	}
}

func TestReadOnlyModesCannotReachWriteToolAdapter(t *testing.T) {
	for _, mode := range []string{"plan", "read-only-account"} {
		t.Run(mode, func(t *testing.T) {
			scope, _ := fixture(t)
			var effects atomic.Int32
			checked := make(chan struct{})
			m := New(resolver(fakeConnection{execute: func(ctx context.Context, callbacks codeagents.DialogueCallbacks) (codeagents.DialogueOutcome, error) {
				_, err := callbacks.Tool(ctx, "write_file", json.RawMessage(`{"name":"out.txt","content":"must not write"}`))
				if err == nil {
					return codeagents.DialogueOutcome{}, fmt.Errorf("read-only tool was allowed")
				}
				close(checked)
				return codeagents.DialogueOutcome{Status: "completed"}, nil
			}}), func(context.Context, Scope, assistant.OwnedRun, protocol.AssistantRunDetail, protocol.AssistantRunInput) (Prepared, error) {
				return Prepared{MayWrite: mode != "read-only-account", Tool: func(context.Context, string, json.RawMessage) (codeagents.DialogueToolResult, error) {
					effects.Add(1)
					return codeagents.DialogueToolResult{}, nil
				}}, nil
			})
			defer m.Close()
			raw := json.RawMessage(rawInput)
			if mode == "plan" {
				raw = json.RawMessage(`{"agent_id":"claude-code","mode":"plan"}`)
			}
			if _, err := m.Start(context.Background(), scope, raw); err != nil {
				t.Fatal(err)
			}
			wait(t, checked)
			if err := m.Close(); err != nil || effects.Load() != 0 {
				t.Fatal("write adapter reached", effects.Load(), err)
			}
		})
	}
}

func TestCancelNeverAdoptsUnownedPersistedRun(t *testing.T) {
	scope, _ := fixture(t)
	_, detail, err := scope.Admit(context.Background(), json.RawMessage(rawInput), strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	m := New(nil, nil)
	defer m.Close()
	if _, err = m.Cancel(context.Background(), scope.AccountID, scope.Conversation, id(detail), scope.Records, scope.Authorize); err == nil {
		t.Fatal("persisted ID became a process ownership handle")
	}
	current, err := scope.Records.Run(context.Background(), scope.Conversation, id(detail))
	if err != nil || runStatus(current) != "running" {
		t.Fatal("unowned run modified", current, err)
	}
}

func TestCloseCancelsPreparationBeforeItCanAdmitWork(t *testing.T) {
	scope, _ := fixture(t)
	var admissions atomic.Int32
	original := scope.Admit
	scope.Admit = func(ctx context.Context, raw json.RawMessage, signature string) (assistant.OwnedRun, protocol.AssistantRunDetail, error) {
		admissions.Add(1)
		return original(ctx, raw, signature)
	}
	entered := make(chan struct{})
	m := New(func(ctx context.Context, _ codeagents.DialogueSelection, _ func(context.Context) error) (Connection, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}, basicPrepare)
	done := make(chan error, 1)
	go func() { _, err := m.Start(context.Background(), scope, json.RawMessage(rawInput)); done <- err }()
	wait(t, entered)
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || admissions.Load() != 0 {
		t.Fatal("preparing task admitted after Close", admissions.Load(), err)
	}
	if active, err := scope.Records.Active(context.Background()); err != nil || active != nil {
		t.Fatal("closing preparation wrote a run", active, err)
	}
}

func (fakeConnection) Signature() string { return strings.Repeat("a", 64) }
func (fakeConnection) Recheck(ctx context.Context, authorize func(context.Context) error) error {
	return authorize(ctx)
}
func (c fakeConnection) Execute(ctx context.Context, _ string, _ []string, _ bool, callbacks codeagents.DialogueCallbacks, authorize func(context.Context) error) (codeagents.DialogueOutcome, error) {
	if err := authorize(ctx); err != nil {
		return codeagents.DialogueOutcome{}, err
	}
	return c.execute(ctx, callbacks)
}

const rawInput = `{"agent_id":"claude-code","codex_image_generation":false}`

func fixture(t *testing.T) (Scope, *assistant.Store) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	s, err := assistant.Create(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	r, err := s.Records("synthetic-owner", "synthetic-owner")
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{AccountID: "synthetic-owner", Conversation: c.ID, Records: r, Authorize: func(context.Context) error { return nil }}
	scope.Admit = func(ctx context.Context, raw json.RawMessage, signature string) (assistant.OwnedRun, protocol.AssistantRunDetail, error) {
		return r.AdmitOwnedRun(ctx, c.ID, raw, signature, "manager-test-boot")
	}
	return scope, s
}
func basicPrepare(context.Context, Scope, assistant.OwnedRun, protocol.AssistantRunDetail, protocol.AssistantRunInput) (Prepared, error) {
	return Prepared{MayWrite: true, Tool: func(context.Context, string, json.RawMessage) (codeagents.DialogueToolResult, error) {
		return codeagents.DialogueToolResult{Result: json.RawMessage(`[]`)}, nil
	}}, nil
}
func resolver(c fakeConnection) Resolve {
	return func(context.Context, codeagents.DialogueSelection, func(context.Context) error) (Connection, error) {
		return c, nil
	}
}
func id(detail protocol.AssistantRunDetail) string {
	var v struct {
		ID string `json:"id"`
	}
	json.Unmarshal(detail.Run, &v)
	return v.ID
}
func wait(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(8 * time.Second):
		t.Fatal("owned worker did not settle")
	}
}

func TestSubmittedTurnOutlivesRequestAndSettlesBeforeClose(t *testing.T) {
	scope, _ := fixture(t)
	entered, release, reaped := make(chan struct{}), make(chan struct{}), make(chan struct{})
	m := New(resolver(fakeConnection{execute: func(ctx context.Context, callbacks codeagents.DialogueCallbacks) (codeagents.DialogueOutcome, error) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return codeagents.DialogueOutcome{}, ctx.Err()
		}
		if err := callbacks.Event(ctx, json.RawMessage(`{"kind":"assistant_delta","payload":{"text":"durable reply"},"idempotency_key":"reply"}`)); err != nil {
			return codeagents.DialogueOutcome{}, err
		}
		close(reaped)
		return codeagents.DialogueOutcome{Status: "completed"}, nil
	}}), basicPrepare)
	defer m.Close()
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	ctx, cancel := context.WithCancel(context.Background())
	detail, err := m.Start(ctx, scope, json.RawMessage(rawInput))
	if err != nil {
		t.Fatal(err)
	}
	wait(t, entered)
	cancel()
	if run, err := scope.Records.Run(context.Background(), scope.Conversation, id(detail)); err != nil || runStatus(run) != "running" {
		t.Fatal("request cancellation stopped submitted work", run, err)
	}
	unblock()
	wait(t, reaped)
	// Wait for durable settlement without cancelling the completed fake turn.
	deadline := time.Now().Add(5 * time.Second)
	for {
		run, err := scope.Records.Run(context.Background(), scope.Conversation, id(detail))
		if err != nil {
			t.Fatal(err)
		}
		if runStatus(run) == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run not settled", runStatus(run))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	conversation, err := scope.Records.Detail(context.Background(), scope.Conversation)
	if err != nil || len(conversation.Messages) != 1 || conversation.Messages[0].Content != "durable reply" {
		t.Fatal(conversation, err)
	}
	if _, err = m.Start(context.Background(), scope, json.RawMessage(rawInput)); err == nil {
		t.Fatal("closed manager started execution")
	}
}

func TestCancelKeepsOwnerSlotUntilNativeChildIsReaped(t *testing.T) {
	scope, _ := fixture(t)
	entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	m := New(resolver(fakeConnection{execute: func(ctx context.Context, _ codeagents.DialogueCallbacks) (codeagents.DialogueOutcome, error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		return codeagents.DialogueOutcome{}, ctx.Err()
	}}), basicPrepare)
	defer m.Close()
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	detail, err := m.Start(context.Background(), scope, json.RawMessage(rawInput))
	if err != nil {
		t.Fatal(err)
	}
	wait(t, entered)
	current, err := m.Cancel(context.Background(), scope.AccountID, scope.Conversation, id(detail), scope.Records, scope.Authorize)
	if err != nil || runStatus(current) != "cancelling" {
		t.Fatal(current, err)
	}
	wait(t, cancelled)
	if active, err := scope.Records.Active(context.Background()); err != nil || active == nil {
		t.Fatal("Stop request released active slot", active, err)
	}
	if _, err = m.Start(context.Background(), scope, json.RawMessage(rawInput)); err == nil {
		t.Fatal("second turn admitted before first child reaped")
	}
	unblock()
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	current, err = scope.Records.Run(context.Background(), scope.Conversation, id(detail))
	if err != nil || runStatus(current) != "cancelled" {
		t.Fatal(current, err)
	}
}

func TestPreparationFailureAndUnknownOutcomeDoNotRestart(t *testing.T) {
	for _, kind := range []string{"prepare-failure", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			scope, _ := fixture(t)
			var calls atomic.Int32
			m := New(resolver(fakeConnection{execute: func(context.Context, codeagents.DialogueCallbacks) (codeagents.DialogueOutcome, error) {
				calls.Add(1)
				return codeagents.DialogueOutcome{Status: "unknown"}, nil
			}}), func(ctx context.Context, s Scope, o assistant.OwnedRun, d protocol.AssistantRunDetail, i protocol.AssistantRunInput) (Prepared, error) {
				if kind == "prepare-failure" {
					return Prepared{}, fmt.Errorf("synthetic private path must not leak")
				}
				return basicPrepare(ctx, s, o, d, i)
			})
			detail, err := m.Start(context.Background(), scope, json.RawMessage(rawInput))
			if err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				current, err := scope.Records.Run(context.Background(), scope.Conversation, id(detail))
				if err != nil {
					t.Fatal(err)
				}
				if runStatus(current) != "running" {
					want := "failed"
					count := int32(0)
					if kind == "unknown" {
						want = "interrupted"
						count = 1
					}
					if runStatus(current) != want || calls.Load() != count || strings.Contains(string(current.Run), "private path") {
						t.Fatal(current, calls.Load())
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("turn not settled")
				}
				time.Sleep(5 * time.Millisecond)
			}
			if err = m.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
