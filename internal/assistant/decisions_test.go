package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestOriginalApprovalFingerprints(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-approval-fingerprints.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Input    map[string]any
		Expected string
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err = d.Decode(&cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		got, err := argumentsHash(tc.Input)
		if err != nil || got != tc.Expected {
			t.Fatal(tc.Input, got, tc.Expected, err)
		}
	}
}
func TestApprovalCASAccountAndRunBoundariesNeverExecute(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	seedRun(t, s, c)
	raw, err := r.Propose(ctx, c.ID, json.RawMessage(`{"tool_name":"edit","arguments":{"数量":9007199254740993},"run_id":"run"}`))
	if err != nil {
		t.Fatal(err)
	}
	var action struct {
		ID     string `json:"id"`
		Digest string `json:"arguments_sha256"`
		Status string `json:"status"`
	}
	if err = json.Unmarshal(raw, &action); err != nil || action.Status != "pending" || len(action.Digest) != 64 {
		t.Fatal(string(raw), err)
	}
	other, _ := s.Records("account-b", "account-b")
	body := func(approve bool, digest string) json.RawMessage {
		raw, _ := json.Marshal(map[string]any{"approve": approve, "arguments_sha256": digest})
		return raw
	}
	_, err = other.Decide(ctx, c.ID, action.ID, body(true, action.Digest))
	requireCode(t, err, "not_found")
	_, err = r.Decide(ctx, c.ID, action.ID, body(true, strings.Repeat("0", 64)))
	requireCode(t, err, "approval_conflict")
	var wg sync.WaitGroup
	outcomes := make(chan error, 2)
	for _, approve := range []bool{true, false} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.Decide(ctx, c.ID, action.ID, body(approve, action.Digest))
			outcomes <- err
		}()
	}
	wg.Wait()
	close(outcomes)
	success, conflicts := 0, 0
	for err := range outcomes {
		if err == nil {
			success++
		} else {
			requireCode(t, err, "approval_conflict")
			conflicts++
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatal(success, conflicts)
	}
	var status string
	if err = s.db.QueryRowContext(ctx, "SELECT status FROM amadeus_native_jobs WHERE id='native'").Scan(&status); err != nil || status != "unknown" {
		t.Fatal("approval replayed unknown task", status, err)
	}
	var count int
	if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_run_events").Scan(&count); err != nil || count != 1 {
		t.Fatal("approval emitted execution event", count, err)
	}
	if _, err = s.db.ExecContext(ctx, "UPDATE amadeus_runs SET status='completed' WHERE id='run'"); err != nil {
		t.Fatal(err)
	}
	_, err = r.Propose(ctx, c.ID, json.RawMessage(`{"tool_name":"edit","run_id":"run"}`))
	requireCode(t, err, "run_not_active")
	_, err = r.Decide(ctx, c.ID, "approval", body(true, strings.Repeat("0", 64)))
	requireCode(t, err, "run_not_active")
}
func TestQuestionAnswersRespectChoicesAndCASWithoutResuming(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	seedRun(t, s, c)
	if _, err := s.db.ExecContext(ctx, `UPDATE amadeus_questions SET options_json='["A","B"]',allow_text=0 WHERE id='question'`); err != nil {
		t.Fatal(err)
	}
	other, _ := s.Records("account-b", "account-b")
	_, err := other.Answer(ctx, c.ID, "question", json.RawMessage(`{"answer":"A"}`))
	requireCode(t, err, "not_found")
	_, err = r.Answer(ctx, c.ID, "question", json.RawMessage(`{"answer":"C"}`))
	requireCode(t, err, "invalid_answer")
	raw, err := r.Answer(ctx, c.ID, "question", json.RawMessage(`{"answer":" A ","note":" \u001c说明\u001f "}`))
	if err != nil || !strings.Contains(string(raw), `"status":"answered"`) || !strings.Contains(string(raw), `"note":"说明"`) {
		t.Fatal(string(raw), err)
	}
	_, err = r.Answer(ctx, c.ID, "question", json.RawMessage(`{"answer":"B"}`))
	requireCode(t, err, "question_conflict")
	var runStatus string
	if err = s.db.QueryRowContext(ctx, "SELECT status FROM amadeus_runs WHERE id='run'").Scan(&runStatus); err != nil || runStatus != "running" {
		t.Fatal("answer changed run lifecycle", runStatus, err)
	}
	if _, err = s.db.ExecContext(ctx, "UPDATE amadeus_questions SET status='pending',allow_text=1 WHERE id='question'"); err != nil {
		t.Fatal(err)
	}
	raw, err = r.Answer(ctx, c.ID, "question", json.RawMessage(`{"answer":" \u001c ","note":""}`))
	if err != nil || !strings.Contains(string(raw), `"answer":""`) {
		t.Fatal("original free-text trim semantics changed", string(raw), err)
	}
}
