package apphost

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type integrationsTestAuthority struct {
	testAuthority
	revokeOnRead bool
	kind         string
	offset       int
}

func (a *integrationsTestAuthority) IntegrationCatalog(_ context.Context, token, kind string) (json.RawMessage, error) {
	if token != "synthetic-token" {
		panic("wrong audience session")
	}
	a.kind = kind
	if a.revokeOnRead {
		a.revoked = true
	}
	return json.RawMessage(`{"items":[{"id":"owned-integration"}]}`), nil
}
func (a *integrationsTestAuthority) IntegrationValidationAttempts(_ context.Context, token string, offset int) (json.RawMessage, error) {
	if token != "synthetic-token" {
		panic("wrong audience session")
	}
	a.offset = offset
	return json.RawMessage(`{"items":[],"has_more":false}`), nil
}
func TestIntegrationsPageAliasesUseAudienceAndRejectLateRevocation(t *testing.T) {
	a := &integrationsTestAuthority{}
	h, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
	if err != nil {
		t.Fatal(err)
	}
	handler := h.Handler(http.NotFoundHandler())
	call := func(path string, signed bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://127.0.0.1:9364"+path, nil)
		if signed {
			r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("/v1/integrations/tool-apis", false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	for _, prefix := range []string{"/v1/core/integrations/", "/v1/integrations/"} {
		for _, kind := range []string{"tool-apis", "mcp", "skills"} {
			if w := call(prefix+kind, true); w.Code != 200 || a.kind != kind || !strings.Contains(w.Body.String(), "owned-integration") {
				t.Fatal(w.Code, w.Body.String())
			}
		}
	}
	if w := call("/v1/integrations/validation-attempts?offset=100", true); w.Code != 200 || a.offset != 100 {
		t.Fatal(w.Code)
	}
	if w := call("/v1/integrations/validation-attempts?offset=-1", true); w.Code != 422 {
		t.Fatal(w.Code)
	}
	for _, path := range []string{"/v1/resource-library/imports", "/v1/core/resource-library/imports"} {
		if w := call(path, true); w.Code != 200 || !strings.Contains(w.Body.String(), "owned-receipt") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	a.revokeOnRead = true
	if w := call("/v1/integrations/mcp", true); w.Code != 401 || strings.Contains(w.Body.String(), "owned-integration") {
		t.Fatal("late revoked read", w.Code, w.Body.String())
	}
}

func (a *integrationsTestAuthority) ResourceImports(_ context.Context, token string) ([]protocol.ResourceImportReceipt, error) {
	if token != "synthetic-token" {
		panic("wrong audience session")
	}
	if a.revokeOnRead {
		a.revoked = true
	}
	return []protocol.ResourceImportReceipt{{ID: "owned-receipt", Resources: []protocol.ResourceImportAssociation{}}}, nil
}
