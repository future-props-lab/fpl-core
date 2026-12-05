package assistantaction

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/assistant"
)

type integrationEffect struct {
	ready bool
	run   func(context.Context, assistant.OwnedAction) (json.RawMessage, string, error)
}

func (p integrationEffect) Available(context.Context, string) bool { return p.ready }
func (p integrationEffect) Execute(ctx context.Context, o assistant.OwnedAction) (json.RawMessage, string, error) {
	return p.run(ctx, o)
}

func TestApprovedIntegrationKeepsControllerStatusAndExactResultWithoutReplay(t *testing.T) {
	for _, status := range []string{"completed", "failed", "unknown", "unavailable"} {
		t.Run(status, func(t *testing.T) {
			scope, records, id := approvedActionFixture(t, json.RawMessage(`{"tool_name":"tool_api:synthetic","arguments":{"input":{"id":9007199254740993},"revision":0}}`))
			var calls atomic.Int32
			scope.Integrations = integrationEffect{ready: status != "unavailable", run: func(ctx context.Context, o assistant.OwnedAction) (json.RawMessage, string, error) {
				calls.Add(1)
				if err := o.CheckRunning(ctx); err != nil {
					t.Error(err)
				}
				return json.RawMessage(`{"task_id":"owned-integration","result":{"id":9007199254740993,"whole":1.0}}`), status, nil
			}}
			m := New()
			defer m.Close()
			raw, err := m.Execute(context.Background(), scope, id)
			if status == "unavailable" {
				if err == nil || calls.Load() != 0 {
					t.Fatal("unavailable integration claimed", err)
				}
				detail, e := records.Detail(context.Background(), scope.Conversation)
				if e != nil || !strings.Contains(string(detail.Actions[0]), `"status":"approved"`) {
					t.Fatal("missing port consumed approval", e)
				}
				return
			}
			var action struct {
				Status string
				Result json.RawMessage
			}
			if e := json.Unmarshal(raw, &action); e != nil || err != nil || action.Status != status || calls.Load() != 1 || !strings.Contains(string(action.Result), "9007199254740993") || !strings.Contains(string(action.Result), "1.0") {
				t.Fatal("controller fact changed", string(raw), err, e)
			}
			if _, err = m.Execute(context.Background(), scope, id); err == nil || calls.Load() != 1 {
				t.Fatal("approved integration replayed", err, calls.Load())
			}
		})
	}
}

func TestIntegrationActionTransportLossDoesNotCancelPrivateExecution(t *testing.T) {
	scope, _, id := approvedActionFixture(t, json.RawMessage(`{"tool_name":"mcp:synthetic:echo","arguments":{"input":{},"revision":0}}`))
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	scope.Integrations = integrationEffect{ready: true, run: func(ctx context.Context, o assistant.OwnedAction) (json.RawMessage, string, error) {
		calls.Add(1)
		close(entered)
		select {
		case <-release:
			return json.RawMessage(`{"task_id":"actual-result"}`), "completed", nil
		case <-ctx.Done():
			return nil, "unknown", ctx.Err()
		}
	}}
	m := New()
	defer m.Close()
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	go func() { _, err := m.Execute(ctx, scope, id); finished <- err }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("did not start")
	}
	cancel()
	if err := <-finished; err != context.Canceled {
		t.Fatal(err)
	}
	m.mu.Lock()
	job := m.entries[key{scope.AccountID, scope.Conversation, id}]
	m.mu.Unlock()
	if job == nil {
		t.Fatal("caller cancellation retired effect")
	}
	select {
	case <-job.done:
		t.Fatal("transport loss cancelled private driver")
	default:
	}
	close(release)
	select {
	case <-job.done:
	case <-time.After(3 * time.Second):
		t.Fatal("result not settled")
	}
	if job.err != nil || !strings.Contains(string(job.result), `"status":"completed"`) || calls.Load() != 1 {
		t.Fatal(string(job.result), job.err)
	}
}
