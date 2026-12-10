package assetapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type projectPort struct {
	calls          int
	owner, project string
	bytes          int64
	references     bool
	after          func()
	fresh          bool
}

func (p *projectPort) ProjectFiles(ctx context.Context, owner, project string, q assets.LibraryQuery, refs bool, fresh func(context.Context) error) ([]assets.File, error) {
	p.calls++
	p.owner = owner
	p.project = project
	p.references = refs
	if p.after != nil {
		p.after()
	}
	return []assets.File{{ID: "project-file"}}, nil
}
func (p *projectPort) ProjectFolders(ctx context.Context, owner, project string, fresh func(context.Context) error) ([]assets.Folder, error) {
	p.calls++
	p.owner = owner
	p.project = project
	if p.after != nil {
		p.after()
	}
	return []assets.Folder{}, nil
}
func (p *projectPort) UploadProject(ctx context.Context, owner, project string, in ProjectUpload, fresh func(context.Context) error) (assets.File, error) {
	p.calls++
	p.owner = owner
	p.project = project
	p.bytes = in.ByteSize
	if err := fresh(ctx); err != nil {
		return assets.File{}, err
	}
	p.fresh = true
	n, e := io.Copy(io.Discard, io.NewSectionReader(in.Source, 0, in.ByteSize))
	if e != nil || n != in.ByteSize {
		return assets.File{}, fault.New(422, "bad_source", "bad source")
	}
	if p.after != nil {
		p.after()
	}
	return assets.File{ID: "published"}, nil
}
func projectLibraryHandler(t *testing.T, port ProjectLibrary) (http.Handler, *thumbnailAuthority) {
	t.Helper()
	a := &thumbnailAuthority{}
	host, e := apphost.New(apphost.Config{Origin: "http://127.0.0.1:9362", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: bytes.Repeat([]byte("s"), 32)})
	if e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	(Library{Projects: port}).Install(mux)
	return host.Handler(mux), a
}
func projectLibraryCall(h http.Handler, method, path, ct string, data []byte, csrf bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:9362"+path, bytes.NewReader(data))
	r.Header.Set("Origin", "http://127.0.0.1:9362")
	r.Header.Set("Content-Type", ct)
	r.AddCookie(&http.Cookie{Name: "dsh_presentation_workshop_session", Value: "synthetic-thumbnail-session"})
	if csrf {
		m := hmac.New(sha256.New, bytes.Repeat([]byte("s"), 32))
		m.Write([]byte("browser-session"))
		r.Header.Set("X-CSRF-Token", hex.EncodeToString(m.Sum(nil)))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestProjectLibraryUsesSingleRouteExplicitPortAndFreshReply(t *testing.T) {
	p := &projectPort{}
	h, a := projectLibraryHandler(t, p)
	for _, path := range []string{"/v1/files?project_id=project", "/v1/file-folders?project_id=project"} {
		w := projectLibraryCall(h, "GET", path, "", nil, false)
		if w.Code != 200 || p.owner != "owner" || p.project != "project" {
			t.Fatal(path, w.Code, w.Body.String())
		}
	}
	if !p.references {
		t.Fatal("Source defaults include references")
	}
	w := projectLibraryCall(h, "GET", "/v1/files?project_id=project&include_references=false", "", nil, false)
	if w.Code != 200 || p.references {
		t.Fatal(w.Code)
	}
	p.after = func() { a.revoked = true }
	w = projectLibraryCall(h, "GET", "/v1/files?project_id=project", "", nil, false)
	if w.Code != 401 || strings.Contains(w.Body.String(), "project-file") {
		t.Fatal("late reply", w.Code, w.Body.String())
	}
	h, _ = projectLibraryHandler(t, nil)
	for _, path := range []string{"/v1/files?project_id=p", "/v1/file-folders?project_id=p"} {
		w = projectLibraryCall(h, "GET", path, "", nil, false)
		if w.Code != 503 {
			t.Fatal("missing provider", w.Code)
		}
	}
}
func TestProjectLibraryBorrowedMultipartStreamsAndCSRF(t *testing.T) {
	p := &projectPort{}
	h, _ := projectLibraryHandler(t, p)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	writer.WriteField("project_id", "project")
	part, e := writer.CreateFormFile("upload", "video.mp4")
	if e != nil {
		t.Fatal(e)
	}
	part.Write(bytes.Repeat([]byte("bounded multipart"), 1<<17))
	writer.Close()
	w := projectLibraryCall(h, "POST", "/v1/files", writer.FormDataContentType(), body.Bytes(), false)
	if w.Code != 403 || p.calls != 0 {
		t.Fatal("CSRF", w.Code)
	}
	w = projectLibraryCall(h, "POST", "/v1/files", writer.FormDataContentType(), body.Bytes(), true)
	if w.Code != 200 || p.bytes <= 1<<20 || p.project != "project" || !p.fresh || w.Header().Get("X-FPL-Operation-ID") == "" {
		t.Fatal("port", w.Code, w.Body.String(), p)
	}
}

func (p *projectPort) ProjectUploadReceipt(ctx context.Context, owner, project, id string, fresh func(context.Context) error) (ProjectUploadStatus, error) {
	p.calls++
	p.owner = owner
	p.project = project
	if p.after != nil {
		p.after()
	}
	return ProjectUploadStatus{RequestID: id, State: "pending"}, nil
}
