package snapshothttp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/projectarchive"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func formRequest(t *testing.T, fields map[string]string, payloads ...string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for k, v := range fields {
		if err := form.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range payloads {
		p, err := form.CreateFormFile("file", "文稿.zip")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(p, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/snapshot-imports", &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	return r
}

func privateRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	return root
}

func requireEmpty(t *testing.T, root string) {
	t.Helper()
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatalf("staging: %d files, %v", len(files), err)
	}
}
func requireProblem(t *testing.T, err error, status int, code string) {
	t.Helper()
	var e *fault.Error
	if !errors.As(err, &e) || e.Status != status || e.Code != code {
		t.Fatalf("got %v, want %d %s", err, status, code)
	}
}

func TestPrivateStageAndAuthorizedRangeDownload(t *testing.T) {
	root := privateRoot(t)
	req := formRequest(t, map[string]string{"note": "demo"}, "0123456")
	f, err := Stage(httptest.NewRecorder(), req, root)
	if err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil || info.Mode().Perm() != 0600 || filepath.Dir(f.Name()) != root {
		t.Fatalf("not private: %v %v", info, err)
	}
	if data, err := io.ReadAll(f); err != nil || string(data) != "0123456" {
		t.Fatal(string(data), err)
	}
	req = httptest.NewRequest(http.MethodGet, "/snapshot", nil)
	req.Header.Set("Range", "bytes=2-4")
	w := httptest.NewRecorder()
	Serve(w, req, f, "剪辑.zip")
	projectarchive.Discard(f)
	requireEmpty(t, root)
	if _, err := f.Stat(); err == nil {
		t.Fatal("file still open")
	}
	kind, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	if err != nil || kind != "attachment" || params["filename"] != "剪辑.zip" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Type") != "application/zip" || w.Code != 206 || w.Body.String() != "234" {
		t.Fatal(w.Code, w.Header(), w.Body.String(), err)
	}
}

func TestStagingRejectsInvalidFormsWithoutLeavingFiles(t *testing.T) {
	root := privateRoot(t)
	for _, tc := range []struct {
		name string
		r    *http.Request
		code string
	}{
		{"non-multipart", httptest.NewRequest(http.MethodPost, "/", nil), "validation_error"},
		{"missing", formRequest(t, nil), "validation_error"},
		{"unnamed", formRequest(t, map[string]string{"file": "ignored"}), "validation_error"},
		{"empty", formRequest(t, nil, ""), "invalid_project_snapshot"},
		{"two", formRequest(t, nil, "one", "two"), "invalid_project_snapshot"},
		{"excess metadata", formRequest(t, map[string]string{"other": strings.Repeat("a", 1<<20+1)}, "one"), "snapshot_too_large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, err := Stage(httptest.NewRecorder(), tc.r, root)
			if file != nil {
				t.Fatal("invalid file delivered")
			}
			status := 422
			if tc.code == "snapshot_too_large" {
				status = 413
			}
			requireProblem(t, err, status, tc.code)
			requireEmpty(t, root)
		})
	}
}

type cancelReader struct {
	io.Reader
	cancel context.CancelFunc
}

func (r cancelReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	r.cancel()
	return n, err
}

func TestStagingCancellationAndUnsafeRoot(t *testing.T) {
	root := privateRoot(t)
	req := formRequest(t, nil, strings.Repeat("data", 4096))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req.Body = io.NopCloser(cancelReader{req.Body, cancel})
	if _, err := Stage(httptest.NewRecorder(), req.WithContext(ctx), root); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Stage(httptest.NewRecorder(), formRequest(t, nil, "data"), link); err == nil {
		t.Fatal("linked root accepted")
	}
	requireEmpty(t, root)
}

func TestCopyRespectsBothWorkshopEnvelopes(t *testing.T) {
	var data bytes.Buffer
	f := Form{MaxFile: 4, ExtraBytes: 2 << 20}
	n, err := f.Copy(httptest.NewRecorder(), formRequest(t, map[string]string{"file": "four"}), &data)
	if err != nil || n != 4 || data.String() != "four" {
		t.Fatal(n, err)
	}
	_, err = f.Copy(httptest.NewRecorder(), formRequest(t, nil, "extra"), io.Discard)
	requireProblem(t, err, 413, "snapshot_too_large")
	f.ExtraBytes = 128
	for _, chunked := range []bool{true, false} {
		req := formRequest(t, map[string]string{"padding": strings.Repeat("x", 512)}, "four")
		if chunked {
			req.ContentLength = -1
		}
		_, err = f.Copy(httptest.NewRecorder(), req, io.Discard)
		requireProblem(t, err, 413, "snapshot_too_large")
	}
}

type failedOutput struct{ err error }

func (w failedOutput) Write([]byte) (int, error) { return 0, w.err }

func TestPrivateWriteErrorsAreNotBadUploads(t *testing.T) {
	expected := errors.New("write error")
	_, err := (Form{MaxFile: 4, ExtraBytes: 1 << 20}).Copy(httptest.NewRecorder(), formRequest(t, nil, "four"), failedOutput{expected})
	if !errors.Is(err, expected) {
		t.Fatal(err)
	}
}
