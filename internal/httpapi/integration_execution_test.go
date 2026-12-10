package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestIntegrationBrowserHTTPValidatesCallsAndKeepsPrivateScope(t *testing.T) {
	var calls atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "9007199254740993") || r.Header.Get("Authorization") != "Bearer synthetic-execution-secret" {
			t.Error("private prepared input not sent correctly")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":9007199254740993,"scale":1.0,"echo":"synthetic-execution-secret"}`)
	}))
	defer remote.Close()
	b, h, other := businessFixture(t)
	ctx := context.Background()
	a, err := b.Identity.Store.CreatePrepared(ctx, "execution-user", "Synthetic user", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	user, err := b.Identity.Store.Issue(ctx, a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"name":"Owned API","method":"POST","url":%q,"body_template":"{{ input }}","auth_kind":"bearer","secret":"synthetic-execution-secret"}`, remote.URL)
	w := request(t, h, "POST", "/v1/integrations/tool-apis", body, &user, b.Identity.Origin)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var created struct{ ID string }
	if err = json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	base := "/v1/integrations/tool-apis/" + created.ID
	input := `{"input":{"input":{"id":9007199254740993,"scale":1.0}}}`
	if w = request(t, h, "POST", base+"/validate", input, &user, ""); w.Code != 403 || calls.Load() != 0 {
		t.Fatal("missing CSRF dispatched", w.Code, calls.Load())
	}
	w = request(t, h, "POST", base+"/validate", input, &user, b.Identity.Origin)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) || strings.Contains(w.Body.String(), "synthetic-execution-secret") {
		t.Fatal(w.Code, w.Body.String())
	}
	call := `{"request_id":"explicit-browser-call","expected_revision":0,"input":{"input":{"id":9007199254740993,"scale":1.0}}}`
	w = request(t, h, "POST", base+"/call", call, &user, b.Identity.Origin)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var task protocol.Task
	if err = json.Unmarshal(w.Body.Bytes(), &task); err != nil || task.Status != "completed" || task.Outcome == nil {
		t.Fatal(w.Body.String(), err)
	}
	if strings.Contains(w.Body.String(), "synthetic-execution-secret") || !strings.Contains(w.Body.String(), "9007199254740993") {
		t.Fatal("private/precise call response", w.Body.String())
	}
	w = request(t, h, "POST", base+"/call", call, &user, b.Identity.Origin)
	if w.Code != 200 || calls.Load() != 2 {
		t.Fatal("same call repeated external request", w.Code, calls.Load(), w.Body.String())
	}
	path := "/v1/integrations/tasks/" + task.ID
	if w = request(t, h, "GET", path, "", &other, ""); w.Code != 404 {
		t.Fatal("foreign integration task read", w.Code)
	}
	w = request(t, h, "GET", path, "", &user, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), `"connection":`) || strings.Contains(w.Body.String(), "go_credential_id") {
		t.Fatal("private task metadata exposed", w.Code, w.Body.String())
	}
	if w = request(t, h, "GET", path+"/events", "", &user, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "task_outcome") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestApplicationIntegrationSDKUsesFiniteCoreTaskPortsAndRejectsPlugin(t *testing.T) {
	var calls atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, "actual response") }))
	defer remote.Close()
	b, _, _ := businessFixture(t)
	ctx := context.Background()
	server := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + server.Listener.Addr().String()
	mux := http.NewServeMux()
	b.Identity.Install(mux)
	hub := b.Install(mux)
	defer hub.Close()
	server.Config.Handler = Boundary(b.Identity.Origin, mux)
	server.Start()
	defer server.Close()
	a, err := b.Identity.Store.CreatePrepared(ctx, "sdk-execution-user", "User", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: "http://127.0.0.1:33333", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Grant(ctx, a.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	browser, err := b.Identity.Store.Issue(ctx, a.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	sdk, err := client.New(server.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	raw, err := sdk.MutateIntegration(ctx, browser.Token, protocol.IntegrationMutation{Kind: "tool-apis", Action: "create", Input: json.RawMessage(fmt.Sprintf(`{"name":"SDK API","url":%q}`, remote.URL))})
	if err != nil {
		t.Fatal(err)
	}
	var item struct{ ID string }
	if err = json.Unmarshal(raw, &item); err != nil {
		t.Fatal(err)
	}
	task, err := sdk.CallIntegration(ctx, browser.Token, "tool-apis", item.ID, json.RawMessage(`{"request_id":"sdk-call","expected_revision":0}`))
	if err != nil || task.Outcome == nil || calls.Load() != 1 {
		t.Fatal(task, err, calls.Load())
	}
	if _, err = sdk.Task(ctx, browser.Token, task.ID); err == nil {
		t.Fatal("generic app RPC borrowed Core global task")
	}
	if read, err := sdk.IntegrationTask(ctx, browser.Token, task.ID); err != nil || read.ID != task.ID {
		t.Fatal(read, err)
	}
	if events, err := sdk.IntegrationTaskEvents(ctx, browser.Token, task.ID, 0); err != nil || len(events) == 0 {
		t.Fatal(events, err)
	}
	plugin, err := b.Identity.Store.DelegateApplication(ctx, app.ID, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.CallIntegration(ctx, plugin.Token, "tool-apis", item.ID, json.RawMessage(`{"request_id":"plugin-call","expected_revision":0}`)); err == nil || calls.Load() != 1 {
		t.Fatal("plugin borrowed browser execution authority", err)
	}
	if _, err = sdk.IntegrationTask(ctx, plugin.Token, task.ID); err == nil {
		t.Fatal("plugin borrowed browser task view")
	}
	if err = b.Identity.Store.RevokeApplication(ctx, a.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.IntegrationTask(ctx, browser.Token, task.ID); err == nil {
		t.Fatal("revoked grant read integration result")
	}
}

func TestLateBrowserRevocationRetainsKnownFactWithoutExposingValidationPreview(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		fmt.Fprint(w, "private-validation-preview")
	}))
	defer remote.Close()
	b, h, user := businessFixture(t)
	w := request(t, h, "POST", "/v1/integrations/tool-apis", fmt.Sprintf(`{"name":"Revocation API","url":%q}`, remote.URL), &user, b.Identity.Origin)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var item struct{ ID string }
	if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- request(t, h, "POST", "/v1/integrations/tool-apis/"+item.ID+"/validate", `{}`, &user, b.Identity.Origin)
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("remote not entered")
	}
	if err := b.Identity.Store.Revoke(context.Background(), user.Token); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case response := <-done:
		if response.Code != 401 || strings.Contains(response.Body.String(), "private-validation-preview") {
			t.Fatal("late revoked response exposed private preview", response.Code, response.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("validation did not settle")
	}
	account, err := b.Identity.Store.Session(context.Background(), user.Token, "core")
	if err == nil {
		t.Fatal("revoked original session still valid", account)
	}
	// A fresh login can read the account's known receipt; revocation did not
	// erase the already received result or turn it into another request.
	owner, err := b.Identity.Store.LocalOwner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	profile, err := b.Tenants.Open(context.Background(), owner)
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := profile.Store.Tasks(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, task := range tasks {
		if task.Request.ConnectionID == item.ID {
			found = true
			if task.Outcome == nil || task.Outcome.Status != "completed" {
				t.Fatal("known result erased on revocation", task)
			}
		}
	}
	if !found {
		t.Fatal("original validation receipt missing")
	}
}

func TestValidationReconcileReturnsOriginalReleasedContractForPrivateUnissuedAttempt(t *testing.T) {
	b, h, user := businessFixture(t)
	ctx := context.Background()
	account, err := b.Identity.Store.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := b.Tenants.Open(ctx, account)
	if err != nil {
		t.Fatal(err)
	}
	session, err := b.Identity.Store.Session(ctx, user.Token, "core")
	if err != nil {
		t.Fatal(err)
	}
	r := taskstore.Request{RequestID: "unissued-validation-contract", ApplicationID: "core", Kind: "integration", Capability: "tools", ConnectionID: "synthetic-unissued-api", Model: "tool_api", Prompt: "Synthetic unissued validation", Parameters: map[string]any{"operation": "validate", "revision": 0}}
	task, _, err := profile.Store.BeginIntegration(taskstore.WithCredential(ctx, session.Digest), r, taskstore.IntegrationBinding{Version: 1, Kind: "tool_api", Operation: "validate", ResourceID: r.ConnectionID})
	if err != nil {
		t.Fatal(err)
	}
	if err = profile.Store.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	path := "/v1/integrations/validation-attempts/" + task.ID + "/reconcile"
	w := request(t, h, "POST", path, `{}`, &user, b.Identity.Origin)
	var released protocol.ValidationReconcile
	if err = json.Unmarshal(w.Body.Bytes(), &released); err != nil || w.Code != 200 || released.ID != task.ID || released.Status != "not-started" || !released.Released {
		t.Fatal("source released receipt not preserved", w.Code, w.Body.String(), err)
	}
	w = request(t, h, "POST", path, `{}`, &user, b.Identity.Origin)
	if err = json.Unmarshal(w.Body.Bytes(), &released); err != nil || w.Code != 200 || !released.Released || released.Status != "not-started" {
		t.Fatal("reconcile response not idempotent", w.Code, w.Body.String(), err)
	}
}
