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
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
)

func nativeSkillForm(t *testing.T, revision string) ([]byte, string) {
	t.Helper()
	var zipped bytes.Buffer
	z := zip.NewWriter(&zipped)
	for name, body := range map[string]string{"SKILL.md": "---\nname: Native upload\ndescription: HTTP file proof\n---\n# Read proof\n", "docs/说明.txt": "真实上传正文"} {
		file, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(file, body)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "skill.zip")
	if err != nil {
		t.Fatal(err)
	}
	file.Write(zipped.Bytes())
	if revision != "" {
		form.WriteField("expected_revision", revision)
	} else {
		form.WriteField("enabled", "true")
		form.WriteField("tags", "owned")
	}
	form.Close()
	return body.Bytes(), form.FormDataContentType()
}
func TestNativeSkillUploadRequiresOriginalBrowserCSRFAndPreservesOwnedVersionCAS(t *testing.T) {
	b, handler, admin := businessFixture(t)
	ctx := context.Background()
	account, err := b.Identity.Store.CreatePrepared(ctx, "native-skill-user", "User", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	user, err := b.Identity.Store.Issue(ctx, account.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	call := func(id, revision string, who *identity.Credentials, csrf bool) *httptest.ResponseRecorder {
		raw, media := nativeSkillForm(t, revision)
		path := "/v1/integrations/skills"
		if id != "" {
			path += "/" + id + "/versions"
		}
		r := httptest.NewRequest("POST", b.Identity.Origin+path, bytes.NewReader(raw))
		r.Header.Set("Content-Type", media)
		r.Header.Set("Origin", b.Identity.Origin)
		if who != nil {
			r.AddCookie(&http.Cookie{Name: "core_session", Value: who.Token})
			if csrf {
				r.Header.Set("X-Core-CSRF", who.CSRF)
			}
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("", "", nil, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call("", "", &user, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	w := call("", "", &user, true)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var row struct{ ID string }
	if json.Unmarshal(w.Body.Bytes(), &row) != nil || row.ID == "" {
		t.Fatal(w.Body.String())
	}
	path := "/v1/integrations/skills/" + row.ID
	if w := request(t, handler, "GET", path, "", &admin, ""); w.Code != 404 {
		t.Fatal("foreign account read", w.Code)
	}
	if w := call(row.ID, "0", &admin, true); w.Code != 404 {
		t.Fatal("foreign account version write", w.Code)
	}
	if w := call(row.ID, "0", &user, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call(row.ID, "0", &user, true); w.Code != 409 {
		t.Fatal("stale version replayed", w.Code)
	}
	w = request(t, handler, "GET", path+"/versions", "", &user, "")
	var versions []map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &versions) != nil || len(versions) != 2 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request(t, handler, "GET", path+"/versions/v2/files/content?path=docs%2F%E8%AF%B4%E6%98%8E.txt", "", &user, "")
	if w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte("真实上传正文")) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request(t, handler, "DELETE", path+"?expected_revision=0", "", &user, b.Identity.Origin); w.Code != 409 {
		t.Fatal("stale deletion accepted", w.Code)
	}
	if w := request(t, handler, "DELETE", path+"?expected_revision=1", "", &admin, b.Identity.Origin); w.Code != 404 {
		t.Fatal("foreign deletion accepted", w.Code)
	}
	for range 2 {
		if w := request(t, handler, "DELETE", path+"?expected_revision=1", "", &user, b.Identity.Origin); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if w := request(t, handler, "GET", path+"/versions", "", &user, ""); w.Code != 404 {
		t.Fatal("deleted versions visible", w.Code)
	}
}
