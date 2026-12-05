package taskstore

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func TestUnissuedFenceAndIssueHaveExactlyOneWinner(t *testing.T) {
	s, _ := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	for index := range 20 {
		request, binding := integrationRequest(fmt.Sprintf("unissued-issue-race-%d", index))
		task, owned, err := s.BeginIntegration(ctx, request, binding)
		if err != nil {
			t.Fatal(err)
		}
		evidence, err := s.IntegrationReport(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		issued, retired := make(chan error, 1), make(chan error, 1)
		go func() {
			<-start
			_, err := owned.Issue(ctx)
			issued <- err
		}()
		go func() {
			<-start
			_, err := s.SettleUnissuedIntegration(ctx, evidence)
			retired <- err
		}()
		close(start)
		issueErr, retireErr := <-issued, <-retired
		if (issueErr == nil) == (retireErr == nil) {
			t.Fatalf("issue and retirement need one winner: issue=%v retirement=%v", issueErr, retireErr)
		}
		current, err := s.IntegrationReport(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if issueErr == nil {
			if current.Phase != "issued" || !current.Issued || current.Task.Outcome != nil {
				t.Fatal("successful dispatch was classified as unissued", current.Phase, current.Issued)
			}
		} else if current.Phase != "settled" || current.Issued || current.Task.Outcome == nil || current.Task.Outcome.Error == nil || current.Task.Outcome.Error.Code != "integration_not_issued" {
			t.Fatal("unissued winner did not retain its known failure", current.Phase, current.Issued)
		}
	}
}

func TestUnissuedFenceAndObservationCannotBothCommit(t *testing.T) {
	s, _ := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	for index := range 20 {
		request, binding := integrationRequest(fmt.Sprintf("unissued-observe-race-%d", index))
		task, owned, err := s.BeginIntegration(ctx, request, binding)
		if err != nil {
			t.Fatal(err)
		}
		evidence, err := s.IntegrationReport(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		actual := json.RawMessage(`{"dispatched":false,"error":"synthetic pre-dispatch failure"}`)
		start := make(chan struct{})
		observed, retired := make(chan error, 1), make(chan error, 1)
		go func() { <-start; observed <- owned.Observe(ctx, actual) }()
		go func() {
			<-start
			_, err := s.SettleUnissuedIntegration(ctx, evidence)
			retired <- err
		}()
		close(start)
		observeErr, retireErr := <-observed, <-retired
		if (observeErr == nil) == (retireErr == nil) {
			t.Fatalf("observation and retirement need one winner: observation=%v retirement=%v", observeErr, retireErr)
		}
		current, err := s.IntegrationReport(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if observeErr == nil {
			if current.Phase != "observed" || string(current.Value) != string(actual) || current.Task.Outcome != nil {
				t.Fatal("observed winner lost its original evidence", current.Phase, string(current.Value))
			}
		} else if current.Phase != "settled" || len(current.Value) != 0 {
			t.Fatal("late observation resurrected a retired attempt", current.Phase)
		}
	}
}

func TestUnissuedFenceSurvivesSettlementFailureAndRestart(t *testing.T) {
	s, root := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	request, binding := integrationRequest("unissued-fence-before-settlement-failure")
	task, owned, err := s.BeginIntegration(ctx, request, binding)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := s.IntegrationReport(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Only the public task update fails; the private phase fence commits first.
	if _, err = s.db.Exec(`CREATE TRIGGER review_block_outcome BEFORE UPDATE ON tasks BEGIN SELECT RAISE(ABORT,'synthetic settlement failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SettleUnissuedIntegration(ctx, evidence); err == nil {
		t.Fatal("failed task settlement was acknowledged")
	}
	current, err := s.IntegrationReport(ctx, task.ID)
	if err != nil || current.Phase != "unissued" || current.Issued {
		t.Fatal("private no-dispatch fence was lost", current.Phase, err)
	}
	if _, err = owned.Issue(ctx); err == nil {
		t.Fatal("old live handle dispatched after the unissued fence")
	}
	if err = owned.Observe(ctx, json.RawMessage(`{"late":true}`)); err == nil {
		t.Fatal("old live handle replaced the unissued fence")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err = reopened.db.Exec("DROP TRIGGER review_block_outcome"); err != nil {
		t.Fatal(err)
	}
	if err = reopened.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	restored, err := reopened.Task(ctx, task.ID)
	if err != nil || restored.Outcome == nil || restored.Outcome.Error == nil || restored.Outcome.Error.Code != "integration_not_issued" {
		t.Fatal("restart did not deliver the original failed receipt", err)
	}
	if err = reopened.AcknowledgeIntegration(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, replacement, err := reopened.BeginIntegration(ctx, request, binding); err != nil || replacement != nil {
		t.Fatal("restart reacquired execution authority", err)
	}
	stop, err := reopened.Coordinate(ctx, "core", "stop", "review-stop-after-unissued")
	if err != nil || len(stop.Blocked) != 0 {
		t.Fatal("proven unissued outcome still blocked shutdown", stop, err)
	}
}
