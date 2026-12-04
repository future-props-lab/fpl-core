package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestOwnedProposalAndWaitingStateCommitTogetherOnlyOnce(t *testing.T) {
	_, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	owned := admit(t, r, c, "boot")
	owned.Append(ctx, event("assistant_delta", "等待审批前的回复", "partial"))
	var wg sync.WaitGroup
	var successes atomic.Int32
	var proposal json.RawMessage
	var mu sync.Mutex
	for range 8 {
		wg.Go(func() {
			raw, err := owned.Propose(ctx, "write_work_file", json.RawMessage(`{"name":"approved.txt","content":"proposed","expected_sha256":""}`))
			if err == nil {
				successes.Add(1)
				mu.Lock()
				proposal = raw
				mu.Unlock()
			} else {
				requireCode(t, err, "run_not_active")
			}
		})
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal("parallel proposal winners", successes.Load())
	}
	detail, err := r.Run(ctx, c.ID, owned.id)
	if err != nil || !strings.Contains(string(detail.Run), `"status":"waiting_approval"`) {
		t.Fatal(string(detail.Run), err)
	}
	if active, err := r.Active(ctx); err != nil || active != nil {
		t.Fatal("waiting run remained active", active, err)
	}
	conversation, err := r.Detail(ctx, c.ID)
	if err != nil || len(conversation.Actions) != 1 || len(conversation.Messages) != 1 || conversation.Messages[0].Status != "waiting_approval" {
		t.Fatal(conversation, err)
	}
	var action struct {
		ID   string `json:"id"`
		Hash string `json:"arguments_sha256"`
	}
	json.Unmarshal(proposal, &action)
	decision, _ := json.Marshal(map[string]any{"arguments_sha256": action.Hash, "approve": true})
	if _, err = r.Decide(ctx, c.ID, action.ID, decision); err != nil {
		t.Fatal("atomic proposal could not be approved", err)
	}
	if _, err = owned.Append(ctx, event("assistant_delta", "must stop", "late")); err == nil {
		t.Fatal("paused owner continued writing")
	}
	if detail, err = owned.Finish(ctx, "completed", nil); err != nil || !strings.Contains(string(detail.Run), `"status":"waiting_approval"`) {
		t.Fatal("native completion overwrote waiting status", string(detail.Run), err)
	}
}

func TestOwnedInteractionRollbackDoesNotLeaveProposalOrPartialMessage(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	owned := admit(t, r, c, "boot")
	owned.Append(ctx, event("assistant_delta", "kept partial", "partial"))
	if _, err := s.db.ExecContext(ctx, "CREATE TRIGGER reject_pause BEFORE UPDATE OF retired_at ON amadeus_go_run_ownership BEGIN SELECT RAISE(ABORT,'synthetic pause failure'); END;"); err != nil {
		t.Fatal(err)
	}
	if _, err := owned.Propose(ctx, "write_work_file", json.RawMessage(`{"content":"not executed"}`)); err == nil {
		t.Fatal("pause failure accepted")
	}
	conversation, err := r.Detail(ctx, c.ID)
	if err != nil || len(conversation.Actions) != 0 || len(conversation.Messages) != 0 {
		t.Fatal("partial transaction escaped", conversation, err)
	}
	detail, err := r.Run(ctx, c.ID, owned.id)
	if err != nil || !strings.Contains(string(detail.Run), `"status":"running"`) || !strings.Contains(string(detail.Run), "kept partial") {
		t.Fatal(string(detail.Run), err)
	}
	if _, err = owned.Ask(ctx, json.RawMessage(`{"tool_call_id":"question","prompt":"Question?"}`)); err == nil {
		t.Fatal("question pause failure accepted")
	}
	conversation, err = r.Detail(ctx, c.ID)
	if err != nil || len(conversation.Questions) != 0 || len(conversation.Messages) != 0 {
		t.Fatal("question escaped transaction", conversation, err)
	}
}

func TestOwnedQuestionValidatesOptionsPausesAndCanContinueOnlyAfterAnswer(t *testing.T) {
	_, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	owned := admit(t, r, c, "boot")
	for _, raw := range []string{`{"tool_call_id":"q","prompt":"Question?","options":[],"allow_text":false}`, `{"tool_call_id":"q","prompt":"Question?","options":["same"," same "]}`} {
		_, err := owned.Ask(ctx, json.RawMessage(raw))
		requireCode(t, err, "invalid_question")
	}
	question, err := owned.Ask(ctx, json.RawMessage(`{"tool_call_id":"q","prompt":" Choose one ","options":[" A ","B"],"allow_text":false}`))
	if err != nil {
		t.Fatal(err)
	}
	var q struct {
		ID      string   `json:"id"`
		Prompt  string   `json:"prompt"`
		Options []string `json:"options"`
	}
	json.Unmarshal(question, &q)
	if q.Prompt != "Choose one" || q.Options[0] != "A" {
		t.Fatal(q)
	}
	input, _ := json.Marshal(map[string]any{"agent_id": "codex", "source_run_id": owned.id})
	_, _, err = r.AdmitOwnedRun(ctx, c.ID, input, strings.Repeat("a", 64), "boot")
	requireCode(t, err, "interaction_pending")
	_, err = r.Answer(ctx, c.ID, q.ID, json.RawMessage(`{"answer":"not an option"}`))
	requireCode(t, err, "invalid_answer")
	if _, err = r.Answer(ctx, c.ID, q.ID, json.RawMessage(`{"answer":" A ","note":" confirmed "}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err = r.AdmitOwnedRun(ctx, c.ID, input, strings.Repeat("a", 64), "boot"); err != nil {
		t.Fatal("answered question could not continue", err)
	}
}

func TestPlanRunCanAskButCannotProposeMutation(t *testing.T) {
	_, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	owned, _, err := r.AdmitOwnedRun(ctx, c.ID, json.RawMessage(`{"agent_id":"codex","mode":"plan"}`), strings.Repeat("a", 64), "boot")
	if err != nil {
		t.Fatal(err)
	}
	_, err = owned.Propose(ctx, "write_work_file", json.RawMessage(`{}`))
	requireCode(t, err, "run_not_active")
	if _, err = owned.Ask(ctx, json.RawMessage(`{"tool_call_id":"plan-question","prompt":"Which direction?"}`)); err != nil {
		t.Fatal(err)
	}
}
