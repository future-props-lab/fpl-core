package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOwnedArchiveHTTPAndPublicSDKKeepDisplayNamesAndImmutableReceipts(t *testing.T) {
	b, handler, owner := businessFixture(t)
	ctx := context.Background()
	folderResponse := request(t, handler, "POST", "/v1/file-library/folders", `{"name":"Parent"}`, &owner, b.Identity.Origin)
	var folder protocol.LibraryFolder
	if folderResponse.Code != 200 || json.Unmarshal(folderResponse.Body.Bytes(), &folder) != nil {
		t.Fatal(folderResponse.Code, folderResponse.Body.String())
	}
	child, _ := json.Marshal(map[string]any{"name": "Empty", "parent_id": folder.ID})
	if w := request(t, handler, "POST", "/v1/file-library/folders", string(child), &owner, b.Identity.Origin); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	created := request(t, handler, "POST", "/v1/rpc", `{"method":"resource.put","params":{"name":"original.txt","mime_type":"text/plain","data_base64":"bmF0aXZl"}}`, &owner, b.Identity.Origin)
	var original protocol.Resource
	if created.Code != 200 || json.Unmarshal(created.Body.Bytes(), &original) != nil {
		t.Fatal(created.Code, created.Body.String())
	}
	patch, _ := json.Marshal(map[string]any{"name": "Renamed.txt", "folder_id": folder.ID, "expected_revision": 1})
	if w := request(t, handler, "PATCH", "/v1/file-library/entries/"+original.ID, string(patch), &owner, b.Identity.Origin); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	exported := request(t, handler, "GET", "/v1/file-library/folder-export?folder_id="+folder.ID, "", &owner, "")
	if exported.Code != 200 {
		t.Fatal(exported.Code, exported.Body.String())
	}
	archive, err := zip.NewReader(bytes.NewReader(exported.Body.Bytes()), int64(exported.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(archive.File) != 2 || archive.File[0].Name != "Empty/" || archive.File[1].Name != "Renamed.txt" {
		t.Fatal(archive.File)
	}
	source, err := archive.File[1].Open()
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(source)
	source.Close()
	if string(body) != "native" {
		t.Fatal("original lost")
	}
	server := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + server.Listener.Addr().String()
	mux := http.NewServeMux()
	b.Identity.Install(mux)
	hub := b.Install(mux)
	defer hub.Close()
	server.Config.Handler = Boundary(b.Identity.Origin, mux)
	server.Start()
	defer server.Close()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: "http://127.0.0.1:33333", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Grant(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	session, err := b.Identity.Store.Issue(ctx, owner.Account.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	sdk, err := client.New(server.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := sdk.FileLibraryExportPlan(ctx, session.Token, protocol.LibraryExportQuery{FolderID: folder.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Members) != 2 || plan.Members[1].Original == nil || plan.Members[1].Original.Name != "original.txt" || plan.Members[1].Path != "Renamed.txt" {
		t.Fatal("SDK receipt/display coupled", plan)
	}
	var copied bytes.Buffer
	if err = sdk.CopyResource(ctx, session.Token, *plan.Members[1].Original, 256<<20, &copied); err != nil || copied.String() != "native" {
		t.Fatal(copied.String(), err)
	}
	if !readOnlyRPC("file-library.export-plan") {
		t.Fatal("read-only pairing cannot export owned library")
	}
	otherAccount, err := b.Identity.Store.CreatePrepared(ctx, "archive-other", "Other", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Identity.Store.Issue(ctx, otherAccount.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if w := request(t, handler, "GET", "/v1/file-library/folder-export?folder_id="+folder.ID, "", &other, ""); w.Code != 404 {
		t.Fatal("foreign folder exported", w.Code)
	}
	if err = b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.FileLibraryExportPlan(ctx, session.Token, protocol.LibraryExportQuery{}); err == nil {
		t.Fatal("revoked SDK exported")
	}
}
