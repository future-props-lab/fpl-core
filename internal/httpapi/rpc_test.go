package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestApplicationRPCRequiresAudienceGrantAndTaskOwnership(t *testing.T) {
	b, handler, owner := businessFixture(t)
	ctx := context.Background()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-thought-workshop", Origin: "http://127.0.0.1:33333", Callback: "/apps/auth/callback"}, "")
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
	tenant, err := b.Tenants.Open(ctx, owner.Account)
	if err != nil {
		t.Fatal(err)
	}
	private, _, err := tenant.Store.Admit(ctx, protocol.Execution{ApplicationID: "core", RequestID: "private", SessionID: "chat"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	invoke := func(sessionValue, method, params string, origin bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://127.0.0.1:19310/v1/applications/"+app.ID+"/rpc", strings.NewReader(`{"session":"`+sessionValue+`","method":"`+method+`","params":`+params+`}`))
		r.Header.Set("Authorization", "Bearer "+app.Token)
		r.Header.Set("Content-Type", "application/json")
		if origin {
			r.Header.Set("Origin", b.Identity.Origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := invoke(session.Token, "task.get", `{"id":"`+private.ID+`"}`, false); w.Code != 404 {
		t.Fatal("application read another application's task", w.Code)
	}
	owned, _, err := tenant.Store.Admit(ctx, protocol.Execution{ApplicationID: app.ID, RequestID: "own-history", SessionID: "chat"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	listed := invoke(session.Token, "task.list", "{}", false)
	var history struct {
		Items []protocol.Task `json:"items"`
	}
	if listed.Code != 200 || json.Unmarshal(listed.Body.Bytes(), &history) != nil || len(history.Items) != 1 || history.Items[0].ID != owned.ID {
		t.Fatal("task list crossed application scope", listed.Code, listed.Body.String())
	}
	if w := invoke(session.Token, "task.list", `{"application_id":"core"}`, false); w.Code != 422 {
		t.Fatal("caller selected a history audience", w.Code)
	}
	if w := invoke(owner.Token, "resource.upload.begin", `{"name":"test.txt","mime_type":"text/plain","byte_size":3}`, false); w.Code != 401 {
		t.Fatal("Core cookie reused as application session", w.Code)
	}
	if w := invoke(session.Token, "resource.upload.begin", `{"name":"test.txt","mime_type":"text/plain","byte_size":3}`, true); w.Code != 403 {
		t.Fatal("browser used service-only RPC", w.Code)
	}
	w := invoke(session.Token, "resource.upload.begin", `{"name":"test.txt","mime_type":"text/plain","byte_size":3,"application_id":"wrong-app"}`, false)
	if w.Code != 200 {
		t.Fatal("application upload begin", w.Code, w.Body.String())
	}
	var started struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	if w := invoke(session.Token, "resource.upload.append", `{"id":"`+started.ID+`","offset":0,"data_base64":"YWJj"}`, false); w.Code != 200 {
		t.Fatal("upload append", w.Code)
	}
	w = invoke(session.Token, "resource.upload.finish", `{"id":"`+started.ID+`"}`, false)
	var result protocol.Resource
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || result.ApplicationID != app.ID || result.ByteSize != 3 {
		t.Fatal("upload application identity not bound", w.Code)
	}
	if err := b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if w := invoke(session.Token, "resource.upload.status", `{"id":"`+started.ID+`"}`, false); w.Code != 401 {
		t.Fatal("revoked session accepted", w.Code)
	}
}

func TestBrowserRPCBindsApplicationAndDoesNotExposePrivateSnapshot(t *testing.T) {
	b, handler, owner := businessFixture(t)
	w := request(t, handler, http.MethodPost, "/v1/rpc", `{"method":"resource.put","params":{"name":"test.txt","mime_type":"text/plain","data_base64":"YWJj","application_id":"other-app"}}`, &owner, b.Identity.Origin)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"application_id":"core"`) {
		t.Fatal("browser resource application not bound", w.Code)
	}
	w = request(t, handler, http.MethodPost, "/v1/rpc", `{"method":"config.save","params":{"key":"credential:test","value":"forbidden"}}`, &owner, b.Identity.Origin)
	if w.Code != 403 {
		t.Fatal("arbitrary private config write accepted", w.Code)
	}
}
