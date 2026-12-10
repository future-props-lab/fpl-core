package taskstore

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestIntegrationPrivateObservationAndPartialSurviveUnavailableSQLite(t *testing.T) {
	s, root := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	request, binding := integrationRequest("observation-sql-outage")
	task, owner, err := s.BeginIntegration(ctx, request, binding)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owner.Issue(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.db.Close(); err != nil {
		t.Fatal(err)
	}
	actual := json.RawMessage(`{"schema_version":1,"complete":false,"private_partial":{"id":9007199254740993,"scale":1.0}}`)
	if err = owner.Observe(ctx, actual); err == nil {
		t.Fatal("failed SQL observation was acknowledged")
	}
	path, _ := s.integrationObservationPath(task.ID)
	bytes, err := os.ReadFile(path)
	info, statErr := os.Stat(path)
	if err != nil || statErr != nil || info.Mode().Perm() != 0600 || !strings.Contains(string(bytes), "9007199254740993") || strings.Contains(string(bytes), owner.nonce) {
		t.Fatal("private observation not safely retained", err, statErr)
	}
	if _, err = owner.Settle(ctx, protocol.TaskOutcome{Status: "interrupted", Result: actual, Error: &TaskError{Code: "unknown_result", Message: "synthetic uncertainty"}}); err == nil {
		t.Fatal("unknown observation became an immutable final outcome")
	}
	_ = s.Close()
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = reopened.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	read, err := reopened.Task(ctx, task.ID)
	if err != nil || read.Status != "interrupted" || read.Outcome != nil {
		t.Fatal("unknown observation became a final outcome on restart", read, err)
	}
	report, err := reopened.IntegrationReport(ctx, task.ID)
	if err != nil || report.Phase != "observed" || string(report.Value) != string(actual) {
		t.Fatal("private exact observation lost on restart", string(report.Value), err)
	}
	if _, err = reopened.SettleUnissuedIntegration(ctx, report); err == nil {
		t.Fatal("issued/observed uncertainty was declared unissued")
	}
	if _, next, err := reopened.BeginIntegration(ctx, request, binding); err != nil || next != nil {
		t.Fatal("recovered observation became execution authority", err)
	}
	if err = reopened.AcknowledgeIntegration(ctx, task.ID); err == nil {
		t.Fatal("unknown partial was marked fully reconciled")
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatal("unknown observation was deleted", err)
	}
	// A foreign/malformed private file is not accepted or rewritten.
	before := strings.Replace(string(bytes), owner.binding, strings.Repeat("a", 64), 1)
	if err = os.WriteFile(path, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.IntegrationReport(ctx, task.ID); err == nil {
		t.Fatal("foreign private observation adopted")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != before {
		t.Fatal("foreign observation was rewritten", err)
	}
}

func TestKnownIntegrationSettlementRemovesOnlyItsObservation(t *testing.T) {
	s, _ := testStore(t)
	ctx := WithCredential(context.Background(), "synthetic-browser")
	r, binding := integrationRequest("known-observation")
	_, owner, err := s.BeginIntegration(ctx, r, binding)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owner.Issue(ctx); err != nil {
		t.Fatal(err)
	}
	actual := json.RawMessage(`{"actual":true}`)
	if err = owner.Observe(ctx, actual); err != nil {
		t.Fatal(err)
	}
	path, _ := s.integrationObservationPath(owner.ID())
	if _, err = os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if _, err = owner.Settle(ctx, protocol.TaskOutcome{Status: "completed", Result: actual}); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("acknowledged private preview retained", err)
	}
	if err = owner.Observe(ctx, actual); err == nil {
		t.Fatal("late observation resurrected settled preview")
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("late observation recreated private file", err)
	}
}
