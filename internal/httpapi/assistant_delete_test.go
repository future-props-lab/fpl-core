package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestAssistantDeletePublicBrowserQueryScopeAndCAS(t *testing.T) {
	b, h, owner := businessFixture(t)
	ctx := context.Background()
	w := request(t, h, "POST", "/v1/amadeus/conversations", "", &owner, b.Identity.Origin)
	var c protocol.Conversation
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	path := "/v1/amadeus/conversations/" + c.ID
	for _, query := range []string{"", "?expected_revision=-1", "?expected_revision=0&expected_revision=1"} {
		if w = request(t, h, "DELETE", path+query, "", &owner, b.Identity.Origin); w.Code != 422 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if w = request(t, h, "DELETE", path+"?expected_revision=0", "", &owner, ""); w.Code != 403 {
		t.Fatal("missing deletion CSRF", w.Code)
	}
	foreign, err := b.Identity.Store.CreatePrepared(ctx, "delete-other", "Other", "synthetic-other-password", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Identity.Store.Issue(ctx, foreign.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if w = request(t, h, "DELETE", path+"?expected_revision=0", "", &other, b.Identity.Origin); w.Code != 404 {
		t.Fatal("cross-account deletion", w.Code)
	}
	if w = request(t, h, "DELETE", path+"?expected_revision=1", "", &owner, b.Identity.Origin); w.Code != 409 || !strings.Contains(w.Body.String(), c.ID) {
		t.Fatal("deletion CAS snapshot", w.Code, w.Body.String())
	}
	if w = request(t, h, "DELETE", path+"?expected_revision=0", "", &owner, b.Identity.Origin); w.Code != 200 || !strings.Contains(w.Body.String(), `"deleted":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = request(t, h, "GET", path, "", &owner, ""); w.Code != 404 {
		t.Fatal("deleted conversation still visible", w.Code)
	}
}
func TestAssistantDeletePublicApplicationSDKRetainsOriginalSession(t *testing.T) {
	b, _, owner := businessFixture(t)
	ctx := context.Background()
	srv := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + srv.Listener.Addr().String()
	mux := http.NewServeMux()
	b.Identity.Install(mux)
	hub := b.Install(mux)
	defer hub.Close()
	srv.Config.Handler = Boundary(b.Identity.Origin, mux)
	srv.Start()
	defer srv.Close()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:19363", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Grant(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	session, err := b.Identity.Store.Issue(ctx, owner.Account.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	sdk, err := client.New(srv.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	raw, err := sdk.Assistant(ctx, session.Token, "assistant.create", protocol.AssistantRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var c protocol.Conversation
	if json.Unmarshal(raw, &c) != nil {
		t.Fatal("invalid created conversation")
	}
	revision := int64(1)
	q := protocol.AssistantRequest{ConversationID: c.ID, ExpectedRevision: &revision}
	_, err = sdk.Assistant(ctx, session.Token, "assistant.delete", q)
	var public *fault.Error
	if !errors.As(err, &public) || public.Code != "revision_conflict" || !strings.Contains(string(public.Current), c.ID) {
		t.Fatal("SDK lost deletion conflict", err)
	}
	revision = 0
	if _, err = sdk.Assistant(ctx, session.Token, "assistant.delete", q); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.Assistant(ctx, session.Token, "assistant.detail", protocol.AssistantRequest{ConversationID: c.ID}); !errors.As(err, &public) || public.Status != 404 {
		t.Fatal("SDK deletion did not persist", err)
	}
}
