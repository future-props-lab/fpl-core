package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestForkSnapshotFiltersReferencesPreservesOrderAndIdempotency(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	if _, err := r.Fork(ctx, c.ID, "missing", "not-a-uuid"); err == nil {
		t.Fatal("invalid fork request id accepted")
	}
	_, err := s.db.ExecContext(ctx, "UPDATE amadeus_conversations SET executor_kind='legacy-pi',title=?,agent_id='codex',model_id='chosen' WHERE id=?", strings.Repeat("字", 120), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	refs := []protocol.AssistantReference{{ID: "saved", Application: "app", Name: "saved", Target: &protocol.AssistantTarget{ProjectResource: "visual", ProjectID: "allowed", ElementKind: "node", ElementID: "n"}}, {ID: "private", Application: "app", Name: "foreign", Target: &protocol.AssistantTarget{ProjectResource: "visual", ProjectID: "denied", ElementKind: "node", ElementID: "n"}}, {ID: "draft", Application: "app", Name: "unsaved", Target: &protocol.AssistantTarget{ProjectResource: "visual", ProjectID: "draft", Unsaved: true, ElementKind: "node", ElementID: "n"}}, {ID: "free", Application: "app", Name: "no-target"}}
	encoded, _ := json.Marshal(refs)
	for _, row := range []struct{ id, role string }{{"a", "user"}, {"b", "tool"}, {"c", "assistant"}, {"d", "user"}} {
		_, err = s.db.ExecContext(ctx, "INSERT INTO amadeus_messages(id,conversation_id,owner_user_id,role,content,references_json,run_id,status,created_at,pinned) VALUES(?,?,? ,?,?,?,NULL,'completed','2026-12-05 00:00:00.000000',1)", row.id, c.ID, r.owner, row.role, row.id, string(encoded))
		if err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	r = r.WithProjectReader(func(ctx context.Context, resource, id string) (bool, error) {
		calls.Add(1)
		if id == "draft" {
			t.Error("unsaved reference queried")
		}
		return id == "allowed", nil
	})
	const request = "d458c13c-9e85-4200-bd72-c856d9959205"
	var wg sync.WaitGroup
	results := make(chan string, 8)
	for range 8 {
		wg.Go(func() {
			out, e := r.Fork(ctx, c.ID, "c", request)
			if e != nil {
				t.Error(e)
				return
			}
			results <- out.ID
		})
	}
	wg.Wait()
	close(results)
	branch := ""
	for id := range results {
		if branch == "" {
			branch = id
		}
		if branch != id {
			t.Fatal("duplicate branches")
		}
	}
	d, err := r.Detail(ctx, branch)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Messages) != 2 || d.Messages[0].Content != "a" || d.Messages[1].Content != "c" || d.Messages[0].CreatedAt >= d.Messages[1].CreatedAt || d.Conversation.ExecutorKind != "code-agent" || d.Conversation.Title != strings.Repeat("字", 115)+" · 分叉" || d.Conversation.Revision != 0 || d.Conversation.AgentID == nil || *d.Conversation.AgentID != "codex" {
		t.Fatalf("%+v", d)
	}
	for _, m := range d.Messages {
		var refs []protocol.AssistantReference
		json.Unmarshal(m.References, &refs)
		if len(refs) != 1 || refs[0].ID != "saved" || m.Pinned || m.RunID != nil {
			t.Fatal(m)
		}
	}
	r = r.WithProjectReader(func(context.Context, string, string) (bool, error) {
		t.Fatal("receipt retry checked provider again")
		return false, nil
	})
	if again, e := r.Fork(ctx, c.ID, "c", request); e != nil || again.ID != branch {
		t.Fatal(again, e)
	}
	_, err = r.Fork(ctx, c.ID, "a", request)
	requireCode(t, err, "idempotency_conflict")
	other, _ := s.Records("other", "other")
	_, err = other.Fork(ctx, c.ID, "c", request)
	requireCode(t, err, "not_found")
}

func TestForkExternalChecksHaveNoWriteLockAndLateRevocationRollsBack(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	d, err := r.AddMessage(ctx, c.ID, protocol.ConversationMessageIn{ExpectedRevision: revision(0), Role: "user", Content: "saved", References: []protocol.AssistantReference{{ID: "r", Application: "app", Name: "node", Target: &protocol.AssistantTarget{ProjectResource: "visual", ProjectID: "owned", ElementKind: "node", ElementID: "n"}}}})
	if err != nil {
		t.Fatal(err)
	}
	request := "b6c66006-36d6-4d30-b8d7-be183ac94164"
	mid := d.Messages[0].ID
	_, err = r.Fork(ctx, c.ID, mid, request)
	requireCode(t, err, "project_reader_unavailable")
	r = r.WithProjectReader(func(ctx context.Context, _, _ string) (bool, error) {
		q, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if _, e := s.db.ExecContext(q, "UPDATE amadeus_conversations SET updated_at=updated_at WHERE id=?", c.ID); e != nil {
			t.Error("external check held SQL lock", e)
		}
		return true, nil
	}).WithAuthorization(func(context.Context) error { return fault.New(403, "revoked", "revoked after provider") })
	_, err = r.Fork(ctx, c.ID, mid, request)
	requireCode(t, err, "revoked")
	var n int
	s.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_fork_receipts").Scan(&n)
	if n != 0 {
		t.Fatal("revoked fork published receipt")
	}
	r = r.WithAuthorization(func(context.Context) error { return nil }).WithProjectReader(func(context.Context, string, string) (bool, error) {
		return false, fault.New(503, "offline", "offline")
	})
	_, err = r.Fork(ctx, c.ID, mid, request)
	requireCode(t, err, "offline")
	s.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_conversations").Scan(&n)
	if n != 1 {
		t.Fatal("offline provider made lossy branch")
	}
	_, err = s.db.ExecContext(ctx, "CREATE TRIGGER reject_fork_receipt BEFORE INSERT ON amadeus_fork_receipts BEGIN SELECT RAISE(ABORT,'test receipt failure'); END;")
	if err != nil {
		t.Fatal(err)
	}
	r = r.WithProjectReader(func(context.Context, string, string) (bool, error) { return true, nil })
	if _, err = r.Fork(ctx, c.ID, mid, request); err == nil {
		t.Fatal("receipt failure accepted")
	}
	s.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_conversations").Scan(&n)
	if n != 1 {
		t.Fatal("receipt failure left branch")
	}
}
