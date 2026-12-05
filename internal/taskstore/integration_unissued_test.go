package taskstore

import (
	"context"
	"testing"
)

func TestExplicitPrivatePreparedReconciliationProvesUnissuedWithoutExecution(t *testing.T) {
	s, root := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	r, binding := integrationRequest("crash-before-issue")
	task, _, err := s.BeginIntegration(ctx, r, binding)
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
	if err = reopened.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	evidence, err := reopened.IntegrationReport(ctx, task.ID)
	if err != nil || evidence.Phase != "prepared" || evidence.Issued {
		t.Fatal(evidence.Phase, err)
	}
	settled, err := reopened.SettleUnissuedIntegration(ctx, evidence)
	if err != nil || settled.Outcome == nil || settled.Outcome.Status != "failed" || settled.Outcome.Error.Code != "integration_not_issued" {
		t.Fatal(settled, err)
	}
	if _, owner, err := reopened.BeginIntegration(ctx, r, binding); err != nil || owner != nil {
		t.Fatal("reconciliation regained execution", err)
	}
	stop, err := reopened.Coordinate(ctx, "core", "stop", "after-explicit-unissued-check")
	if err != nil || len(stop.Blocked) != 0 {
		t.Fatal(stop, err)
	}
	if _, err = reopened.SettleUnissuedIntegration(ctx, IntegrationReport{Task: task, Phase: "prepared"}); err == nil {
		t.Fatal("constructed report became authority")
	}
}
