package httpapi

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
)

func TestExpiredSSOReturnsToSameOriginExplicitLoginThenOriginalApplication(t *testing.T) {
	i, handler := identityFixture(t)
	ctx := context.Background()
	a, err := i.Store.Create(ctx, "sso-user", "SSO user", "synthetic-sso-password", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	app, err := i.Store.Register(ctx, identity.Application{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:19363", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	originalState := "synthetic-state & original"
	target := "/v1/identity/authorize?" + url.Values{"application_id": {app.ID}, "state": {originalState}}.Encode()
	c, err := i.Store.Issue(ctx, a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err = i.Store.Revoke(ctx, c.Token); err != nil {
		t.Fatal(err)
	}
	for _, cookies := range []*identity.Credentials{nil, &c} {
		w := request(t, handler, "GET", target, "", cookies, "")
		if w.Code != 303 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code, w.Body.String())
		}
		location, err := url.Parse(w.Header().Get("Location"))
		if err != nil || location.IsAbs() || location.Host != "" || location.Path != "/auth/login" {
			t.Fatal("unsafe login destination", w.Header().Get("Location"))
		}
		back, err := url.Parse(location.Query().Get("return_to"))
		if err != nil || back.Host != "" || back.Path != "/v1/identity/authorize" || len(back.Query()) != 2 || back.Query().Get("state") != originalState || back.Query().Get("application_id") != app.ID {
			t.Fatal("authorization context changed")
		}
	}
	w := request(t, handler, "POST", "/v1/identity/login", `{"username":"sso-user","password":"synthetic-sso-password"}`, nil, i.Origin)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	var login struct {
		CSRF string `json:"csrf"`
	}
	json.Unmarshal(w.Body.Bytes(), &login)
	fresh := identity.Credentials{CSRF: login.CSRF}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "core_session" {
			fresh.Token = cookie.Value
		}
	}
	w = request(t, handler, "GET", target, "", &fresh, "")
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	callback, err := url.Parse(w.Header().Get("Location"))
	if err != nil || callback.Scheme+"://"+callback.Host != app.Origin || callback.Path != app.Callback {
		t.Fatal("wrong registered application destination")
	}
	fragment, err := url.ParseQuery(callback.EscapedFragment())
	if err != nil || fragment.Get("state") != originalState || fragment.Get("code") == "" {
		t.Fatal("missing original state or single-use code")
	}
	session, err := i.Store.Exchange(ctx, app.ID, app.Token, fragment.Get("code"))
	if err != nil || session.Account.ID != a.ID {
		t.Fatal("login did not return original account", err)
	}
}
func TestSSOLoginReturnRejectsUnknownAndPollutedDestinations(t *testing.T) {
	i, h := identityFixture(t)
	ctx := context.Background()
	app, err := i.Store.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: "http://127.0.0.1:19361", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	state := strings.Repeat("s", 32)
	base := "/v1/identity/authorize?application_id=" + app.ID + "&state=" + state
	for _, path := range []string{base + "&return_to=https://evil.invalid", base + "&state=duplicate", base + "&application_id=foreign", "/v1/identity/authorize?application_id=" + app.ID + "&state=short", "/v1/identity/authorize?application_id=unknown&state=" + state} {
		w := request(t, h, "GET", path, "", nil, "")
		if w.Code < 400 || w.Header().Get("Location") != "" {
			t.Fatal("unsafe authorize input became login redirect", path, w.Code, w.Header().Get("Location"))
		}
	}
}
