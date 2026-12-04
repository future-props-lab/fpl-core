package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
)

func identityFixture(t *testing.T) (Identity, http.Handler) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	store, err := identity.Initialize(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	i := Identity{Store: store, Origin: "http://127.0.0.1:19310", AllowLocalSession: true}
	mux := http.NewServeMux()
	i.Install(mux)
	return i, Boundary(i.Origin, mux)
}
func request(t *testing.T, handler http.Handler, method, path, body string, credentials *identity.Credentials, origin string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://127.0.0.1:19310"+path, bytes.NewBufferString(body))
	r.Header.Set("Content-Type", "application/json")
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if credentials != nil {
		r.AddCookie(&http.Cookie{Name: "core_session", Value: credentials.Token})
		r.Header.Set("X-Core-CSRF", credentials.CSRF)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}
func TestIdentityHTTPRejectsCrossSiteAndPreservesCurrentAccount(t *testing.T) {
	i, handler := identityFixture(t)
	ctx := context.Background()
	if w := request(t, handler, "POST", "/v1/session/local", "{}", nil, "http://evil.invalid"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	w := request(t, handler, "POST", "/v1/session/local", "{}", nil, i.Origin)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.SameSite != http.SameSiteStrictMode {
			t.Fatal("cookie is not strict")
		}
		if cookie.Name == "core_session" && !cookie.HttpOnly {
			t.Fatal("session readable by page")
		}
	}
	a, err := i.Store.Create(ctx, "ordinary", "Ordinary", "test-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	c, err := i.Store.Issue(ctx, a.ID, "core", 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	w = request(t, handler, "POST", "/v1/session/local", "{}", &c, i.Origin)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var result struct {
		Owner identity.Account `json:"owner"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Owner.ID != a.ID {
		t.Fatal("local session silently switched to administrator")
	}
	w = request(t, handler, "GET", "/v1/identity/accounts", "", &c, "")
	if w.Code != 403 {
		t.Fatal("ordinary user read account administration", w.Code)
	}
	c.CSRF = "wrong"
	w = request(t, handler, "POST", "/v1/identity/logout", "{}", &c, i.Origin)
	if w.Code != 403 {
		t.Fatal("CSRF bypass", w.Code)
	}
	r := httptest.NewRequest("GET", "http://evil.invalid/v1/identity/me", nil)
	r.Header.Set("X-Forwarded-Host", "127.0.0.1:19310")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("forwarded host trusted", w.Code)
	}
}

func TestHTTPStrictInputAndApplicationCredentials(t *testing.T) {
	i, handler := identityFixture(t)
	ctx := context.Background()
	owner, err := i.Store.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c, err := i.Store.Issue(ctx, owner.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	w := request(t, handler, "POST", "/v1/identity/accounts", `{"username":"other","display_name":"Other","password":"test-password-123","unexpected":true}`, &c, i.Origin)
	if w.Code != 422 {
		t.Fatal("unknown input accepted", w.Code)
	}
	app, err := i.Store.Register(ctx, identity.Application{ID: "dsh-thought-workshop", Origin: "http://127.0.0.1:19363", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	code, _, err := i.Store.Code(ctx, owner.ID, app.ID)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"application_id": app.ID, "code": code})
	r := httptest.NewRequest("POST", i.Origin+"/v1/identity/exchange", bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+app.Token)
	r.Header.Set("Origin", i.Origin)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("browser used app-only secret endpoint", w.Code)
	}
	r = httptest.NewRequest("POST", i.Origin+"/v1/identity/exchange", bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+app.Token)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var got identity.Credentials
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Account.ID != owner.ID {
		t.Fatal("wrong account")
	}
	w = request(t, handler, "GET", "/v1/identity/me", "", &got, "")
	if w.Code != 401 {
		t.Fatal("application session accepted as Core session", w.Code)
	}
}
