package tenants

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestServiceStopIncludesRetiredUnknownIntegrationEvidence(t *testing.T) {
	m, a := integrationManager(t)
	ctx := taskstore.WithCredential(context.Background(), "synthetic-browser")
	tenant, err := m.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	request, binding := integrationClaimRequest()
	task, owned, err := m.AdmitIntegration(ctx, a.ID, request, binding)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owned.Issue(ctx); err != nil {
		t.Fatal(err)
	}
	if err = owned.Observe(ctx, json.RawMessage(`{"dispatched":true,"complete":false}`)); err != nil {
		t.Fatal(err)
	}
	if _, err = owned.Unconfirmed(ctx, json.RawMessage(`{"partial":"observed"}`)); err != nil {
		t.Fatal(err)
	}
	before, _ := tenant.Store.Task(ctx, task.ID)
	for range 2 {
		if err = m.PrepareStop(ctx); err == nil || m.Stopping() {
			t.Fatal("unknown integration did not refuse stop/reopen admission", err)
		}
	}
	after, _ := tenant.Store.Task(ctx, task.ID)
	x, _ := json.Marshal(before)
	y, _ := json.Marshal(after)
	if string(x) != string(y) {
		t.Fatal("stop changed unknown task")
	}
	if _, err = owned.Settle(ctx, protocol.TaskOutcome{Status: "failed", Error: &protocol.TaskError{Code: "confirmed_failure", Message: "synthetic independently confirmed receipt"}}); err != nil {
		t.Fatal(err)
	}
	if err = m.PrepareStop(ctx); err != nil {
		t.Fatal("actual confirmed receipt did not release blocker", err)
	}
}

func TestServiceStopChecksInactiveUnopenedProfileWithoutRecovery(t *testing.T) {
	m, a := integrationManager(t)
	ctx := taskstore.WithCredential(context.Background(), "synthetic-browser")
	tenant, err := m.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	request, binding := integrationClaimRequest()
	task, owner, err := m.AdmitIntegration(ctx, a.ID, request, binding)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owner.Issue(ctx); err != nil {
		t.Fatal(err)
	}
	if err = owner.Observe(ctx, json.RawMessage(`{"complete":false}`)); err != nil {
		t.Fatal(err)
	}
	if _, err = owner.Unconfirmed(ctx, nil); err != nil {
		t.Fatal(err)
	}
	before, _ := tenant.Store.Task(ctx, task.ID)
	root := m.root
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	a.Active = false
	if err = reopened.PrepareStopForAccounts(ctx, []protocol.Account{a}); err == nil || reopened.Stopping() {
		t.Fatal("inactive account bypassed stop", err)
	}
	if len(reopened.opened) != 0 {
		t.Fatal("stop probe opened/recovered tenant")
	}
	s, err := taskstore.Open(ctx, filepath.Join(reopened.location(a), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	after, err := s.Task(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	x, _ := json.Marshal(before)
	y, _ := json.Marshal(after)
	if string(x) != string(y) {
		t.Fatal("inactive stop probe changed original evidence")
	}
}
