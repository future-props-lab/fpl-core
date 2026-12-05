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

func TestPartialOperationObservationsKeepExactJSONBeforeOutcomeRetention(t *testing.T) {
	for _, mode := range []string{"unconfirmed", "definite-failure"} {
		t.Run(mode, func(t *testing.T) {
			scope, records, id := approvedActionFixture(t, json.RawMessage(`{"tool_name":"fpl_operation:presentation.create_project","arguments":{"body":{"title":"approved"}}}`))
			var calls atomic.Int32
			scope.Operations = operationEffect{ready: true, run: func(context.Context, assistant.OwnedAction) (json.RawMessage, error) {
				calls.Add(1)
				observed := json.RawMessage(`{"observed_id":9007199254740993,"whole":1.0,"nested":{"negative":-9007199254740993,"huge":123456789012345678901234567890,"decimals":[0.0,1.0]},"output":"已确认的部分结果","code":"source-code","message":"source-message"}`)
				if mode == "definite-failure" {
					return observed, fault.New(409, "revision_conflict", "current revision differs")
				}
				return observed, fault.New(503, "operation_unconfirmed", "actual partial result")
			}}
			manager := New()
			defer manager.Close()
			raw, err := manager.Execute(context.Background(), scope, id)
			if err != nil {
				t.Fatal(err)
			}
			expectedStatus, expectedCode := "unknown", "operation_unconfirmed"
			if mode == "definite-failure" {
				expectedStatus, expectedCode = "failed", "revision_conflict"
			}
			var action struct {
				Status string          `json:"status"`
				Result json.RawMessage `json:"result"`
			}
			if err = json.Unmarshal(raw, &action); err != nil {
				t.Fatal(err)
			}
			if action.Status != expectedStatus {
				t.Fatal(string(raw))
			}
			for _, exact := range []string{`"observed_id":9007199254740993`, `"whole":1.0`, `"negative":-9007199254740993`, `"huge":123456789012345678901234567890`, `"decimals":[0.0,1.0]`, `已确认的部分结果`, `"code":"` + expectedCode + `"`} {
				if !strings.Contains(string(action.Result), exact) {
					t.Fatalf("actual observation changed before retention: missing %s in %s", exact, action.Result)
				}
			}
			if strings.Contains(string(action.Result), "source-code") || strings.Contains(string(action.Result), "source-message") {
				t.Fatal("old error-envelope injection behavior changed", string(action.Result))
			}
			detail, err := records.Detail(context.Background(), scope.Conversation)
			if err != nil || len(detail.Actions) != 1 || !strings.Contains(string(detail.Actions[0]), `"observed_id":9007199254740993`) {
				t.Fatal("durable partial result differs", detail, err)
			}
			if _, err = manager.Execute(context.Background(), scope, id); err == nil || calls.Load() != 1 {
				t.Fatal("partial result replayed", calls.Load(), err)
			}
		})
	}
}
