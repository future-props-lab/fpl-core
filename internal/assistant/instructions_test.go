package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func TestOriginalInstructionFingerprintsIncludeNormalizedReferenceDefaults(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-instruction-fingerprints.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Input    json.RawMessage `json:"input"`
		Expected string          `json:"expected"`
	}
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, row := range cases {
		normalized, err := contracts().Normalize("InstructionCreate", row.Input)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(normalized, &fields); err != nil {
			t.Fatal(err)
		}
		canonical, err := jsonio.PythonJSON(map[string]any{"text": fields["text"], "references": fields["references"]})
		if err != nil {
			t.Fatal(err)
		}
		if digest := textDigest(string(canonical)); digest != row.Expected {
			t.Fatal("original retry fingerprint changed", string(canonical), digest, row.Expected)
		}
	}
}

func instructionBody(request, text string, revision int64, refs []protocol.AssistantReference) json.RawMessage {
	if refs == nil {
		refs = []protocol.AssistantReference{}
	}
	raw, _ := json.Marshal(map[string]any{"request_id": request, "expected_revision": revision, "text": text, "references": refs})
	return raw
}
func instructionReceipt(claim json.RawMessage, status string) json.RawMessage {
	var body map[string]json.RawMessage
	json.Unmarshal(claim, &body)
	delete(body, "text")
	body["status"], _ = json.Marshal(status)
	raw, _ := json.Marshal(body)
	return raw
}

