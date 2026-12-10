package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/identity"
)

func TestApplicationPasswordPublicSDKCannotPromotePluginOrOtherAudience(t *testing.T) {
	b, _, _ := businessFixture(t)
	ctx := context.Background()
	srv := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + srv.Listener.Addr().String()
	mux := http.NewServeMux()
	b.Identity.Install(mux)
	srv.Config.Handler = Boundary(b.Identity.Origin, mux)
	srv.Start()
	defer srv.Close()
	a, err := b.Identity.Store.CreatePrepared(ctx, "app-admin", "Admin", "synthetic-admin-password", "admin", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-visual-workshop", Origin: "http://127.0.0.1:19361", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Grant(ctx, a.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	code, _, err := b.Identity.Store.Code(ctx, a.ID, app.ID)
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := b.Identity.Store.Exchange(ctx, app.ID, app.Token, code)
	if err != nil {
		t.Fatal(err)
	}
	sdk, err := client.New(srv.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	if err = sdk.ReauthenticateApplication(ctx, credentials.Token, "wrong"); err == nil {
		t.Fatal("wrong password accepted")
	}
	if err = sdk.ReauthenticateApplication(ctx, credentials.Token, "synthetic-admin-password"); err != nil {
		t.Fatal(err)
	}
	session, _ := b.Identity.Store.Session(ctx, credentials.Token, app.ID)
	if err = b.Identity.Store.RequireLocalAdministrator(ctx, session, true); err != nil {
		t.Fatal(err)
	}
	plugin, err := sdk.DelegatePlugin(ctx, credentials.Token)
	if err != nil {
		t.Fatal(err)
	}
	err = sdk.ReauthenticateApplication(ctx, plugin.Token, "synthetic-admin-password")
	var e *client.Error
	if !errors.As(err, &e) || e.Status != 403 || e.Code != "browser_session_required" {
		t.Fatal(err)
	}
	core, err := b.Identity.Store.Issue(ctx, a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err = sdk.ReauthenticateApplication(ctx, core.Token, "synthetic-admin-password"); err == nil {
		t.Fatal("Core cookie adopted as app identity")
	}
	if err = sdk.ReauthenticateApplication(ctx, app.Token, "synthetic-admin-password"); err == nil {
		t.Fatal("app credential adopted as user")
	}
	if err = b.Identity.Store.RevokeApplication(ctx, a.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if err = sdk.ReauthenticateApplication(ctx, credentials.Token, "synthetic-admin-password"); err == nil {
		t.Fatal("revoked app proved password")
	}
}
