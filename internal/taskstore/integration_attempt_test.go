package taskstore

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func integrationRequest(id string) (Request, IntegrationBinding) {
	return Request{RequestID: id, ApplicationID: "core", Kind: "integration", Capability: "tools", ConnectionID: "synthetic-tool", Model: "tool_api.call", Parameters: map[string]any{"input": map[string]any{}, "expected_revision": 0}}, IntegrationBinding{Version: 1, Kind: "tool_api", Operation: "call", ResourceID: "synthetic-tool", Revision: 0}
}

func TestOnlyNewIntegrationAdmissionGetsOneLiveClaimAndIssue(t *testing.T) {
	s, _ := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	request, binding := integrationRequest("same-approved-action")
	var wg sync.WaitGroup
	var claims atomic.Int32
	var owner *OwnedIntegration
	var mu sync.Mutex
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, candidate, err := s.BeginIntegration(ctx, request, binding)
			if err != nil {
				t.Error(err)
				return
			}
			if candidate != nil {
				claims.Add(1)
				mu.Lock()
				owner = candidate
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if claims.Load() != 1 || owner == nil {
		t.Fatal("admission did not yield one private claim", claims.Load())
	}
	if err := owner.Check(ctx); err == nil {
		t.Fatal("unissued claim could contact a provider")
	}
	if raw, err := json.Marshal(owner); err == nil || len(raw) > 0 {
		t.Fatal("live claim serialized")
	}
	var issued atomic.Int32
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := owner.Issue(ctx); err == nil {
				issued.Add(1)
			}
		}()
	}
	wg.Wait()
	if issued.Load() != 1 {
		t.Fatal("one action could issue multiple times", issued.Load())
	}
	if err := owner.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if err := owner.Observe(ctx, json.RawMessage(`{"confirmed":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := owner.Check(ctx); err == nil {
		t.Fatal("observed task could issue more I/O")
	}
	if err := owner.Observe(ctx, json.RawMessage(`{"confirmed":false}`)); err == nil {
		t.Fatal("conflicting report replaced actual evidence")
	}
	result, err := owner.Settle(ctx, protocol.TaskOutcome{Status: "completed", Result: json.RawMessage(`{"result":"actual"}`)})
	if err != nil || result.Status != "completed" {
		t.Fatal("outcome not delivered", result.Status, err)
	}
	report, err := s.IntegrationReport(ctx, owner.ID())
	if err != nil || report.Phase != "settled" || len(report.Value) != 0 {
		t.Fatal("private preview retained after acknowledged settlement", err)
	}
	if _, next, err := s.BeginIntegration(ctx, request, binding); err != nil || next != nil {
		t.Fatal("retry obtained another execution claim", err)
	}
}

func TestImportedMarkedTaskAndUnknownJournalCannotAcquireExecution(t *testing.T) {
	s, _ := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	request, binding := integrationRequest("imported")
	connection, err := NewIntegrationConnection(binding)
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := s.Admit(ctx, request, connection)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(task)
	current, owner, err := s.BeginIntegration(ctx, request, binding)
	after, _ := json.Marshal(current)
	if err != nil || owner != nil || string(before) != string(after) {
		t.Fatal("imported marker granted execution or rewrote task", err)
	}
	if _, err := s.IntegrationReport(ctx, task.ID); err == nil {
		t.Fatal("marker substituted for a private attempt")
	}
	request.RequestID = "owned"
	_, owner, err = s.BeginIntegration(ctx, request, binding)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := integrationAttemptKey(owner.ID())
	if _, err = s.db.Exec("UPDATE configs SET value=json_set(value,'$.schema_version',2) WHERE id=?", key); err != nil {
		t.Fatal(err)
	}
	if _, err = owner.Issue(ctx); err == nil {
		t.Fatal("unknown journal was adopted")
	}
	var version int
	if err = s.db.QueryRow("SELECT json_extract(value,'$.schema_version') FROM configs WHERE id=?", key).Scan(&version); err != nil || version != 2 {
		t.Fatal("unknown journal was rewritten", err)
	}
}

func TestIntegrationClaimAndEventsRollbackWhenTaskWriteIsIgnored(t *testing.T) {
	s, _ := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	if _, err := s.db.Exec(`CREATE TRIGGER block_claim BEFORE UPDATE ON tasks BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	request, binding := integrationRequest("silent-write-failure")
	_, owner, err := s.BeginIntegration(ctx, request, binding)
	if err == nil || owner != nil {
		t.Fatal("ignored task write acknowledged as a claim")
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM configs WHERE id LIKE '.go-integration-attempt-v1:%'").Scan(&count); err != nil || count != 0 {
		t.Fatal("attempt survived task rollback", count, err)
	}
	if err = s.db.QueryRow("SELECT count(*) FROM events").Scan(&count); err != nil || count != 0 {
		t.Fatal("false running event survived rollback", count, err)
	}
	task, err := s.Find(ctx, "core", "", request.RequestID)
	if err != nil || task.Status != "queued" {
		t.Fatal("original unissued task was rewritten", err)
	}
}

func TestStopBeforeIntegrationIssueBlocksExternalDispatch(t *testing.T) {
	s, _ := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	request, binding := integrationRequest("stop-before-issue")
	_, owner, err := s.BeginIntegration(ctx, request, binding)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Coordinate(ctx, "core", "stop", "operation"); err != nil {
		t.Fatal(err)
	}
	if _, err = owner.Issue(ctx); err == nil {
		t.Fatal("stopped task obtained dispatch")
	}
	if err = owner.Observe(ctx, json.RawMessage(`{"dispatched":false,"complete":false}`)); err != nil {
		t.Fatal(err)
	}
	result, err := owner.Settle(ctx, protocol.TaskOutcome{Status: "failed", Error: &TaskError{Code: "not_issued", Message: "No external call was issued"}})
	if err != nil || result.Status != "cancelled" || result.Outcome == nil || result.Outcome.Status != "failed" {
		t.Fatal("cancellation lost actual unissued receipt", result.Status, err)
	}
	stop, err := s.Coordinate(ctx, "core", "stop", "operation")
	if err != nil || len(stop.Blocked) != 0 {
		t.Fatal("confirmed unissued task still blocked stop", stop, err)
	}
}

func TestIntegrationCancellationPreservesPartialUnknownAndPrivateSnapshot(t *testing.T) {
	s, _ := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	request, binding := integrationRequest("cancel-partial")
	returned, owner, err := s.BeginIntegration(ctx, request, binding)
	if err != nil {
		t.Fatal(err)
	}
	returned.Request.Parameters["expected_revision"] = 99
	returned.Connection[0] = ' '
	if _, err = owner.Issue(ctx); err != nil {
		t.Fatal("caller mutated private request snapshot", err)
	}
	if _, err = owner.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	if err = owner.Check(ctx); err == nil {
		t.Fatal("cancelled attempt could send more calls")
	}
	if err = owner.Observe(ctx, json.RawMessage(`{"complete":false,"partial":"actual output"}`)); err != nil {
		t.Fatal(err)
	}
	partial := json.RawMessage(`{"text":"actual output"}`)
	current, err := owner.Unconfirmed(ctx, partial)
	if err != nil || current.Status != "cancelled" || current.Outcome != nil || string(current.Result) != string(partial) {
		t.Fatal("unknown partial/cancellation was lost", err)
	}
	if err = s.AcknowledgeIntegration(ctx, owner.ID()); err == nil {
		t.Fatal("unknown cancellation was acknowledged as completed")
	}
	stop, err := s.Coordinate(ctx, "core", "stop", "operation")
	if err != nil || len(stop.Blocked) != 1 {
		t.Fatal("unknown result did not block stop", stop, err)
	}
}
