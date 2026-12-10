package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

const libraryImportHTTPID = "00112233-4455-4677-8899-aabbccddeeff"

func importForm(t *testing.T, id, kind string) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	if kind == "directory" {
		for _, p := range []string{"中文目录/说明.txt", "中文目录/子/原件.bin"} {
			m.WriteField("paths", p)
			w, err := m.CreateFormFile("files", p)
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte("actual:" + p))
		}
	} else {
		var content bytes.Buffer
		z := zip.NewWriter(&content)
		z.Create("空目录/")
		w, _ := z.Create("归档/实际.txt")
		w.Write([]byte("actual zip bytes"))
		z.Close()
		w, _ = m.CreateFormFile("archive", "文件.zip")
		w.Write(content.Bytes())
	}
	// Browser fields can arrive after files; no authorization/identity is inferred from order.
	m.WriteField("request_id", id)
	m.Close()
	return body.Bytes(), m.FormDataContentType()
}
func TestDirectoryAndArchiveImportsUseRealOwnedHTTPAndAudienceSDK(t *testing.T) {
	b, handler, owner := businessFixture(t)
	ctx := context.Background()
	raw, contentType := importForm(t, libraryImportHTTPID, "directory")
	call := func(csrf bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", b.Identity.Origin+"/v1/file-library/directory-imports", bytes.NewReader(raw))
		r.Header.Set("Content-Type", contentType)
		r.AddCookie(&http.Cookie{Name: "core_session", Value: owner.Token})
		r.Header.Set("Origin", b.Identity.Origin)
		if csrf {
			r.Header.Set("X-Core-CSRF", owner.CSRF)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call(false); w.Code != 403 {
		t.Fatal("missing CSRF", w.Code)
	}
	for i := 0; i < 2; i++ {
		w := call(true)
		var out protocol.LibraryImportResult
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Files != 2 || out.Folders != 2 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	status := request(t, handler, "GET", "/v1/file-library/imports/"+libraryImportHTTPID, "", &owner, "")
	if status.Code != 200 || !strings.Contains(status.Body.String(), `"completed"`) {
		t.Fatal(status.Code, status.Body.String())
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
	defer sdk.CloseIdleConnections()
	raw, contentType = importForm(t, "10112233-4455-4677-8899-aabbccddeeff", "archive")
	out, err := sdk.ImportFileLibrary(ctx, session.Token, "archive", contentType, bytes.NewReader(raw))
	if err != nil || out.Files != 1 || out.Folders != 2 {
		t.Fatal(out, err)
	}
	state, err := sdk.FileLibraryImportStatus(ctx, session.Token, out.RequestID)
	if err != nil || state.Result == nil || state.Result.Files != 1 {
		t.Fatal(state, err)
	}
	plan, err := sdk.FileLibraryExportPlan(ctx, session.Token, protocol.LibraryExportQuery{})
	if err != nil {
		t.Fatal(err)
	}
	files := 0
	for _, member := range plan.Members {
		if member.Original == nil {
			continue
		}
		files++
		var data bytes.Buffer
		if err = sdk.CopyResource(ctx, session.Token, *member.Original, 256<<20, &data); err != nil {
			t.Fatal(err)
		}
		if member.Path == "归档/实际.txt" && data.String() != "actual zip bytes" {
			t.Fatal("wrong archive bytes")
		}
	}
	if files != 3 {
		t.Fatal("duplicate imports", files)
	}
	otherAccount, err := b.Identity.Store.CreatePrepared(ctx, "import-other", "Other", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Identity.Store.Issue(ctx, otherAccount.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if w := request(t, handler, "GET", "/v1/file-library/imports/"+out.RequestID, "", &other, ""); w.Code != 404 {
		t.Fatal("cross-account receipt", w.Code)
	}
	if err = b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.FileLibraryImportStatus(ctx, session.Token, out.RequestID); err == nil {
		t.Fatal("revoked audience read")
	}
	if _, err = sdk.ImportFileLibrary(ctx, session.Token, "archive", contentType, bytes.NewReader(raw)); err == nil {
		t.Fatal("revoked audience write")
	}
}

type revokeImportReader struct {
	in     io.Reader
	revoke func()
	once   bool
}

func (r *revokeImportReader) Read(p []byte) (int, error) {
	n, err := r.in.Read(p)
	if n > 0 && !r.once {
		r.once = true
		r.revoke()
	}
	return n, err
}
func TestImportRechecksGrantAfterMultipartStagingBeforeRecordingFacts(t *testing.T) {
	b, handler, owner := businessFixture(t)
	ctx := context.Background()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: "http://127.0.0.1:33333", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	b.Identity.Store.Grant(ctx, owner.Account.ID, app.ID)
	session, err := b.Identity.Store.Issue(ctx, owner.Account.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	raw, ct := importForm(t, libraryImportHTTPID, "directory")
	body := &revokeImportReader{in: bytes.NewReader(raw), revoke: func() {
		if err := b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
			t.Fatal(err)
		}
	}}
	r := httptest.NewRequest("POST", b.Identity.Origin+"/v1/applications/"+app.ID+"/file-library/directory-imports", body)
	r.Header.Set("Content-Type", ct)
	r.Header.Set("Authorization", "Bearer "+app.Token)
	r.Header.Set("X-FPL-User-Session", session.Token)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 401 && w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
	state := request(t, handler, "GET", "/v1/file-library/imports/"+libraryImportHTTPID, "", &owner, "")
	if state.Code != 404 {
		t.Fatal("unauthorized import retained request", state.Code)
	}
	resources := request(t, handler, "GET", "/v1/file-library", "", &owner, "")
	if resources.Code != 200 || strings.Contains(resources.Body.String(), "说明.txt") {
		t.Fatal("unauthorized files", resources.Code, resources.Body.String())
	}
}
