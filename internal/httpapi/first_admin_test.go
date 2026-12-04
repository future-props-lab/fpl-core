package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/identity"
)

func TestFirstAdminHTTPDefaultsToExplicitProofAndPasswordLogin(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	store, err := identity.Initialize(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	proof, _, err := store.FirstAdminProof(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	prepared := 0
	api := Identity{Store: store, Origin: "http://127.0.0.1:19310", BootstrapUnused: func(context.Context, identity.Account) error { return nil }, BootstrapPrepare: func(context.Context, identity.Account) error { prepared++; return nil }}
	mux := http.NewServeMux()
	api.Install(mux)
	handler := Boundary(api.Origin, mux)
	if w := request(t, handler, "POST", "/v1/session/local", "{}", nil, api.Origin); w.Code != 403 {
		t.Fatal("default unauthenticated admin session enabled", w.Code)
	}
	if w := request(t, handler, "GET", "/v1/auth/bootstrap", "", nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"needs_setup":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	body, _ := json.Marshal(map[string]string{"token": proof, "username": "first-admin", "display_name": "First Admin", "password": "synthetic-initial-password"})
	for _, origin := range []string{"", "http://evil.invalid"} {
		w := request(t, handler, "POST", "/v1/auth/bootstrap", string(body), nil, origin)
		if w.Code != 403 {
			t.Fatal("bootstrap without exact origin", w.Code)
		}
	}
	missing := request(t, handler, "POST", "/v1/auth/bootstrap", `{"username":"first-admin","password":"synthetic-initial-password"}`, nil, api.Origin)
	if missing.Code != 401 {
		t.Fatal("bootstrap without original proof", missing.Code)
	}
	r := httptest.NewRequest("POST", api.Origin+"/v1/auth/bootstrap", strings.NewReader(string(body)))
	r.Header.Set("Origin", api.Origin)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: "core_session", Value: "stale-previous-installation"})
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 200 || prepared != 1 || strings.Contains(w.Body.String(), proof) {
		t.Fatal(w.Code, w.Body.String(), prepared)
	}
	var sessionCookie, csrf string
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "core_session" {
			sessionCookie = cookie.Value
			if !cookie.HttpOnly {
				t.Fatal("session cookie readable by script")
			}
		}
		if cookie.Name == "core_csrf" {
			csrf = cookie.Value
		}
	}
	if sessionCookie == "" || csrf == "" {
		t.Fatal("missing proper browser session")
	}
	if _, err = store.Session(ctx, sessionCookie, "core"); err != nil {
		t.Fatal(err)
	}
	if w = request(t, handler, "POST", "/v1/auth/bootstrap", string(body), nil, api.Origin); w.Code != 409 {
		t.Fatal("proof replay changed administrator", w.Code)
	}
	if w = request(t, handler, "POST", "/v1/auth/login", `{"username":"first-admin","password":"synthetic-initial-password"}`, nil, api.Origin); w.Code != 200 {
		t.Fatal("compatible explicit password login", w.Code, w.Body.String())
	}
	if w = request(t, handler, "GET", "/v1/auth/bootstrap", "", nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"needs_setup":false`) {
		t.Fatal("first-account route stayed active", w.Code, w.Body.String())
	}
}

func TestBootstrapStatusHTTPForExistingAccountsDoesNotHideStorageFailure(t *testing.T) {
	ctx := context.Background()
	i, _ := identityFixture(t)
	i.AllowLocalSession = false
	i.BootstrapUnused = func(context.Context, identity.Account) error { return nil }
	i.BootstrapPrepare = func(context.Context, identity.Account) error { return nil }
	mux := http.NewServeMux()
	i.Install(mux)
	handler := Boundary(i.Origin, mux)
	if _, err := i.Store.Create(ctx, "existing-admin", "Existing admin", "synthetic-existing-password", "admin", ""); err != nil {
		t.Fatal(err)
	}
	w := request(t, handler, "GET", "/v1/auth/bootstrap", "", nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"needs_setup":false`) {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request(t, handler, "POST", "/v1/auth/bootstrap", `{"token":"synthetic-known-long-proof-format","username":"takeover","password":"synthetic-new-password"}`, nil, i.Origin)
	if w.Code != 409 {
		t.Fatal("read status enabled re-bootstrap", w.Code, w.Body.String())
	}
	i.Store.Close()
	w = request(t, handler, "GET", "/v1/auth/bootstrap", "", nil, "")
	if w.Code < 500 {
		t.Fatal("broken store reported existing account success", w.Code)
	}
}
