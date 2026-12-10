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

func TestAssistantBrowserAndPublicSDKPreserveAccountStateAndConflict(t *testing.T) {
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
	call := func(method, path, body string, credentials *identity.Credentials, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, b.Identity.Origin+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if credentials != nil {
			r.AddCookie(&http.Cookie{Name: "core_session", Value: credentials.Token})
			r.Header.Set("X-Core-CSRF", credentials.CSRF)
		}
		w := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(w, r)
		return w
	}
	if w := call("POST", "/v1/amadeus/conversations", "", nil, b.Identity.Origin); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/v1/amadeus/conversations", "", &owner, ""); w.Code != 403 {
		t.Fatal("CSRF bypass", w.Code)
	}
	w := call("POST", "/v1/amadeus/conversations", "", &owner, b.Identity.Origin)
	var c protocol.Conversation
	if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil || w.Code != 200 || c.ID == "" {
		t.Fatal(w.Code, w.Body.String(), err)
	}
	var sdks []*client.Client
	var sessions []string
	for _, name := range []string{"visual-workshop", "presentation-workshop"} {
		a, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-" + name, Origin: "http://127.0.0.1:19372", Callback: "/apps/auth/callback"}, "")
		if err != nil {
			t.Fatal(err)
		}
		if err = b.Identity.Store.Grant(ctx, owner.Account.ID, a.ID); err != nil {
			t.Fatal(err)
		}
		s, err := b.Identity.Store.Issue(ctx, owner.Account.ID, a.ID, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		sdk, err := client.New(srv.URL, a.ID, a.Token)
		if err != nil {
			t.Fatal(err)
		}
		defer sdk.CloseIdleConnections()
		sdks = append(sdks, sdk)
		sessions = append(sessions, s.Token)
	}
	q := protocol.AssistantRequest{ConversationID: c.ID, Input: json.RawMessage(`{"expected_revision":0,"role":"user","content":"保留正文"}`)}
	if _, err := sdks[0].Assistant(ctx, sessions[0], "assistant.message", q); err != nil {
		t.Fatal(err)
	}
	raw, err := sdks[1].Assistant(ctx, sessions[1], "assistant.detail", protocol.AssistantRequest{ConversationID: c.ID})
	if err != nil || !strings.Contains(string(raw), "保留正文") {
		t.Fatal(string(raw), err)
	}
	_, err = sdks[1].Assistant(ctx, sessions[1], "assistant.message", q)
	var public *fault.Error
	if !errors.As(err, &public) || public.Code != "revision_conflict" || public.ExpectedRevision == nil || *public.ExpectedRevision != 0 || public.CurrentRevision == nil || *public.CurrentRevision != 1 || !strings.Contains(string(public.Current), c.ID) {
		t.Fatal("lost public conflict snapshot", err)
	}
	if _, err = sdks[0].Assistant(ctx, owner.Token, "assistant.detail", q); err == nil {
		t.Fatal("Core session adopted as app audience")
	}
	raw, err = sdks[0].Assistant(ctx, sessions[0], "assistant.active", protocol.AssistantRequest{})
	if err != nil || string(raw) != "null" {
		t.Fatal(string(raw), err)
	}
	user, err := b.Identity.Store.CreatePrepared(ctx, "assistant-other", "Other", "synthetic-long-password", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Identity.Store.Issue(ctx, user.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/amadeus/conversations/" + c.ID
	if w := call("GET", path, "", &other, ""); w.Code != 404 {
		t.Fatal("cross account read", w.Code)
	}
	if w := call("GET", "/v1/amadeus/conversations", "", &other, ""); w.Code != 200 || strings.Contains(w.Body.String(), c.ID) {
		t.Fatal("cross account list", w.Code)
	}
	if w := call("POST", path+"/runs/forged/events", `{}`, &owner, b.Identity.Origin); w.Code != 410 || !strings.Contains(w.Body.String(), "server_owned_run") {
		t.Fatal(w.Code, w.Body.String())
	}
	if err = b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, "dsh-visual-workshop"); err != nil {
		t.Fatal(err)
	}
	if _, err = sdks[0].Assistant(ctx, sessions[0], "assistant.detail", q); err == nil {
		t.Fatal("revoked app read assistant")
	}
	if _, err = sdks[1].Assistant(ctx, sessions[1], "assistant.detail", protocol.AssistantRequest{ConversationID: c.ID}); err != nil {
		t.Fatal("unrelated app grant lost", err)
	}
	q = protocol.AssistantRequest{ConversationID: c.ID, Input: json.RawMessage(`{"tool_name":"edit","arguments":{"内容":"已核对"}}`)}
	raw, err = sdks[1].Assistant(ctx, sessions[1], "assistant.propose", q)
	if err != nil {
		t.Fatal(err)
	}
	var action struct {
		ID     string `json:"id"`
		Digest string `json:"arguments_sha256"`
	}
	if err = json.Unmarshal(raw, &action); err != nil || action.ID == "" || len(action.Digest) != 64 {
		t.Fatal(string(raw), err)
	}
	q.ActionID = action.ID
	q.Input = json.RawMessage(`{"approve":true,"arguments_sha256":"` + action.Digest + `"}`)
	if _, err = sdks[1].Assistant(ctx, sessions[1], "assistant.decide", q); err != nil {
		t.Fatal(err)
	}
	if _, err = sdks[1].Assistant(ctx, sessions[1], "assistant.decide", q); err == nil {
		t.Fatal("approval executed twice")
	}
	raw, err = sdks[1].Assistant(ctx, sessions[1], "assistant.detail", protocol.AssistantRequest{ConversationID: c.ID})
	if err != nil || !strings.Contains(string(raw), `"status":"approved"`) {
		t.Fatal(string(raw), err)
	}
}
