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
)

type resourceCatalogTestAuthority struct {
	testAuthority
	calls  int
	method string
	revoke bool
}

func (a *resourceCatalogTestAuthority) ResourceCatalog(_ context.Context, token, method string, _ any) (json.RawMessage, error) {
	if token != "synthetic-token" {
		panic("foreign account token")
	}
	a.calls++
	a.method = method
	if a.revoke {
		a.revoked = true
	}
	if method == "file" {
		return json.RawMessage(`{"data_base64":"SGVsbG8="}`), nil
	}
	return json.RawMessage(`{"items":[]}`), nil
}
func TestResourceCatalogRetainsAccountCSRFAndFreshReadBoundaries(t *testing.T) {
	a := &resourceCatalogTestAuthority{}
	h, e := New(Config{Origin: "http://127.0.0.1:9361", CoreOrigin: "http://127.0.0.1:9361", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
	if e != nil {
		t.Fatal(e)
	}
	handler := h.Handler(http.NotFoundHandler())
	sum := sha256.Sum256([]byte("synthetic-token"))
	csrf := h.csrf(hex.EncodeToString(sum[:]))
	call := func(method, path string, signed, validCSRF bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:9361"+path, strings.NewReader(`{}`))
		r.Header.Set("Origin", "http://127.0.0.1:9361")
		if signed {
			r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
		}
		if validCSRF {
			r.Header.Set("X-CSRF-Token", csrf)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "/v1/core/resource-sources", false, false); w.Code != 401 || a.calls != 0 {
		t.Fatal("anonymous read", w.Code)
	}
	if w := call("POST", "/v1/core/resource-sources", true, false); w.Code != 403 || a.calls != 0 {
		t.Fatal("CSRF bypass", w.Code)
	}
	if w := call("GET", "/v1/core/resource-sources", true, false); w.Code != 200 || a.method != "sources" {
		t.Fatal("catalog unavailable", w.Code, w.Body.String())
	}
	if w := call("POST", "/v1/core/resource-sources", true, true); w.Code != 200 || a.method != "add-source" {
		t.Fatal("authorized source mutation unavailable", w.Code)
	}
	if w := call("GET", "/v1/core/resource-sources/official/items/fixture/file?path=preview.svg", true, false); w.Code != 200 || w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatal("resource bytes escaped safe boundary", w.Code, w.Header())
	}
	a.revoke = true
	if w := call("GET", "/v1/core/resource-sources", true, false); w.Code != 401 || strings.Contains(w.Body.String(), `"items"`) {
		t.Fatal("revoked read returned catalogue", w.Code)
	}
}
