package assistantaction

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type operationEffect struct {
	ready bool
	run   func(context.Context, assistant.OwnedAction) (json.RawMessage, error)
}

func (p operationEffect) Available(context.Context, string) bool { return p.ready }
func (p operationEffect) Execute(ctx context.Context, o assistant.OwnedAction) (json.RawMessage, error) {
	return p.run(ctx, o)
}
func TestApprovedProviderEffectsKeepOwnershipAndUnknownResultsWithoutReplay(t *testing.T) {
	for _, state := range []string{"completed", "failed", "unknown", "unavailable"} {
		t.Run(state, func(t *testing.T) {
			scope, records, id := approvedActionFixture(t, json.RawMessage(`{"tool_name":"fpl_operation:presentation.create_project","arguments":{"body":{"title":"approved"}}}`))
			var calls atomic.Int32
			scope.Operations = operationEffect{ready: state != "unavailable", run: func(ctx context.Context, owned assistant.OwnedAction) (json.RawMessage, error) {
				calls.Add(1)
				call, err := owned.PreparedOperation(ctx, "owner")
				if err != nil || call.RequestID != id || call.Operation != "presentation.create_project" {
					t.Error("private operation binding", call, err)
				}
				switch state {
				case "unknown":
					return nil, fault.New(503, "operation_unconfirmed", "lost reply")
				case "failed":
					return nil, fault.New(409, "revision_conflict", "changed revision")
				}
				return json.RawMessage(`{"status_code":200,"result":{"title":"approved"}}`), nil
			}}
			m := New()
			defer m.Close()
			ctx := context.Background()
			raw, err := m.Execute(ctx, scope, id)
			if state == "unavailable" {
				if err == nil || calls.Load() != 0 {
					t.Fatal("unavailable effect claimed", err)
				}
				detail, err := records.Detail(ctx, scope.Conversation)
				if err != nil || len(detail.Actions) != 1 || !strings.Contains(string(detail.Actions[0]), `"status":"approved"`) {
					t.Fatal(detail, err)
				}

				return
			}
			var action struct {
				Status string          `json:"status"`
				Result json.RawMessage `json:"result"`
			}
			json.Unmarshal(raw, &action)
			if err != nil || action.Status != state || calls.Load() != 1 {
				t.Fatal(string(raw), calls.Load(), err)
			}
			if _, err = m.Execute(ctx, scope, id); err == nil || calls.Load() != 1 {
				t.Fatal("terminal provider action replayed", calls.Load(), err)
			}
		})
	}
}
