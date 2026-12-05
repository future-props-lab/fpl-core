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
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
)

func TestManagementKeysHTTPPreserveBrowserGovernanceAndSemanticRPCScopes(t *testing.T) {
	b, _, _ := businessFixture(t)
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	cipher, err := secrets.Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	b.Identity.Keys = &identity.Keys{Store: b.Identity.Store, Cipher: cipher}
	b.Tenants.AuthorizeCredential = b.Identity.Store.ModelTaskAuthorizer(b.Identity.Keys.AuthorizeTask)
	mux := http.NewServeMux()
	b.Identity.Install(mux)
	b.Install(mux)
	handler := Boundary(b.Identity.Origin, mux)
	a, err := b.Identity.Store.CreatePrepared(context.Background(), "key-http-user", "Key HTTP user", "synthetic-http-password", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := b.Identity.Store.Issue(context.Background(), a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	w := request(t, handler, "POST", "/v1/account/api-keys", `{"name":"Synthetic","scopes":["studio:read"]}`, &owner, b.Identity.Origin)
	if w.Code != 201 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("create", w.Code, w.Body.String())
	}
	var created struct {
		Key    identity.APIKey `json:"api_key"`
		Secret string          `json:"secret"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.Secret == "" {
		t.Fatal(err)
	}
	keyPath := "/v1/account/api-keys/" + created.Key.ID
	for _, days := range []string{"null", "0", "366", "1.5", "\"30\""} {
		w := request(t, handler, "POST", "/v1/account/api-keys", `{"name":"Invalid expiry","scopes":["studio:read"],"expires_in_days":`+days+`}`, &owner, b.Identity.Origin)
		if w.Code != 422 {
			t.Fatal("invalid expiry accepted", days, w.Code)
		}
	}
	w = request(t, handler, "GET", "/v1/account/api-keys", "", &owner, "")
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "[") || strings.Contains(w.Body.String(), created.Secret) {
		t.Fatal("list", w.Code)
	}
	w = request(t, handler, "POST", keyPath+"/secret", "", &owner, b.Identity.Origin)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "reauthentication_required") {
		t.Fatal("missing confirmation accepted", w.Code)
	}
	w = request(t, handler, "POST", "/v1/auth/reauth", `{"password":"wrong"}`, &owner, b.Identity.Origin)
	if w.Code != 401 || !strings.Contains(w.Body.String(), "invalid_credentials") {
		t.Fatal("wrong password", w.Code)
	}
	w = request(t, handler, "POST", "/v1/auth/reauth", `{"password":"synthetic-http-password"}`, &owner, b.Identity.Origin)
	if w.Code != 204 {
		t.Fatal("reauth", w.Code, w.Body.String())
	}
	w = request(t, handler, "POST", keyPath+"/secret", "", &owner, b.Identity.Origin)
	if w.Code != 200 || !strings.Contains(w.Body.String(), created.Secret) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("reveal", w.Code)
	}
	bearer := func(method, path, body, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, b.Identity.Origin+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+created.Secret)
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "core_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := bearer("GET", "/v1/model-categories", "", ""); w.Code != 200 {
		t.Fatal("read key", w.Code, w.Body.String())
	}
	if w := bearer("POST", "/v1/rpc", `{"method":"task.find","params":{"session_id":"s","request_id":"absent"}}`, ""); w.Code != 200 {
		t.Fatal("POST read RPC denied", w.Code, w.Body.String())
	}
	if w := bearer("POST", "/v1/rpc", `{"method":"resource.upload.begin","params":{}}`, ""); w.Code != 403 {
		t.Fatal("read key wrote through RPC", w.Code)
	}
	if w := bearer("POST", "/v1/tasks", `{}`, ""); w.Code != 403 {
		t.Fatal("read key submitted paid task", w.Code)
	}
	for _, path := range []string{"/v1/account/api-keys", "/v1/identity/accounts", "/v1/identity/me"} {
		if w := bearer("GET", path, "", ""); w.Code != 401 {
			t.Fatal("key entered browser governance", path, w.Code)
		}
	}
	if w := bearer("GET", "/v1/model-categories", "", "invalid-session"); w.Code != 401 {
		t.Fatal("bad cookie fell back to bearer", w.Code)
	}
	if w := bearer("POST", "/v1/rpc", `{"method":"resource.find","params":{}}`, owner.Token); w.Code != 403 {
		t.Fatal("cookie CSRF bypassed using bearer", w.Code)
	}
	if w := request(t, handler, "POST", keyPath+"/revoke", `{}`, &owner, b.Identity.Origin); w.Code != 422 {
		t.Fatal("missing CAS accepted", w.Code)
	}
	if w := request(t, handler, "POST", keyPath+"/revoke", `{"expected_revision":0}`, &owner, b.Identity.Origin); w.Code != 200 {
		t.Fatal("revoke", w.Code, w.Body.String())
	}
	if w := bearer("GET", "/v1/model-categories", "", ""); w.Code != 401 {
		t.Fatal("revoked HTTP key accepted", w.Code)
	}
	if w := request(t, handler, "DELETE", keyPath, `{"expected_revision":1}`, &owner, b.Identity.Origin); w.Code != 204 {
		t.Fatal("delete", w.Code)
	}
}
