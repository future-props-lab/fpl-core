package integrationrun

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/integrations"
)

func TestRejectedCallRetainsFailureWithoutPreparingOrBecomingExecutableLater(t *testing.T) {
	m, _, _, config, id, authority := fixture(t, "http://127.0.0.1:1/unused")
	if _, err := config.Mutate(context.Background(), "tool-apis", "update", id, json.RawMessage(`{"name":"Synthetic","url":"http://127.0.0.1:1/unused","enabled":false,"expected_revision":0}`)); err != nil {
		t.Fatal(err)
	}
	var prepared atomic.Int32
	m.deps.Preparer = prepareFunc(func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error) {
		prepared.Add(1)
		return invokeFunc(func(context.Context, func(context.Context) error) (Observation, error) {
			return Observation{Complete: true, OK: true, Result: json.RawMessage(`{"actual":true}`)}, nil
		}), nil
	})
	r := request(id)
	r.ExpectedRevision = 1
	_, h, err := m.Start(context.Background(), authority, r)
	if err != nil {
		t.Fatal(err)
	}
	result := wait(t, h)
	if result.Task.Status != "failed" || result.Task.Outcome == nil || result.Task.Outcome.Error.Code != "integration_disabled" || prepared.Load() != 0 {
		t.Fatal(result.Task, prepared.Load())
	}
	raw, _ := json.Marshal(result.Task)
	if strings.Contains(string(raw), "synthetic-private-credential") {
		t.Fatal("rejected call exposed unprepared credentials", string(raw))
	}
	// Each waiter owns its returned maps and raw result bytes.
	result.Task.Request.Parameters["native_input_sha256"] = "changed-by-caller"
	second := wait(t, h)
	if second.Task.Request.Parameters["native_input_sha256"] == "changed-by-caller" {
		t.Fatal("waiters shared mutable state")
	}
	if _, err = config.Mutate(context.Background(), "tool-apis", "update", id, json.RawMessage(`{"name":"Synthetic","url":"http://127.0.0.1:1/unused","enabled":true,"expected_revision":1}`)); err != nil {
		t.Fatal(err)
	}
	retried, h, err := m.Start(context.Background(), authority, r)
	if err != nil || h != nil || retried.ID != result.Task.ID || prepared.Load() != 0 {
		t.Fatal("enabling made failed request executable", retried, err)
	}
	r.RequestID = "stale-revision-call"
	_, h, err = m.Start(context.Background(), authority, r)
	if err != nil {
		t.Fatal(err)
	}
	stale := wait(t, h)
	if stale.Task.Status != "failed" || stale.Task.Error.Code != "revision_conflict" || prepared.Load() != 0 {
		t.Fatal("stale call not recorded as rejected", fmt.Sprint(stale.Task))
	}
}
