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

func TestPluginDelegationRequiresOriginalAudienceAndSurvivesBrowserLogout(t *testing.T) {
	i, handler := identityFixture(t)
	ctx := context.Background()
	owner, err := i.Store.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	app, err := i.Store.Register(ctx, identity.Application{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:33335", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := i.Store.Grant(ctx, owner.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	core, err := i.Store.Issue(ctx, owner.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	source, err := i.Store.Issue(ctx, owner.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	call := func(token string, browser bool) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"application_id": app.ID, "session": token})
		r := httptest.NewRequest("POST", i.Origin+"/v1/identity/plugin-session", strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer "+app.Token)
		if browser {
			r.Header.Set("Origin", i.Origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call(core.Token, false); w.Code != 401 {
		t.Fatal("Core audience delegated", w.Code)
	}
	if w := call(source.Token, true); w.Code != 403 {
		t.Fatal("browser called service-only delegation", w.Code)
	}
	w := call(source.Token, false)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var delegated identity.Credentials
	if json.Unmarshal(w.Body.Bytes(), &delegated) != nil || delegated.Token == source.Token || delegated.Account.ID != owner.ID {
		t.Fatal("invalid delegated identity")
	}
	if err := i.Store.Revoke(ctx, source.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := i.Store.Session(ctx, delegated.Token, app.ID); err != nil {
		t.Fatal("plugin unexpectedly depends on browser logout", err)
	}
	if w := call(source.Token, false); w.Code != 401 {
		t.Fatal("revoked original delegated again", w.Code)
	}
	if _, err := i.Store.Session(ctx, delegated.Token, "core"); err == nil {
		t.Fatal("delegation changed audience")
	}
	if err := i.Store.RevokeApplication(ctx, owner.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := i.Store.Session(ctx, delegated.Token, app.ID); err == nil {
		t.Fatal("application revocation did not revoke plugin")
	}
}
