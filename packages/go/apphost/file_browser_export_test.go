package apphost

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type exportTestAuthority struct {
	testAuthority
	variant  string
	revision int
}

func (a *exportTestAuthority) FileLibraryExportPlan(_ context.Context, token string, q protocol.LibraryExportQuery) (protocol.LibraryExportPlan, error) {
	if token != "synthetic-token" || q.FolderID != "folder" {
		return protocol.LibraryExportPlan{}, fmt.Errorf("wrong owner/root")
	}
	sum := sha256.Sum256([]byte("native body"))
	return protocol.LibraryExportPlan{Fingerprint: fmt.Sprint(a.revision), Members: []protocol.LibraryExportMember{{ID: "owned", Path: "renamed.txt", Original: &protocol.Resource{ID: "owned", Name: "original.txt", ByteSize: 11, SHA256: hex.EncodeToString(sum[:])}}}}, nil
}
func (a *exportTestAuthority) CopyResource(_ context.Context, token string, source protocol.Resource, maximum int64, out io.Writer) error {
	if token != "synthetic-token" || source.Name != "original.txt" || maximum != 256<<20 {
		return fmt.Errorf("wrong receipt scope")
	}
	body := "native body"
	if a.variant == "corrupt" {
		body = "wrong bytes"
	}
	_, err := io.WriteString(out, body)
	if a.variant == "revoked" {
		a.revoked = true
	}
	if a.variant == "changed" {
		a.revision++
	}
	return err
}
func TestLibraryExportWithLateRevocationOrMutationNeverSendsPartialZIP(t *testing.T) {
	for _, variant := range []string{"valid", "revoked", "changed", "corrupt"} {
		t.Run(variant, func(t *testing.T) {
			a := &exportTestAuthority{variant: variant}
			h, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("GET", "http://127.0.0.1:9364/v1/core/file-library/folder-export?folder_id=folder", nil)
			r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
			w := httptest.NewRecorder()
			h.Handler(http.NotFoundHandler()).ServeHTTP(w, r)
			if variant != "valid" {
				if w.Code < 400 || bytes.HasPrefix(w.Body.Bytes(), []byte("PK")) {
					t.Fatal("unverified ZIP sent", w.Code)
				}
				return
			}
			if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" || w.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatal(w.Code, w.Header(), w.Body.String())
			}
			archive, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
			if err != nil || len(archive.File) != 1 || archive.File[0].Name != "renamed.txt" {
				t.Fatal(archive, err)
			}
			source, _ := archive.File[0].Open()
			defer source.Close()
			body, _ := io.ReadAll(source)
			if string(body) != "native body" {
				t.Fatal("wrong body")
			}
		})
	}
}
