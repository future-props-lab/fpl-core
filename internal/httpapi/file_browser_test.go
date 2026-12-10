package httpapi

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFileLibraryHTTPAndApplicationSDKReadRealOwnerResources(t *testing.T) {
	b, handler, owner := businessFixture(t)
	ctx := context.Background()
	created := request(t, handler, "POST", "/v1/rpc", `{"method":"resource.put","params":{"name":"Owned native note.txt","mime_type":"text/plain","data_base64":"bmF0aXZl"}}`, &owner, b.Identity.Origin)
	if created.Code != 200 {
		t.Fatal(created.Code, created.Body.String())
	}
	var resource protocol.Resource
	if err := json.Unmarshal(created.Body.Bytes(), &resource); err != nil || resource.ID == "" {
		t.Fatal("resource identity", err)
	}
	contentPath := "/v1/file-library/entries/" + resource.ID + "/content"
	if w := request(t, handler, "GET", contentPath, "", &owner, ""); w.Code != 200 || w.Body.String() != "native" || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request(t, handler, "GET", "/v1/file-library?kind=text&limit=1", "", &owner, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Owned native note.txt") {
		t.Fatal(w.Code, w.Body.String())
	}
	a, err := b.Identity.Store.CreatePrepared(ctx, "another", "Another", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Identity.Store.Issue(ctx, a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if w := request(t, handler, "GET", "/v1/file-library", "", &other, ""); w.Code != 200 || strings.Contains(w.Body.String(), "Owned native note.txt") {
		t.Fatal("cross-account facts", w.Code, w.Body.String())
	}
	if w := request(t, handler, "GET", contentPath, "", &other, ""); w.Code != 404 || strings.Contains(w.Body.String(), "native") {
		t.Fatal("foreign content", w.Code, w.Body.String())
	}
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-thought-workshop", Origin: "http://127.0.0.1:33333", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Identity.Store.Grant(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	session, err := b.Identity.Store.Issue(ctx, owner.Account.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	call := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", b.Identity.Origin+"/v1/applications/"+app.ID+"/rpc", strings.NewReader(`{"session":"`+session.Token+`","method":"file-library.page","params":{"limit":100,"kind":"all","sort":"updated"}}`))
		r.Header.Set("Authorization", "Bearer "+app.Token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call(); w.Code != 200 || !strings.Contains(w.Body.String(), "Owned native note.txt") {
		t.Fatal("SDK facts", w.Code, w.Body.String())
	}
	if err := b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if w := call(); w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "Owned native note.txt") {
		t.Fatal("revoked SDK access", w.Code, w.Body.String())
	}
	tenant, err := b.Tenants.Open(ctx, owner.Account)
	if err != nil {
		t.Fatal(err)
	}
	metadata, _ := json.Marshal(map[string]any{"folders": []any{}, "entries": map[string]any{resource.ID: map[string]any{"metadata": map[string]any{"core_library_hidden": true}}}})
	if _, err := tenant.Store.SaveConfig(ctx, "file_browser_metadata_v1", metadata, 0); err != nil {
		t.Fatal(err)
	}
	if w := request(t, handler, "GET", contentPath, "", &owner, ""); w.Code != 404 || strings.Contains(w.Body.String(), "native") {
		t.Fatal("library-removed content", w.Code, w.Body.String())
	}
	if _, err := tenant.Store.Resource(ctx, resource.ID); err != nil {
		t.Fatal("removal destroyed original", err)
	}
	hidden, _ := json.Marshal([]string{resource.ID})
	if _, err := tenant.Store.SaveConfig(ctx, "hidden_resources", hidden, 0); err != nil {
		t.Fatal(err)
	}
	if w := request(t, handler, "GET", contentPath, "", &owner, ""); w.Code != 404 || strings.Contains(w.Body.String(), "native") {
		t.Fatal("hidden content", w.Code, w.Body.String())
	}
}
