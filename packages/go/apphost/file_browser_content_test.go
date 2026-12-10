package apphost

import (
	"context"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type contentTestAuthority struct {
	testAuthority
	revokeOnCopy, changeOnCopy, corrupt bool
	revision                            int64
}

func (a *contentTestAuthority) FileLibraryContent(_ context.Context, token, id string) (protocol.LibraryContent, error) {
	if token != "synthetic-token" || id != "owned" {
		return protocol.LibraryContent{}, fmt.Errorf("wrong resource scope")
	}
	original := protocol.Resource{ID: id, Name: "original.txt", MIMEType: "text/plain", ByteSize: 11}
	entry := protocol.LibraryEntry{Resource: original, Revision: a.revision}
	entry.Name = "renamed.txt"
	return protocol.LibraryContent{Entry: entry, Original: original}, nil
}
func (a *contentTestAuthority) CopyResource(_ context.Context, token string, expected protocol.Resource, maximum int64, out io.Writer) error {
	if token != "synthetic-token" || expected.ID != "owned" || expected.Name != "original.txt" || maximum != 256<<20 {
		return fmt.Errorf("wrong resource scope")
	}
	if _, err := io.WriteString(out, "native body"); err != nil {
		return err
	}
	if a.revokeOnCopy {
		a.revoked = true
	}
	if a.changeOnCopy {
		a.revision++
	}
	if a.corrupt {
		return fmt.Errorf("hash mismatch")
	}
	return nil
}
func TestLibraryContentRangeAndLateRevocationNeverSendUnverifiedBody(t *testing.T) {
	for _, variant := range []string{"valid", "revoked", "changed", "corrupt"} {
		t.Run(variant, func(t *testing.T) {
			a := &contentTestAuthority{revokeOnCopy: variant == "revoked", changeOnCopy: variant == "changed", corrupt: variant == "corrupt", revision: 1}
			h, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("GET", "http://127.0.0.1:9364/v1/core/file-library/entries/owned/content", nil)
			r.Header.Set("Range", "bytes=0-5")
			r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
			w := httptest.NewRecorder()
			h.Handler(http.NotFoundHandler()).ServeHTTP(w, r)
			if variant == "valid" {
				if w.Code != 206 || w.Body.String() != "native" || w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Content-Security-Policy") != "sandbox" {
					t.Fatal(w.Code, w.Body.String(), w.Header())
				}
			} else if w.Code < 400 || strings.Contains(w.Body.String(), "native") {
				t.Fatal("unverified body sent", w.Code, w.Body.String())
			}
		})
	}
}
