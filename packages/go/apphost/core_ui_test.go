package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type catalogTestAuthority struct {
	testAuthority
	catalogReads, mutations int
	input                   protocol.CatalogMutation
	endDuringRead           bool
}

func (a *catalogTestAuthority) ModelCatalog(_ context.Context, session string) (json.RawMessage, error) {
	if session != "synthetic-token" {
		panic("foreign session")
	}
	a.catalogReads++
	if a.endDuringRead {
		a.revoked = true
	}
	return json.RawMessage(`{"revision":2,"providers":[],"suppliers":[],"default_model_ids":{}}`), nil
}
func (a *catalogTestAuthority) ModelCategories(_ context.Context, session string) (json.RawMessage, error) {
	if session != "synthetic-token" {
		panic("foreign session")
	}
	return json.RawMessage(`{"items":[]}`), nil
}
func (a *catalogTestAuthority) MutateModelCatalog(_ context.Context, session string, input protocol.CatalogMutation) (json.RawMessage, error) {
	if session != "synthetic-token" {
		panic("foreign session")
	}
	a.mutations++
	a.input = input
	return json.RawMessage(`{"revision":3}`), nil
}
func (a *catalogTestAuthority) SaveModelDefaults(_ context.Context, session string, input protocol.CatalogDefaults) (json.RawMessage, error) {
	if session != "synthetic-token" {
		panic("foreign session")
	}
	a.mutations++
	return json.RawMessage(`{"revision":4}`), nil
}

func TestEmbeddedCoreIdentityRuntimeAndCatalogUseOnlyAppSession(t *testing.T) {
	authority := &catalogTestAuthority{}
	host, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: authority, SessionSecret: []byte(strings.Repeat("s", 32)), OwnerAliases: map[string]string{"canonical-id": "legacy-owner"}})
	if err != nil {
		t.Fatal(err)
	}
	handler := host.Handler(http.NotFoundHandler())
	sum := sha256.Sum256([]byte("synthetic-token"))
	csrf := host.csrf(hex.EncodeToString(sum[:]))
	call := func(method, path, body string, signed, validCSRF bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:9364"+path, strings.NewReader(body))
		if signed {
			r.AddCookie(&http.Cookie{Name: host.prefix + "_session", Value: "synthetic-token"})
		}
		r.Header.Set("Origin", "http://127.0.0.1:9364")
		if validCSRF {
			r.Header.Set("X-CSRF-Token", csrf)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	// A workshop has no standalone Core catalog under its business routes.
	for _, path := range []string{"/v1/model-providers", "/v1/model-categories"} {
		if w := call("GET", path, "", true, false); w.Code != http.StatusNotFound {
			t.Fatal("unexpected standalone catalog route", path, w.Code)
		}
	}
	for _, path := range []string{"/v1/core/identity/me", "/v1/automation/runtime", "/v1/core/automation/runtime", "/v1/core/model-providers", "/v1/core/model-categories"} {
		if w := call("GET", path, "", false, false); w.Code != 401 {
			t.Fatal("anonymous shell data", path, w.Code)
		}
		w := call("GET", path, "", true, false)
		if w.Code != 200 {
			t.Fatal("embedded shell route", path, w.Code, w.Body.String())
		}
		if path == "/v1/core/identity/me" {
			var result struct {
				Account     protocol.Account
				Permissions []string
			}
			if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Account.ID != "canonical-id" || !result.Account.Active || len(result.Permissions) == 0 || strings.Contains(w.Body.String(), "legacy-owner") || strings.Contains(w.Body.String(), "synthetic-token") {
				t.Fatal("shell identity changed ownership or exposed a credential")
			}
		}
		if strings.HasSuffix(path, "/runtime") && strings.TrimSpace(w.Body.String()) != `{"local_browser":true}` {
			t.Fatal("independent gateway runtime contract differs", w.Body.String())
		}
	}
	if w := call("POST", "/v1/core/model-providers", `{"name":"Generated","expected_catalog_revision":2}`, true, false); w.Code != 403 || authority.mutations != 0 {
		t.Fatal("embedded config mutation bypassed CSRF")
	}
	if w := call("POST", "/v1/core/model-providers/provider/models", `{"slug":"generated","expected_catalog_revision":2}`, true, true); w.Code != 200 || authority.input.Entity != "model" || authority.input.Action != "create" || authority.input.Parent != "provider" {
		t.Fatal("catalog mutation route was not bound")
	}
	if w := call("DELETE", "/v1/core/model-entries/model?expected_catalog_revision=3", "", true, true); w.Code != 200 || authority.input.Entity != "model" || authority.input.ID != "model" || authority.input.Action != "delete" {
		t.Fatal("catalog delete route was not bound")
	}
	authority.endDuringRead = true
	if w := call("GET", "/v1/core/model-providers", "", true, false); w.Code != 401 || strings.Contains(w.Body.String(), `"providers"`) {
		t.Fatal("catalog response returned after session revocation")
	}
}
