package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOrdinaryBrowserOwnsIntegrationConfigurationWithCSRFAndAccountIsolation(t *testing.T) {
	b, h, admin := businessFixture(t)
	ctx := context.Background()
	a, err := b.Identity.Store.CreatePrepared(ctx, "configuration-user", "User", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	user, err := b.Identity.Store.Issue(ctx, a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	input := `{"name":"User owned","url":"http://127.0.0.1:1/not-contacted","auth_kind":"bearer","secret":"synthetic-core-secret"}`
	if w := request(t, h, "POST", "/v1/integrations/tool-apis", input, &user, ""); w.Code != 403 {
		t.Fatal("CSRF missing", w.Code)
	}
	w := request(t, h, "POST", "/v1/integrations/tool-apis", input, &user, b.Identity.Origin)
	if w.Code != 201 || strings.Contains(w.Body.String(), "synthetic-core-secret") {
		t.Fatal("ordinary configuration.manage", w.Code, w.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(w.Body.Bytes(), &created) != nil || created.ID == "" {
		t.Fatal(w.Body.String())
	}
	path := "/v1/integrations/tool-apis/" + created.ID
	if w := request(t, h, "GET", path, "", &admin, ""); w.Code != 404 {
		t.Fatal("foreign account read", w.Code, w.Body.String())
	}
	if w := request(t, h, "DELETE", path+"?expected_revision=0", "", &admin, b.Identity.Origin); w.Code != 404 {
		t.Fatal("foreign account delete", w.Code)
	}
	w = request(t, h, "PATCH", path, `{"name":"User updated","url":"http://127.0.0.1:1/not-contacted","auth_kind":"bearer","expected_revision":0}`, &user, b.Identity.Origin)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"has_secret":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request(t, h, "PATCH", path, `{"name":"Stale","url":"http://127.0.0.1:1/not-contacted","expected_revision":0}`, &user, b.Identity.Origin); w.Code != 409 || !strings.Contains(w.Body.String(), `"current"`) || strings.Contains(w.Body.String(), "synthetic-core-secret") {
		t.Fatal("CAS response", w.Code, w.Body.String())
	}
	if w := request(t, h, "DELETE", path+"?expected_revision=1", "", &user, b.Identity.Origin); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestApplicationConfigurationSDKUsesOriginalBrowserProvenanceAndFreshGrant(t *testing.T) {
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
	a, err := b.Identity.Store.CreatePrepared(ctx, "sdk-configuration-user", "User", "synthetic-password-123", "user", "", b.Tenants.Prepare)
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
	change := protocol.IntegrationMutation{Kind: "mcp", Action: "create", Input: json.RawMessage(`{"name":"SDK local","transport":"stdio","command":"synthetic-never-executed","environment":{"KEY":"synthetic-private-env"}}`)}
	out, err := sdk.MutateIntegration(ctx, browser.Token, change)
	if err != nil || strings.Contains(string(out), "synthetic-private-env") {
		t.Fatal(string(out), err)
	}
	var created struct {
		ID string `json:"id"`
	}
	json.Unmarshal(out, &created)
	if _, err = sdk.IntegrationRecord(ctx, browser.Token, "mcp", created.ID); err != nil {
		t.Fatal(err)
	}
	plugin, err := b.Identity.Store.DelegateApplication(ctx, app.ID, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sdk.MutateIntegration(ctx, plugin.Token, change)
	var problem *client.Error
	if !errors.As(err, &problem) || problem.Status != 403 || problem.Code != "browser_session_required" {
		t.Fatal("plugin promoted to configuration browser", err)
	}
	if err = b.Identity.Store.RevokeApplication(ctx, a.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.MutateIntegration(ctx, browser.Token, change); err == nil {
		t.Fatal("revoked grant wrote settings")
	}
	if _, err = sdk.IntegrationRecord(ctx, browser.Token, "mcp", created.ID); err == nil {
		t.Fatal("revoked grant read settings")
	}
}
