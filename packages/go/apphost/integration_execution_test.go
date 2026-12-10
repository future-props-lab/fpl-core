package apphost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type executionTestAuthority struct {
	testAuthority
	calls          int
	revokeOnReturn bool
}

func (a *executionTestAuthority) observed(token string) {
	if token != "synthetic-token" {
		panic("incorrect application audience session")
	}
	a.calls++
	if a.revokeOnReturn {
		a.revoked = true
	}
}
func (a *executionTestAuthority) ValidateIntegration(_ context.Context, token, kind, id string, input json.RawMessage) (json.RawMessage, error) {
	a.observed(token)
	return json.RawMessage(`{"response_preview":"private-preview","check":{"ok":true}}`), nil
}
func (a *executionTestAuthority) CallIntegration(_ context.Context, token, kind, id string, input json.RawMessage) (protocol.Task, error) {
	a.observed(token)
	return protocol.Task{ID: "core-owned-integration", Status: "completed"}, nil
}
func (a *executionTestAuthority) ReconcileIntegrationValidation(_ context.Context, token, id string) (protocol.ValidationReconcile, error) {
	a.observed(token)
	return protocol.ValidationReconcile{ID: id, Status: "completed", Released: true}, nil
}
func (a *executionTestAuthority) IntegrationTask(_ context.Context, token, id string) (protocol.Task, error) {
	a.observed(token)
	return protocol.Task{ID: id, Status: "interrupted"}, nil
}
func (a *executionTestAuthority) IntegrationTaskEvents(_ context.Context, token, id string, after int64) ([]protocol.TaskEvent, error) {
	a.observed(token)
	return []protocol.TaskEvent{{Sequence: after + 1, Kind: "task_status", Value: json.RawMessage(`{"status":"processing"}`)}}, nil
}
func (a *executionTestAuthority) CancelIntegrationTask(_ context.Context, token, id string) (protocol.Task, error) {
	a.observed(token)
	return protocol.Task{ID: id, Status: "cancelled"}, nil
}

func TestIntegrationExecutionAliasesUseBrowserCSRFAndRecheckBeforePrivateResponse(t *testing.T) {
	a := &executionTestAuthority{}
	h, err := New(Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
	if err != nil {
		t.Fatal(err)
	}
	handler := h.Handler(http.NotFoundHandler())
	session, err := a.Introspect(context.Background(), "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, csrf bool, bearer bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, h.cfg.Origin+path, strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		if bearer {
			r.Header.Set("Authorization", "Bearer synthetic-token")
		} else {
			r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
		}
		if csrf {
			r.Header.Set("Origin", h.cfg.Origin)
			r.Header.Set("X-CSRF-Token", h.csrf(session.ID))
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("POST", "/v1/integrations/mcp/id/validate", false, false); w.Code != 403 || a.calls != 0 {
		t.Fatal("missing CSRF called Core", w.Code, a.calls)
	}
	if w := call("POST", "/v1/integrations/mcp/id/validate", true, true); w.Code < 400 || a.calls != 0 {
		t.Fatal("Bearer borrowed browser execution", w.Code, a.calls)
	}
	for _, prefix := range []string{"/v1/integrations", "/v1/core/integrations"} {
		for _, kind := range []string{"mcp", "tool-apis"} {
			for _, operation := range []string{"validate", "call"} {
				if w := call("POST", prefix+"/"+kind+"/id/"+operation, true, false); w.Code != 200 {
					t.Fatal(w.Code, w.Body.String())
				}
			}
		}
		for _, route := range []struct{ method, path string }{{"POST", "/validation-attempts/id/reconcile"}, {"GET", "/tasks/id"}, {"GET", "/tasks/id/events?after=2"}, {"POST", "/tasks/id/cancel"}} {
			if w := call(route.method, prefix+route.path, true, false); w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
		}
	}
	a.revokeOnReturn = true
	if w := call("POST", "/v1/integrations/mcp/id/validate", true, false); w.Code != 401 || strings.Contains(w.Body.String(), "private-preview") {
		t.Fatal("late revoke exposed preview", w.Code, w.Body.String())
	}
}
