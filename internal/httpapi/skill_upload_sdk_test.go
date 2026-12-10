package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestSkillUploadPublicSDKKeepsServiceAndAudienceCredentialsSeparate(t *testing.T) {
	b, _, owner := businessFixture(t)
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
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: "http://127.0.0.1:33333", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Grant(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	browser, err := b.Identity.Store.Issue(ctx, owner.Account.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	sdk, err := client.New(server.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	raw, media := nativeSkillForm(t, "")
	out, err := sdk.UploadSkill(ctx, browser.Token, "", media, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var row struct{ ID string }
	if json.Unmarshal(out, &row) != nil || row.ID == "" {
		t.Fatal(string(out))
	}
	raw, media = nativeSkillForm(t, "0")
	if _, err = sdk.UploadSkill(ctx, browser.Token, row.ID, media, bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	plugin, err := b.Identity.Store.DelegateApplication(ctx, app.ID, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sdk.UploadSkill(ctx, plugin.Token, "", media, bytes.NewReader(raw))
	var problem *client.Error
	if !errors.As(err, &problem) || problem.Status != 403 || problem.Code != "browser_session_required" {
		t.Fatal("plugin promoted to uploader", err)
	}
	change := protocol.IntegrationMutation{Kind: "skills", Action: "delete", ID: row.ID, Input: json.RawMessage(`{"expected_revision":1}`)}
	if _, err = sdk.MutateIntegration(ctx, plugin.Token, change); err == nil {
		t.Fatal("plugin promoted to deleter")
	}
	for range 2 {
		if _, err = sdk.MutateIntegration(ctx, browser.Token, change); err != nil {
			t.Fatal(err)
		}
	}
	if err = b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.UploadSkill(ctx, browser.Token, row.ID, media, bytes.NewReader(raw)); err == nil {
		t.Fatal("revoked grant uploaded")
	}
	if _, err = sdk.UploadSkill(ctx, browser.Token, "../escape", media, bytes.NewReader(raw)); err == nil {
		t.Fatal("unbounded SDK path")
	}
}
