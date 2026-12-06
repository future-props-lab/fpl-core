package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestScopedApplicationRPCChecksAuthenticatedAudienceBeforeBusiness(t *testing.T) {
	b, _, owner := businessFixture(t)
	ctx := context.Background()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-visual-workshop", Origin: "http://127.0.0.1:9361", Callback: "/apps/auth/callback"}, "")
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
	calls := 0
	b.AdmitRPC = func(ctx context.Context, account, application, method string) error {
		calls++
		if account != owner.Account.ID || application != app.ID || method != "resource.put" {
			t.Fatal("untrusted scope", account, application, method)
		}
		return fault.New(409, "source_scope_pending", "synthetic unpublished capability")
	}
	mux := http.NewServeMux()
	hub := b.Install(mux)
	defer hub.Close()
	call := func(token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", b.Identity.Origin+"/v1/applications/"+app.ID+"/rpc", strings.NewReader(`{"session":"`+token+`","method":"resource.put","params":{"name":"denied.txt","mime_type":"text/plain","data_base64":"YWJj"}}`))
		r.Header.Set("Authorization", "Bearer "+app.Token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := call("unknown"); w.Code != 401 || calls != 0 {
		t.Fatal("unauthenticated gate invoked", w.Code, calls)
	}
	if w := call(session.Token); w.Code != 409 || calls != 1 {
		t.Fatal("scope denied too late", w.Code, calls)
	}
	tenant, err := b.Tenants.Open(ctx, owner.Account)
	if err != nil {
		t.Fatal(err)
	}
	if found, err := tenant.Store.FindResource(ctx, app.ID, "denied.txt", "text/plain", "", 3); err != nil || found != nil {
		t.Fatal("denied write persisted", err)
	}
}
