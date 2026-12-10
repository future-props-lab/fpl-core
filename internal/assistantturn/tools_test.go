package assistantturn

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type operationFixture struct {
	reads  int
	revoke func()
}

func (o *operationFixture) Catalog(context.Context, string) ([]protocol.AssistantOperationDescriptor, error) {
	return []protocol.AssistantOperationDescriptor{{ID: "presentation.projects", Resource: "presentation", Method: "GET", Path: "/v1/projects", Summary: "真实项目", RequestSchema: map[string]any{"type": "object"}}}, nil
}
func (o *operationFixture) Read(context.Context, protocol.AssistantOperationCall) (protocol.AssistantOperationResult, error) {
	o.reads++
	if o.revoke != nil {
		o.revoke()
	}
	return protocol.AssistantOperationResult{Status: 200, Result: json.RawMessage(`{"items":[{"id":"actual"}]}`)}, nil
}
func preparedFixture(t *testing.T) (Scope, assistant.OwnedRun, Prepared) {
	t.Helper()
	s, _ := fixture(t)
	s.MayWrite = true
	owned, d, err := s.Admit(context.Background(), json.RawMessage(rawInput), strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	input, err := assistant.ParseRunInput(json.RawMessage(rawInput))
	if err != nil {
		t.Fatal(err)
	}
	p, err := PrepareTools(context.Background(), s, owned, d, input, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, owned, p
}
func TestToolsPreserveOperationEnvelopeAndReadActualProvider(t *testing.T) {
	s, owned, _ := preparedFixture(t)
	ops := &operationFixture{}
	s.Operations = ops
	tools := turnTools{scope: s, owned: owned, input: protocol.AssistantRunInput{Mode: "agent"}}
	ctx := context.Background()
	summary, err := tools.call(ctx, "operations", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var rows struct {
		Items []map[string]any `json:"items"`
	}
	if err = json.Unmarshal(summary.Result, &rows); err != nil || len(rows.Items) != 1 || rows.Items[0]["path"] != nil {
		t.Fatal(string(summary.Result), err)
	}
	full, err := tools.call(ctx, "operations", json.RawMessage(`{"resource":"presentation"}`))
	if err != nil || !strings.Contains(string(full.Result), "request_schema") {
		t.Fatal(string(full.Result), err)
	}
	out, err := tools.call(ctx, "call", json.RawMessage(`{"operation":"presentation.projects","arguments":{}}`))
	if err != nil || !strings.Contains(string(out.Result), "actual") || ops.reads != 1 {
		t.Fatal(string(out.Result), ops.reads, err)
	}
	if _, err = tools.call(ctx, "call", json.RawMessage(`{"operation":"presentation.unknown","arguments":{}}`)); err == nil || ops.reads != 1 {
		t.Fatal("unknown operation forwarded")
	}
	revoked := false
	ops.revoke = func() { revoked = true }
	tools.scope.Authorize = func(context.Context) error {
		if revoked {
			return fmt.Errorf("revoked")
		}
		return nil
	}
	if _, err = tools.call(ctx, "call", json.RawMessage(`{"operation":"presentation.projects","arguments":{}}`)); err == nil {
		t.Fatal("late revoke returned provider data")
	}
}
func TestToolsPauseOnQuestionAndWriteProposalWithoutExecutingEffect(t *testing.T) {
	for _, name := range []string{"ask_user", "write_file"} {
		t.Run(name, func(t *testing.T) {
			s, _, p := preparedFixture(t)
			args := json.RawMessage(`{"prompt":"选择下一步","options":["A","B"]}`)
			if name == "write_file" {
				args = json.RawMessage(`{"name":"out.txt","content":"审批之后才写"}`)
			}
			result, err := p.Tool(context.Background(), name, args)
			if err != nil || !result.Paused {
				t.Fatal(string(result.Result), err)
			}
			if _, err = p.Tool(context.Background(), "files", json.RawMessage(`{}`)); err == nil {
				t.Fatal("paused turn continued")
			}
			files, err := s.Records.FileList(context.Background(), s.Conversation)
			if err != nil {
				t.Fatal(err)
			}
			encoded, _ := json.Marshal(files)
			if strings.Contains(string(encoded), "out.txt") {
				t.Fatal("proposal executed file effect")
			}
		})
	}
}
