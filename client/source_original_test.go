package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/google/uuid"
)

func TestSourceOriginalSDKRejectsTamperedTruncatedChangedAndRedirectedBytes(t *testing.T) {
	for _, kind := range []string{"hash", "truncated", "length", "header-owner", "metadata-change", "trailing-json", "oversized-json", "redirect", "unknown-schema"} {
		t.Run(kind, func(t *testing.T) {
			body := []byte("完整迁入原件：9007199254740993\n")
			hash := sha256.Sum256(body)
			m := protocol.SourceOriginal{Schema: 1, AssetID: uuid.NewString(), ApplicationID: "dsh-visual-workshop", Filename: "原件.txt", MIME: "text/plain", ByteSize: int64(len(body)), SHA256: hex.EncodeToString(hash[:]), ResourceKind: protocol.SourceOriginalKind, Mode: "historical"}
			var meta, content, redirected atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("s", 40) || r.Header.Get("X-FPL-User-Session") != "private-original-user-session" {
					t.Error("missing distinct service and original user credentials")
				}
				if r.URL.Path == "/redirect" {
					redirected.Add(1)
					t.Error("SDK followed redirect")
					return
				}
				if !strings.HasSuffix(r.URL.Path, "/content") {
					n := meta.Add(1)
					out := m
					if kind == "metadata-change" && n > 1 {
						out.Filename = "其他.txt"
					}
					if kind == "unknown-schema" {
						out.Schema = 2
					}
					json.NewEncoder(w).Encode(out)
					if kind == "oversized-json" {
						fmt.Fprint(w, strings.Repeat(" ", 64<<10))
					}
					if kind == "trailing-json" {
						fmt.Fprint(w, `{}`)
					}
					return
				}
				content.Add(1)
				if kind == "redirect" {
					http.Redirect(w, r, "/redirect", 307)
					return
				}
				w.Header().Set("Content-Type", m.MIME)
				w.Header().Set("Content-Length", fmt.Sprint(m.ByteSize))
				w.Header().Set("X-FPL-Original-SHA256", m.SHA256)
				w.Header().Set("X-FPL-Original-Asset", m.AssetID)
				w.Header().Set("X-FPL-Original-Application", m.ApplicationID)
				switch kind {
				case "hash":
					body = bytes.Repeat([]byte{'x'}, len(body))
				case "truncated":
					body = body[:len(body)-1]
				case "length":
					w.Header().Set("Content-Length", fmt.Sprint(m.ByteSize+1))
				case "header-owner":
					w.Header().Set("X-FPL-Original-Application", "dsh-other-application")
				}
				w.Write(body)
			}))
			defer server.Close()
			sdk, err := New(server.URL, m.ApplicationID, strings.Repeat("s", 40))
			if err != nil {
				t.Fatal(err)
			}
			defer sdk.CloseIdleConnections()
			var dst bytes.Buffer
			if err = sdk.CopySourceOriginal(context.Background(), "private-original-user-session", m, 1<<20, &dst); err == nil {
				t.Fatal("invalid transfer confirmed", kind)
			}
			if content.Load() > 1 || redirected.Load() != 0 {
				t.Fatal("read automatically repeated or redirected", content.Load(), redirected.Load())
			}
		})
	}
}
