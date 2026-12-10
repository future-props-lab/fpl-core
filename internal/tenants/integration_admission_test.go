package tenants

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrationrun"
	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func integrationClaimRequest() (taskstore.Request, taskstore.IntegrationBinding) {
	return protocol.Execution{ApplicationID: "core", RequestID: "integration-claim", Kind: "integration", Capability: "tools", ConnectionID: "source", Model: "tool_api.call", Parameters: map[string]any{}}, taskstore.IntegrationBinding{Version: 1, Kind: "tool_api", Operation: "call", ResourceID: "source"}
}
func TestIntegrationAdmissionSharesStopFenceAndNeverAdoptsAnotherAccount(t *testing.T) {
	m, a := integrationManager(t)
	ctx := taskstore.WithCredential(context.Background(), "synthetic-browser")
	tenant, err := m.Open(ctx, a)
	if err != nil || tenant.IntegrationJobs == nil {
		t.Fatal("required manager not installed", err)
	}
	request, binding := integrationClaimRequest()
	if _, owned, err := m.AdmitIntegration(ctx, "other", request, binding); err == nil || owned != nil {
		t.Fatal("foreign/unopened account admitted", err)
	}
	if err = m.PrepareStop(ctx); err != nil {
		t.Fatal(err)
	}
	if _, owned, err := m.AdmitIntegration(ctx, a.ID, request, binding); err == nil || owned != nil {
		t.Fatal("stop fence missed new integration", err)
	}
	rows, err := tenant.Store.Tasks(ctx, false)
	if err != nil || len(rows) != 0 {
		t.Fatal("refused admission left task evidence", len(rows), err)
	}
}
func TestTenantCloseReleasesParentGateBeforeJoiningBlockedIntegrationAdmission(t *testing.T) {
	m, a := integrationManager(t)
	ctx := context.Background()
	tenant, err := m.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	config := integrations.Configuration{Repository: tenant.Integrations, Cipher: tenant.Cipher}
	raw, err := config.Mutate(ctx, "tool-apis", "create", "", json.RawMessage(`{"name":"Synthetic","method":"POST","url":"http://127.0.0.1:1/never-called","body_template":"${input}","parameters_schema":{"type":"object"}}`))
	if err != nil {
		t.Fatal(err)
	}
	var created struct{ ID string }
	if json.Unmarshal(raw, &created) != nil || created.ID == "" {
		t.Fatal("missing synthetic config")
	}
	if err = tenant.IntegrationJobs.Close(); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	unlocked := make(chan bool, 1)
	tenant.IntegrationJobs = integrationrun.New(integrationrun.Dependencies{Tasks: tenant.Store, Repository: tenant.Integrations, Preparer: integrationrun.Native{Cipher: tenant.Cipher}, Admit: func(ctx context.Context, _ taskstore.Request, _ taskstore.IntegrationBinding) (taskstore.Task, *taskstore.OwnedIntegration, error) {
		close(entered)
		<-ctx.Done()
		ok := m.mu.TryLock()
		if ok {
			m.mu.Unlock()
		}
		unlocked <- ok
		return taskstore.Task{}, nil, ctx.Err()
	}})
	started := make(chan error, 1)
	go func() {
		_, _, err := tenant.IntegrationJobs.Start(ctx, integrationrun.Authority{CredentialID: "synthetic-browser", Authorize: func(ctx context.Context) error { return ctx.Err() }}, integrationrun.Request{RequestID: "new", Kind: "tool_api", Operation: "call", ResourceID: created.ID, Input: json.RawMessage(`{"input":{}}`)})
		started <- err
	}()
	select {
	case <-entered:
	case err := <-started:
		t.Fatal("did not reach admission", err)
	case <-time.After(5 * time.Second):
		t.Fatal("admission did not begin")
	}
	closed := make(chan error, 2)
	go func() { closed <- m.Close() }()
	go func() { closed <- m.Close() }()
	select {
	case free := <-unlocked:
		if !free {
			t.Fatal("parent gate held while cancelling/joining child")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("close did not cancel blocked admission")
	}
	select {
	case err := <-started:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("cancelled preparation changed outcome", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("admission failed to retire")
	}
	for range 2 {
		select {
		case err := <-closed:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent close failed to finish")
		}
	}
	if _, err = m.Open(ctx, a); err == nil {
		t.Fatal("closed account gate reopened")
	}
}
func TestRevocationDoesNotRewriteImportedIntegrationOrUnknownOwners(t *testing.T) {
	m, a := integrationManager(t)
	ctx := taskstore.WithCredential(context.Background(), "synthetic-browser")
	tenant, err := m.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	request, binding := integrationClaimRequest()
	connection, err := taskstore.NewIntegrationConnection(binding)
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := tenant.Store.Admit(ctx, request, connection)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(task)
	if err = m.Revoke(ctx, a.ID, "core"); err != nil {
		t.Fatal("unowned integration obstructed account revocation", err)
	}
	after, err := tenant.Store.Task(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(after)
	if string(before) != string(encoded) {
		t.Fatal("a stored marker became live cancellation authority")
	}
}
