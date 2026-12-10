package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type httpAgentProbe struct {
	after func()
	calls int
}

func (*httpAgentProbe) Available() bool { return true }
func (p *httpAgentProbe) Catalog(context.Context, map[string]json.RawMessage, string, string, bool, bool) (protocol.CodeAgentCatalog, error) {
	p.calls++
	out := codeagents.Unavailable()
	for i := range out.Items {
		out.Items[i].Status = "ready"
		out.Items[i].Available = true
		out.Items[i].Executable = "/private/synthetic-cli"
	}
	if p.after != nil {
		p.after()
	}
	return out, nil
}
func attachAgents(t *testing.T, b Business, p *httpAgentProbe) (Business, http.Handler) {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	if err := codeagents.Initialize(root, "test-core-instance"); err != nil {
		t.Fatal(err)
	}
	var err error
	b.Agents, err = codeagents.Open(root, "test-core-instance", p)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	b.Identity.Install(mux)
	hub := b.Install(mux)
	t.Cleanup(hub.Close)
	return b, Boundary(b.Identity.Origin, mux)
}
func TestCodeAgentBrowserHTTPRequiresFreshAdminProofAndRedactsOrdinaryPaths(t *testing.T) {
	b, _, _ := businessFixture(t)
	p := &httpAgentProbe{}
	b, h := attachAgents(t, b, p)
	ctx := context.Background()
	admin, err := b.Identity.Store.CreatePrepared(ctx, "agent-admin", "Admin", "synthetic-password-123", "admin", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := b.Identity.Store.Issue(ctx, admin.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	w := request(t, h, "GET", "/v1/code-agents", "", &owner, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "/private/synthetic-cli") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request(t, h, "POST", "/v1/code-agents/codex/enable", "{}", &owner, b.Identity.Origin)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "reauthentication_required") {
		t.Fatal(w.Code, w.Body.String())
	}
	s, err := b.Identity.Store.Session(ctx, owner.Token, "core")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Reauthenticate(ctx, s, "synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	w = request(t, h, "POST", "/v1/code-agents/codex/enable", "{}", &owner, b.Identity.Origin)
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request(t, h, "POST", "/v1/rpc", `{"method":"code-agents.catalog","params":{}}`, &owner, b.Identity.Origin)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "/private/synthetic-cli") {
		t.Fatal(w.Code, w.Body.String())
	}
	user, err := b.Identity.Store.CreatePrepared(ctx, "agent-user", "User", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := b.Identity.Store.Issue(ctx, user.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	w = request(t, h, "GET", "/v1/code-agents", "", &ordinary, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "/private/") || !strings.Contains(w.Body.String(), `"can_enable":false`) {
		t.Fatal(w.Code, w.Body.String())
	}
	before := p.calls
	w = request(t, h, "POST", "/v1/code-agents/pi/enable", "{}", &ordinary, b.Identity.Origin)
	if w.Code != 403 || p.calls != before {
		t.Fatal("ordinary user reached CLI enable probe", w.Code)
	}
}
func TestCodeAgentPublicSDKKeepsBrowserAudienceAndChecksLateRevocation(t *testing.T) {
	b, _, _ := businessFixture(t)
	p := &httpAgentProbe{}
	ctx := context.Background()
	srv := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + srv.Listener.Addr().String()
	b, h := attachAgents(t, b, p)
	srv.Config.Handler = h
	srv.Start()
	defer srv.Close()
	admin, err := b.Identity.Store.CreatePrepared(ctx, "sdk-agent-admin", "Admin", "synthetic-password-123", "admin", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:19363", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Grant(ctx, admin.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	browser, err := b.Identity.Store.Issue(ctx, admin.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	sdk, err := client.New(srv.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	out, err := sdk.CodeAgents(ctx, browser.Token, "", false)
	if err != nil || !out.CanEnable || len(out.Items) != len(codeagents.Definitions()) {
		t.Fatal(out, err)
	}
	plugin, err := sdk.DelegatePlugin(ctx, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sdk.CodeAgents(ctx, plugin.Token, "", false)
	var e *client.Error
	if !errors.As(err, &e) || e.Code != "browser_session_required" {
		t.Fatal("plugin promoted to local CLI browser", err)
	}
	if err = sdk.ReauthenticateApplication(ctx, browser.Token, "synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	if err = sdk.EnableCodeAgent(ctx, browser.Token, "pi"); err != nil {
		t.Fatal(err)
	}
	p.after = func() {
		if err := b.Identity.Store.RevokeApplication(ctx, admin.ID, app.ID); err != nil {
			t.Error(err)
		}
	}
	_, err = sdk.CodeAgents(ctx, browser.Token, "", false)
	if !errors.As(err, &e) || e.Status != 401 {
		t.Fatal("late revocation returned deployment paths", err)
	}
}
