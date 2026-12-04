package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
)

func TestApplicationCatalogRPCBindsAccountAudienceAndCAS(t *testing.T) {
	b, handler, owner := businessFixture(t)
	ctx := context.Background()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:33334", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	issue := func(id string) string {
		t.Helper()
		if err := b.Identity.Store.Grant(ctx, id, app.ID); err != nil {
			t.Fatal(err)
		}
		session, err := b.Identity.Store.Issue(ctx, id, app.ID, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return session.Token
	}
	session := issue(owner.Account.ID)
	invoke := func(token, method, params string) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(map[string]any{"session": token, "method": method, "params": json.RawMessage(params)})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", b.Identity.Origin+"/v1/applications/"+app.ID+"/rpc", strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer "+app.Token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := invoke(owner.Token, "model.catalog", `{}`); w.Code != 401 {
		t.Fatal("Core audience accepted by app catalog", w.Code)
	}
	for _, params := range []string{
		`{"owner":"other"}`,
		`{"account_id":"other"}`,
	} {
		if w := invoke(session, "model.catalog", params); w.Code != 422 {
			t.Fatal("caller selected catalog owner", w.Code)
		}
	}
	if w := invoke(session, "model.catalog.mutate", `{"entity":"provider","action":"create","input":{"expected_catalog_revision":0,"name":"Synthetic","owner_user_id":"other"}}`); w.Code != 422 {
		t.Fatal("unknown nested mutation fields accepted", w.Code)
	}
	w := invoke(session, "model.catalog.mutate", `{"entity":"provider","action":"create","input":{"expected_catalog_revision":0,"name":"Synthetic","kind":"openai","api_key":"never-expose-synthetic-key"}}`)
	if w.Code != 200 || strings.Contains(w.Body.String(), "never-expose") {
		t.Fatal("catalog mutation or credential redaction", w.Code)
	}
	if w := invoke(session, "model.catalog", `{}`); w.Code != 200 || !strings.Contains(w.Body.String(), "Synthetic") || strings.Contains(w.Body.String(), "never-expose") {
		t.Fatal("public catalog read", w.Code)
	}
	if w := invoke(session, "model.catalog.defaults", `{"default_model_ids":{},"expected_revision":0}`); w.Code != 409 {
		t.Fatal("stale defaults overwrite", w.Code)
	}
	if w := invoke(session, "model.catalog.defaults", `{"default_model_ids":{},"expected_revision":1}`); w.Code != 200 {
		t.Fatal("current defaults mutation", w.Code)
	}
	other, err := b.Identity.Store.CreatePrepared(ctx, "catalog-other", "Other", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	if w := invoke(issue(other.ID), "model.catalog", `{}`); w.Code != 200 || strings.Contains(w.Body.String(), "Synthetic") {
		t.Fatal("catalog crossed account boundary", w.Code)
	}
	if err := b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if w := invoke(session, "model.catalog", `{}`); w.Code != 401 {
		t.Fatal("revoked app session read catalog", w.Code)
	}
}
