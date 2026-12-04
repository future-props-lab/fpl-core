package httpapi

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIntegrationUnknownReceiptsHTTPAndSDKStayWithinOwner(t *testing.T) {
	b, handler, owner := businessFixture(t)
	ctx := context.Background()
	if w := request(t, handler, "GET", "/v1/resource-library/imports", "", nil, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := request(t, handler, "GET", "/v1/resource-library/imports", "", &owner, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatal(w.Code, w.Body.String())
	}
	tenant, err := b.Tenants.Open(ctx, owner.Account)
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := tenant.Store.Admit(ctx, taskstore.Request{RequestID: "unknown-check", Kind: "integration", Model: "tool_api", ConnectionID: "owned-tool", ApplicationID: "core", SessionID: "synthetic"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tenant.Store.Transition(ctx, task.ID, "queued", func(t *taskstore.Task) error { t.Status = "recoverable"; return nil }); err != nil {
		t.Fatal(err)
	}
	if w := request(t, handler, "GET", "/v1/integrations/validation-attempts", "", &owner, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "owned-tool") || !strings.Contains(w.Body.String(), `"status":"unknown"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	a, err := b.Identity.Store.CreatePrepared(ctx, "another", "Another", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Identity.Store.Issue(ctx, a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if w := request(t, handler, "GET", "/v1/integrations/validation-attempts", "", &other, ""); w.Code != 200 || strings.Contains(w.Body.String(), "owned-tool") {
		t.Fatal(w.Code, w.Body.String())
	}
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-visual-workshop", Origin: "http://127.0.0.1:33333", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Identity.Store.Grant(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	session, err := b.Identity.Store.Issue(ctx, owner.Account.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	call := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", b.Identity.Origin+"/v1/applications/"+app.ID+"/rpc", strings.NewReader(`{"session":"`+session.Token+`","method":"integrations.validation-attempts","params":{"offset":0}}`))
		r.Header.Set("Authorization", "Bearer "+app.Token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call(); w.Code != 200 || !strings.Contains(w.Body.String(), "owned-tool") {
		t.Fatal(w.Code, w.Body.String())
	}
	if err := b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if w := call(); w.Code != 401 || strings.Contains(w.Body.String(), "owned-tool") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request(t, handler, "GET", "/v1/integrations/validation-attempts?offset=oops", "", &owner, ""); w.Code != 422 {
		t.Fatal(w.Code, w.Body.String())
	}
}
