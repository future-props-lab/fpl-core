package apphost

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type libraryTestAuthority struct {
	testAuthority
	revokeOnRead bool
	query        protocol.LibraryQuery
}

func (a *libraryTestAuthority) FileLibraryPage(_ context.Context, token string, q protocol.LibraryQuery) (protocol.LibraryPage, error) {
	if token != "synthetic-token" {
		panic("foreign token")
	}
	a.query = q
	if a.revokeOnRead {
		a.revoked = true
	}
	return protocol.LibraryPage{Items: []protocol.LibraryEntry{{Resource: protocol.Resource{ID: "real-fact", Name: "Owned note.txt"}}}, Folders: []protocol.LibraryFolder{}, Breadcrumbs: []protocol.LibraryFolder{}}, nil
}
func (a *libraryTestAuthority) FileLibraryFolders(context.Context, string) ([]protocol.LibraryFolder, error) {
	return []protocol.LibraryFolder{{ID: "folder", Name: "Owned folder"}}, nil
}
func TestFileBrowserUsesAppAudienceAndRechecksRevocation(t *testing.T) {
	a := &libraryTestAuthority{}
	h, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
	if err != nil {
		t.Fatal(err)
	}
	handler := h.Handler(http.NotFoundHandler())
	call := func(signed bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://127.0.0.1:9364/v1/core/file-library?limit=1&search=Owned", nil)
		if signed {
			r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call(false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call(true); w.Code != 200 || !strings.Contains(w.Body.String(), "real-fact") || a.query.Limit != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	a.revokeOnRead = true
	if w := call(true); w.Code != 401 || strings.Contains(w.Body.String(), "real-fact") {
		t.Fatal("revoked read leaked", w.Code, w.Body.String())
	}
}
