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

type fileWriteTestAuthority struct {
	testAuthority
	calls  int
	change protocol.LibraryMutation
}

func (a *fileWriteTestAuthority) MutateFileLibrary(_ context.Context, token string, m protocol.LibraryMutation) (json.RawMessage, error) {
	if token != "synthetic-token" {
		panic("wrong audience session")
	}
	a.calls++
	a.change = m
	return json.RawMessage(`{"id":"owned-folder"}`), nil
}
func TestLibraryWriteGatewayRequiresCSRFAndPreservesMutationScope(t *testing.T) {
	a := &fileWriteTestAuthority{}
	h, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.Introspect(context.Background(), "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, csrf bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, h.cfg.Origin+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
		if csrf {
			r.Header.Set("Origin", h.cfg.Origin)
			r.Header.Set("X-CSRF-Token", h.csrf(session.ID))
		}
		w := httptest.NewRecorder()
		h.Handler(http.NotFoundHandler()).ServeHTTP(w, r)
		return w
	}
	if w := call("POST", "/v1/core/file-library/folders", `{"name":"Folder"}`, false); w.Code != 403 || a.calls != 0 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/v1/core/file-library/folders", `{"name":"Folder"}`, true); w.Code != 200 || a.change.Entity != "folders" || a.change.Action != "create" {
		t.Fatal(w.Code, a.change)
	}
	if w := call("DELETE", "/v1/core/file-library/entries/owned?expected_revision=17", "", true); w.Code != 200 || a.change.Entity != "entries" || a.change.Action != "remove" || a.change.ID != "owned" || string(a.change.Input) != `{"expected_revision":17}` {
		t.Fatal(w.Code, a.change)
	}
	if w := call("DELETE", "/v1/core/file-library/entries/owned?expected_revision=0", "", true); w.Code != 422 {
		t.Fatal(w.Code)
	}
}