func TestInstructionConcurrentAdmissionSingleDispatchAndMatchingReceipt(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	o := admit(t, r, c, "boot")
	raw := instructionBody("owned-request", "补充 中文\n原样内容", 0, nil)
	_, err := r.AddInstruction(ctx, c.ID, o.id, raw)
	requireCode(t, err, "input_not_ready")
	if _, err = o.ClaimInstruction(ctx, true); err != nil {
		t.Fatal(err)
	}
	detail, err := r.Run(ctx, c.ID, o.id)
	if err != nil || !detail.CanReceive {
		t.Fatal("live readiness missing", detail, err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := r.AddInstruction(ctx, c.ID, o.id, raw); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	conversation, err := r.Detail(ctx, c.ID)
	if err != nil || len(conversation.Messages) != 1 || conversation.Conversation.Revision != 1 {
		t.Fatal("duplicate input or revision", conversation, err)
	}
	detail, err = r.Run(ctx, c.ID, o.id)
	if err != nil || detail.CanReceive || len(detail.Instructions) != 1 {
		t.Fatal(detail, err)
	}
	_, err = r.AddInstruction(ctx, c.ID, o.id, instructionBody("another", "different", 1, nil))
	requireCode(t, err, "input_not_ready")
	_, err = r.AddInstruction(ctx, c.ID, o.id, instructionBody("owned-request", "different", 0, nil))
	requireCode(t, err, "instruction_conflict")
	var claims atomic.Int32
	var claim json.RawMessage
	var mu sync.Mutex
	for range 8 {
		wg.Go(func() {
			value, err := o.ClaimInstruction(ctx, true)
			if err != nil {
				t.Error(err)
			}
			if len(value) > 0 {
				claims.Add(1)
				mu.Lock()
				claim = value
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if claims.Load() != 1 {
		t.Fatal("dispatch count", claims.Load())
	}
	if err = o.SettleInstruction(ctx, instructionReceipt(claim, "accepted")); err != nil {
		t.Fatal(err)
	}
	if err = o.SettleInstruction(ctx, instructionReceipt(claim, "accepted")); err != nil {
		t.Fatal("receipt retry", err)
	}
	err = o.SettleInstruction(ctx, instructionReceipt(claim, "rejected"))
	requireCode(t, err, "instruction_receipt_conflict")
	forged := o
	forged.token = "other-dispatch"
	err = forged.SettleInstruction(ctx, instructionReceipt(claim, "accepted"))
	requireCode(t, err, "run_ownership_lost")
	var stored, bodyHash string
	if err = s.db.QueryRow(`SELECT prompt,body_sha256 FROM amadeus_run_instructions WHERE run_id=?`, o.id).Scan(&stored, &bodyHash); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stored, "补充 中文") || len(bodyHash) != 64 {
		t.Fatal("lost input", stored, bodyHash)
	}
	detail, err = r.Run(ctx, c.ID, o.id)
	if err != nil || len(detail.Events) != 1 || !strings.Contains(string(detail.Instructions[0]), `"status":"accepted"`) {
		t.Fatal(detail, err)
	}
	if _, err = o.ClaimInstruction(ctx, false); err != nil {
		t.Fatal(err)
	}
	detail, err = r.Run(ctx, c.ID, o.id)
	if err != nil || detail.CanReceive {
		t.Fatal("inactive CLI still ready", detail, err)
	}
	if _, err = o.Finish(ctx, "completed", nil); err != nil {
		t.Fatal(err)
	}
	if _, err = r.AddInstruction(ctx, c.ID, o.id, raw); err != nil {
		t.Fatal("settled request did not reconcile", err)
	}
}

func TestInstructionRestartCancellationAndUnknownNeverReplay(t *testing.T) {
	s, r, root := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	o := admit(t, r, c, "original-boot")
	o.ClaimInstruction(ctx, true)
	if _, err := r.AddInstruction(ctx, c.ID, o.id, instructionBody("first", "送达结果未知", 0, nil)); err != nil {
		t.Fatal(err)
	}
	claim, err := o.ClaimInstruction(ctx, true)
	if err != nil || len(claim) == 0 {
		t.Fatal(err)
	}
	if err = o.MarkCancelling(ctx); err != nil {
		t.Fatal(err)
	}
	conversation, err := r.Detail(ctx, c.ID)
	if err != nil || conversation.Messages[0].Status != "unknown" {
		t.Fatal(conversation, err)
	}
	if _, err = o.Finish(ctx, "cancelled", nil); err != nil {
		t.Fatal(err)
	}
	// A late receipt may resolve that exact dispatch, but cannot revive the run.
	if err = o.SettleInstruction(ctx, instructionReceipt(claim, "accepted")); err != nil {
		t.Fatal(err)
	}
	o2 := admit(t, r, c, "original-boot")
	o2.ClaimInstruction(ctx, true)
	if _, err = r.AddInstruction(ctx, c.ID, o2.id, instructionBody("pending", "没有投递", 1, nil)); err != nil {
		t.Fatal(err)
	}
	if err = o2.MarkCancelling(ctx); err != nil {
		t.Fatal(err)
	}
	conversation, err = r.Detail(ctx, c.ID)
	if err != nil || conversation.Messages[1].Status != "rejected" {
		t.Fatal(conversation, err)
	}
	if _, err = o2.Finish(ctx, "cancelled", nil); err != nil {
		t.Fatal(err)
	}
	o3 := admit(t, r, c, "original-boot")
	o3.ClaimInstruction(ctx, true)
	// Normal Open does not adopt a live readiness timestamp or recover a run.
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	r2, _ := reopened.Records(r.owner, r.user)
	detail, err := r2.Run(ctx, c.ID, o3.id)
	if err != nil || detail.CanReceive {
		t.Fatal("restart inherited readiness", detail, err)
	}
	_, err = r2.AddInstruction(ctx, c.ID, o3.id, instructionBody("replay", "must not feed old process", 2, nil))
	requireCode(t, err, "input_not_ready")
	if err = reopened.RecoverOwnedRuns(ctx, "new-boot"); err != nil {
		t.Fatal(err)
	}
	detail, err = r2.Run(ctx, c.ID, o3.id)
	if err != nil || detail.CanReceive || !strings.Contains(string(detail.Run), `"status":"interrupted"`) {
		t.Fatal(detail, err)
	}
}

func TestInstructionPreparesReferencesOutsideTransactionAndRechecksAuthorization(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	o := admit(t, r, c, "boot")
	o.ClaimInstruction(ctx, true)
	ref := protocol.AssistantReference{ID: "selection", Application: "dsh-presentation-workshop", Name: "页面", Target: &protocol.AssistantTarget{ProjectResource: "presentation", ProjectID: "owned", ElementKind: "slide", ElementID: "slide"}}
	checked := false
	reader := r.WithProjectReader(func(ctx context.Context, resource, id string) (bool, error) {
		// This write would block if the caller kept the admission writer lock.
		if _, err := r.Create(ctx); err != nil {
			return false, err
		}
		checked = true
		return true, nil
	}).WithAuthorization(func(context.Context) error {
		if !checked {
			t.Fatal("identity checked before external preparation")
		}
		return fmt.Errorf("synthetic grant revoked during preparation")
	})
	if _, err := reader.AddInstruction(ctx, c.ID, o.id, instructionBody("revoked", "input", 0, []protocol.AssistantReference{ref})); err == nil {
		t.Fatal("revoked principal admitted input")
	}
	var count int
	s.db.QueryRow(`SELECT count(*) FROM amadeus_run_instructions`).Scan(&count)
	if count != 0 {
		t.Fatal("revoked input persisted")
	}
	_, err := r.AddInstruction(ctx, c.ID, o.id, instructionBody("bad-ref", "input", 0, []protocol.AssistantReference{{ID: "untrusted", Name: "name"}}))
	requireCode(t, err, "invalid_reference")
	_, err = r.AddInstruction(ctx, c.ID, o.id, instructionBody("missing", "input", 0, []protocol.AssistantReference{{ID: "file:missing.txt", Name: "missing.txt", Source: "imports"}}))
	if err == nil {
		t.Fatal("missing imported attachment admitted")
	}
	if _, err = r.WriteFile(ctx, c.ID, "imports", "input.txt", strings.NewReader("real synthetic file"), ""); err != nil {
		t.Fatal(err)
	}
	_, err = r.AddInstruction(ctx, c.ID, o.id, instructionBody("valid-file", "", 0, []protocol.AssistantReference{{ID: "file:input.txt", Name: "input.txt", Source: "imports"}}))
	if err != nil {
		t.Fatal(err)
	}
}

func TestInstructionReadinessExpiryAndAtomicRollback(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	o := admit(t, r, c, "boot")
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	o.ClaimInstruction(ctx, true)
	now = now.Add(5 * time.Second)
	_, err := r.AddInstruction(ctx, c.ID, o.id, instructionBody("expired", "input", 0, nil))
	requireCode(t, err, "input_not_ready")
	o.ClaimInstruction(ctx, true)
	if _, err = s.db.Exec(`CREATE TRIGGER reject_instruction BEFORE INSERT ON amadeus_run_instructions BEGIN SELECT RAISE(ABORT,'synthetic failed receipt'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = r.AddInstruction(ctx, c.ID, o.id, instructionBody("rollback", "input", 0, nil)); err == nil {
		t.Fatal("failed receipt committed")
	}
	conversation, err := r.Detail(ctx, c.ID)
	if err != nil || len(conversation.Messages) != 0 || conversation.Conversation.Revision != 0 {
		t.Fatal("admission not atomic", conversation, err)
	}
	s.db.Exec(`DROP TRIGGER reject_instruction`)
	if _, err = r.AddInstruction(ctx, c.ID, o.id, instructionBody("rollback", "input", 0, nil)); err != nil {
		t.Fatal(err)
	}
	s.db.Exec(`CREATE TRIGGER reject_instruction_event BEFORE INSERT ON amadeus_run_events BEGIN SELECT RAISE(ABORT,'synthetic failed event'); END`)
	if _, err = o.ClaimInstruction(ctx, true); err == nil {
		t.Fatal("failed event dispatch committed")
	}
	detail, err := r.Run(ctx, c.ID, o.id)
	if err != nil || len(detail.Events) != 0 || !strings.Contains(string(detail.Instructions[0]), `"status":"pending"`) {
		t.Fatal("dispatch not atomic", detail, err)
	}
}

func TestInstructionReplayDoesNotDependOnReferencesStillExisting(t *testing.T) {
	_, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	o := admit(t, r, c, "boot")
	o.ClaimInstruction(ctx, true)
	reads := 0
	current := true
	r = r.WithProjectReader(func(context.Context, string, string) (bool, error) { reads++; return current, nil })
	ref := protocol.AssistantReference{ID: "selection", Application: "app", Name: "saved", Target: &protocol.AssistantTarget{ProjectResource: "presentation", ProjectID: "project", ElementKind: "slide", ElementID: "slide"}}
	body := instructionBody("known", "saved input", 0, []protocol.AssistantReference{ref})
	if _, err := r.AddInstruction(ctx, c.ID, o.id, body); err != nil {
		t.Fatal(err)
	}
	current = false
	if _, err := r.AddInstruction(ctx, c.ID, o.id, body); err != nil || reads != 1 {
		t.Fatal("known receipt depended on a vanished reference", reads, err)
	}
	_, err := r.AddInstruction(ctx, c.ID, o.id, instructionBody("known", "changed", 0, []protocol.AssistantReference{ref}))
	requireCode(t, err, "instruction_conflict")
	if reads != 1 {
		t.Fatal("conflicting request performed resource reads", reads)
	}
	if _, err = r.WithAuthorization(func(context.Context) error { return fmt.Errorf("synthetic account revoked") }).AddInstruction(ctx, c.ID, o.id, body); err == nil {
		t.Fatal("receipt bypassed current identity")
	}
}
