package httpapi

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLibraryWritesHTTPAndSDKEnforceOwnerCSRFAndRevisions(t *testing.T) {
	b, handler, owner := businessFixture(t)
	ctx := context.Background()
	if w := request(t, handler, "POST", "/v1/file-library/folders", `{"name":"Denied"}`, &owner, ""); w.Code != 403 {
		t.Fatal("missing CSRF accepted", w.Code)
	}
	created := request(t, handler, "POST", "/v1/file-library/folders", `{"name":"Owned"}`, &owner, b.Identity.Origin)
	if created.Code != 200 {
		t.Fatal(created.Code, created.Body.String())
	}
	var folder protocol.LibraryFolder
	if err := json.Unmarshal(created.Body.Bytes(), &folder); err != nil || folder.ID == "" {
		t.Fatal(err)
	}
	put := request(t, handler, "POST", "/v1/rpc", `{"method":"resource.put","params":{"name":"original.txt","mime_type":"text/plain","data_base64":"bmF0aXZl"}}`, &owner, b.Identity.Origin)
	if put.Code != 200 {
		t.Fatal(put.Code, put.Body.String())
	}
	var resource protocol.Resource
	if err := json.Unmarshal(put.Body.Bytes(), &resource); err != nil {
		t.Fatal(err)
	}
	renamed := request(t, handler, "PATCH", "/v1/file-library/entries/"+resource.ID, `{"expected_revision":1,"name":"Renamed display.txt"}`, &owner, b.Identity.Origin)
	if renamed.Code != 200 {
		t.Fatal(renamed.Code, renamed.Body.String())
	}
	query, _ := json.Marshal(map[string]any{"method": "file-library.content", "params": map[string]string{"id": resource.ID}})
	content := request(t, handler, "POST", "/v1/rpc", string(query), &owner, b.Identity.Origin)
	var source protocol.LibraryContent
	if err := json.Unmarshal(content.Body.Bytes(), &source); err != nil || content.Code != 200 || source.Entry.Name != "Renamed display.txt" || source.Original.Name != "original.txt" || source.Original.SHA256 != source.Entry.SHA256 {
		t.Fatal("display mutated immutable receipt", content.Code, content.Body.String(), err)
	}
	otherAccount, err := b.Identity.Store.CreatePrepared(ctx, "other", "Other", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Identity.Store.Issue(ctx, otherAccount.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/file-library/folders/" + folder.ID
	if w := request(t, handler, "PATCH", path, `{"expected_revision":1,"name":"Foreign"}`, &other, b.Identity.Origin); w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: "http://127.0.0.1:33333", Callback: "/apps/auth/callback"}, "")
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
		raw, _ := json.Marshal(map[string]any{"session": session.Token, "method": "file-library.mutate", "params": protocol.LibraryMutation{Entity: "folders", Action: "patch", ID: folder.ID, Input: json.RawMessage(`{"expected_revision":1,"name":"SDK rename"}`)}})
		r := httptest.NewRequest("POST", b.Identity.Origin+"/v1/applications/"+app.ID+"/rpc", strings.NewReader(string(raw)))
		r.Header.Set("Authorization", "Bearer "+app.Token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call(); w.Code != 200 || !strings.Contains(w.Body.String(), "SDK rename") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call(); w.Code != 409 {
		t.Fatal("stale SDK write", w.Code, w.Body.String())
	}
	if err := b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if w := call(); w.Code != 401 {
		t.Fatal("revoked SDK write", w.Code, w.Body.String())
	}
	if w := request(t, handler, "DELETE", path+"?expected_revision=1", "", &owner, b.Identity.Origin); w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request(t, handler, "DELETE", path+"?expected_revision=2", "", &owner, b.Identity.Origin); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}
