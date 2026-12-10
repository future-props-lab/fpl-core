package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func admit(t *testing.T, r Records, c protocol.Conversation, boot string) OwnedRun {
	t.Helper()
	owned, _, err := r.AdmitOwnedRun(context.Background(), c.ID, json.RawMessage(`{"agent_id":"codex","agent_model":"synthetic-model","codex_image_generation":false}`), strings.Repeat("a", 64), boot)
	if err != nil {
		t.Fatal(err)
	}
	return owned
}
func event(kind, text, key string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"kind": kind, "payload": map[string]any{"text": text}, "idempotency_key": key})
	return raw
}

func TestOwnedRunAdmissionAndCancellationKeepsSlotUntilSettlement(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	_, err := r.AddMessage(ctx, c.ID, protocol.ConversationMessageIn{ExpectedRevision: revision(0), Role: "user", Content: "saved input"})
	if err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	var wg sync.WaitGroup
	var winner OwnedRun
	var mu sync.Mutex
	for range 8 {
		wg.Go(func() {
			o, _, err := r.AdmitOwnedRun(ctx, c.ID, json.RawMessage(`{"agent_id":"codex"}`), strings.Repeat("a", 64), "boot")
			if err == nil {
				count.Add(1)
				mu.Lock()
				winner = o
				mu.Unlock()
			} else {
				requireCode(t, err, "run_already_active")
			}
		})
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal("admission winners", count.Load())
	}
	if _, err = winner.Append(ctx, event("assistant_delta", "partial", "text-one")); err != nil {
		t.Fatal(err)
	}
	if err = winner.MarkCancelling(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err = r.AdmitOwnedRun(ctx, c.ID, json.RawMessage(`{"agent_id":"codex"}`), strings.Repeat("a", 64), "boot"); err == nil {
		t.Fatal("cancel request released slot before reaping")
	}
	detail, err := winner.Finish(ctx, "cancelled", nil)
	if err != nil || !strings.Contains(string(detail.Run), `"status":"cancelled"`) {
		t.Fatal(string(detail.Run), err)
	}
	if _, err = winner.Append(ctx, event("assistant_delta", "late", "late")); err == nil {
		t.Fatal("retired writer appended")
	}
	if err = winner.Heartbeat(ctx); err == nil {
		t.Fatal("retired writer heartbeated")
	}
	if _, err = winner.Finish(ctx, "completed", nil); err != nil {
		t.Fatal("settlement retry failed", err)
	}
	conversation, err := r.Detail(ctx, c.ID)
	if err != nil || len(conversation.Messages) != 2 || conversation.Messages[1].Content != "partial" || conversation.Messages[1].Status != "cancelled" {
		t.Fatal(conversation, err)
	}
	if _, _, err = r.AdmitOwnedRun(ctx, c.ID, json.RawMessage(`{"agent_id":"claude-code"}`), strings.Repeat("b", 64), "boot"); err == nil {
		t.Fatal("agent changed within conversation")
	}
	if _, _, err = r.AdmitOwnedRun(ctx, c.ID, json.RawMessage(`{"agent_id":"codex"}`), strings.Repeat("b", 64), "boot"); err != nil {
		t.Fatal(err)
	}
	var leases int
	s.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_go_run_ownership").Scan(&leases)
	if leases != 2 {
		t.Fatal(leases)
	}
}

func TestOwnedRunEventsAreAtomicScopedAndPreservePreciseUsage(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	owned := admit(t, r, c, "boot")
	forged := owned
	forged.token = "wrong"
	_, err := forged.Append(ctx, event("assistant_delta", "stolen", "bad"))
	requireCode(t, err, "run_ownership_lost")
	other, _ := s.Records("other", "other")
	forged = owned
	forged.records = other
	_, err = forged.Append(ctx, event("assistant_delta", "stolen", "bad"))
	requireCode(t, err, "run_ownership_lost")
	first, err := owned.Append(ctx, event("assistant_delta", "正文", "same"))
	if err != nil {
		t.Fatal(err)
	}
	again, err := owned.Append(ctx, event("assistant_delta", "changed retry", "same"))
	if err != nil || string(first) != string(again) {
		t.Fatal("event replay changed record", err)
	}
	if _, err = s.db.ExecContext(ctx, "CREATE TRIGGER reject_owned_event BEFORE INSERT ON amadeus_run_events WHEN NEW.idempotency_key='rollback' BEGIN SELECT RAISE(ABORT,'synthetic failure'); END;"); err != nil {
		t.Fatal(err)
	}
	if _, err = owned.Append(ctx, event("assistant_delta", "must rollback", "rollback")); err == nil {
		t.Fatal("event failure accepted")
	}
	if _, err = owned.Append(ctx, json.RawMessage(`{"kind":"run_usage","payload":{"total_tokens":9007199254740993},"idempotency_key":"usage"}`)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`{"kind":"run_usage","payload":{},"idempotency_key":"bad-one"}`, `{"kind":"run_usage","payload":{"total_tokens":-1},"idempotency_key":"bad-two"}`, `{"kind":"assistant_delta","payload":{"text":""},"idempotency_key":"bad-three"}`, `{"kind":"image_generation","payload":{"item_id":"image","status":"completed"},"idempotency_key":"bad-four"}`} {
		if _, err = owned.Append(ctx, json.RawMessage(raw)); err == nil {
			t.Fatal("invalid event accepted", raw)
		}
	}
	detail, err := r.Run(ctx, c.ID, owned.id)
	if err != nil || len(detail.Events) != 2 || !strings.Contains(string(detail.Run), `"partial_text":"正文"`) || !strings.Contains(string(detail.Run), `9007199254740993`) {
		t.Fatal(string(detail.Run), len(detail.Events), err)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			key, _ := json.Marshal(i)
			if _, e := owned.Append(ctx, event("assistant_delta", "x", string(key))); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	detail, err = r.Run(ctx, c.ID, owned.id)
	if err != nil || len(detail.Events) != 14 {
		t.Fatal(len(detail.Events), err)
	}
}

func TestOwnedRunRecoveryDoesNotAdoptImportedUnknownRunsOrJobs(t *testing.T) {
	s, r, root := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	owned := admit(t, r, c, "old-boot")
	owned.Append(ctx, event("assistant_delta", "recover partial", "saved"))
	legacy, _ := r.Create(ctx)
	seedRun(t, s, legacy)
	before, err := recordRows(ctx, s.db, "SELECT * FROM amadeus_native_jobs", map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	r2, _ := reopened.Records(r.owner, r.user)
	var status string
	reopened.db.QueryRowContext(ctx, "SELECT status FROM amadeus_runs WHERE id=?", owned.id).Scan(&status)
	if status != "running" {
		t.Fatal("Open replayed or settled run")
	}
	if err = reopened.RecoverOwnedRuns(ctx, "new-boot"); err != nil {
		t.Fatal(err)
	}
	reopened.db.QueryRowContext(ctx, "SELECT status FROM amadeus_runs WHERE id=?", owned.id).Scan(&status)
	if status != "interrupted" {
		t.Fatal(status)
	}
	reopened.db.QueryRowContext(ctx, "SELECT status FROM amadeus_runs WHERE id='run'").Scan(&status)
	if status != "running" {
		t.Fatal("legacy unknown run adopted", status)
	}
	after, err := recordRows(ctx, reopened.db, "SELECT * FROM amadeus_native_jobs", map[string]bool{})
	if err != nil || string(before[0]) != string(after[0]) {
		t.Fatal("unknown native job changed", err)
	}
	if err = reopened.RecoverOwnedRuns(ctx, "new-boot"); err != nil {
		t.Fatal(err)
	}
	detail, err := r2.Detail(ctx, c.ID)
	if err != nil || len(detail.Messages) != 1 || detail.Messages[0].Content != "recover partial" {
		t.Fatal(detail, err)
	}
	if err = r2.Delete(ctx, legacy.ID, revision(0)); err == nil {
		t.Fatal("legacy unknown active owner cleared")
	}
	_, _, err = r2.AdmitOwnedRun(ctx, c.ID, json.RawMessage(`{"agent_id":"codex"}`), strings.Repeat("a", 64), "new-boot")
	requireCode(t, err, "run_already_active")
}

func TestOwnedRunAdmissionRejectsLateAuthorizationAndInvalidContinuation(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	denied := r.WithAuthorization(func(context.Context) error { return fault.New(403, "revoked", "revoked") })
	_, _, err := denied.AdmitOwnedRun(ctx, c.ID, json.RawMessage(`{"agent_id":"codex"}`), strings.Repeat("a", 64), "boot")
	requireCode(t, err, "revoked")
	var n int
	s.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_go_run_ownership").Scan(&n)
	if n != 0 {
		t.Fatal("unauthorized lease admitted")
	}
	owned, _, err := r.AdmitOwnedRun(ctx, c.ID, json.RawMessage(`{"agent_id":"codex","mode":"plan"}`), strings.Repeat("a", 64), "boot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owned.Finish(ctx, "completed", nil); err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(map[string]any{"agent_id": "codex", "mode": "agent", "source_run_id": owned.id})
	next, _, err := r.AdmitOwnedRun(ctx, c.ID, input, strings.Repeat("a", 64), "boot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = next.Finish(ctx, "completed", nil); err != nil {
		t.Fatal(err)
	}
	_, _, err = r.AdmitOwnedRun(ctx, c.ID, input, strings.Repeat("a", 64), "boot")
	requireCode(t, err, "run_already_active")
	input, _ = json.Marshal(map[string]any{"agent_id": "codex", "mode": "plan", "source_run_id": next.id})
	_, _, err = r.AdmitOwnedRun(ctx, c.ID, input, strings.Repeat("a", 64), "boot")
	requireCode(t, err, "invalid_continuation")
}
