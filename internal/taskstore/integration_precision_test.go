package taskstore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestOwnedIntegrationRoundTripKeepsExactInputAndOutcomeNumbers(t *testing.T) {
	s, _ := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	request, binding := integrationRequest("precise-native-integration")
	request.Parameters["input"] = map[string]any{"id": json.Number("9007199254740993"), "scale": json.Number("1.0")}
	task, owner, err := s.BeginIntegration(ctx, request, binding)
	if err != nil || owner == nil {
		t.Fatal("precise input did not obtain its own claim", err)
	}
	if _, err = owner.Issue(ctx); err != nil {
		t.Fatal("storage round trip changed input binding", err)
	}
	actual := json.RawMessage(`{"id":9007199254740993,"scale":1.0}`)
	if err = owner.Observe(ctx, actual); err != nil {
		t.Fatal(err)
	}
	settled, err := owner.Settle(ctx, protocol.TaskOutcome{Status: "completed", Result: actual})
	if err != nil || settled.Outcome == nil {
		t.Fatal("precise outcome did not settle", err)
	}
	read, err := s.Task(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(read)
	if err != nil || strings.Contains(string(raw), "9007199254740992") || !strings.Contains(string(raw), `"scale":1.0`) || !strings.Contains(string(raw), `"id":9007199254740993`) {
		t.Fatal("input/outcome numeric precision lost", string(raw), err)
	}
	if _, repeated, err := s.BeginIntegration(ctx, request, binding); err != nil || repeated != nil {
		t.Fatal("same precise request was replayed or conflicted", err)
	}
}
