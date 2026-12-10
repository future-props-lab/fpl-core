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

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

func TestSourceOriginalSDKRejectsTamperedTruncatedChangedAndRedirectedBytes(t *testing.T) {
	for _, kind := range []string{"hash", "truncated", "length", "header-owner", "metadata-change", "trailing-json", "oversized-json", "redirect", "unknown-schema"} {
		for _, selected := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/selected=%t", kind, selected), func(t *testing.T) {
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
				if selected {
					_, err = sdk.CopySelectedSourceOriginal(context.Background(), "private-original-user-session", m.AssetID, m.SHA256, m.ByteSize, 1<<20, &dst)
				} else {
					err = sdk.CopySourceOriginal(context.Background(), "private-original-user-session", m, 1<<20, &dst)
				}
				if err == nil {
					t.Fatal("invalid transfer confirmed", kind)
				}
				if content.Load() > 1 || redirected.Load() != 0 {
					t.Fatal("read automatically repeated or redirected", content.Load(), redirected.Load())
				}
			})
		}
	}
}

func TestSelectedSourceOriginalChecksPublishedDigestBeforeStreamingAndReturnsMetadata(t *testing.T) {
	body := []byte("selected original\n")
	sum := sha256.Sum256(body)
	m := protocol.SourceOriginal{Schema: 1, AssetID: uuid.NewString(), ApplicationID: "dsh-thought-workshop", Filename: "original.txt", MIME: "text/plain", ByteSize: int64(len(body)), SHA256: hex.EncodeToString(sum[:]), ResourceKind: protocol.SourceOriginalKind, Mode: "historical"}
	var metadata, content atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/content") {
			metadata.Add(1)
			json.NewEncoder(w).Encode(m)
			return
		}
		content.Add(1)
		w.Header().Set("Content-Type", m.MIME)
		w.Header().Set("Content-Length", fmt.Sprint(m.ByteSize))
		w.Header().Set("X-FPL-Original-SHA256", m.SHA256)
		w.Header().Set("X-FPL-Original-Asset", m.AssetID)
		w.Header().Set("X-FPL-Original-Application", m.ApplicationID)
		w.Write(body)
	}))
	defer server.Close()
	sdk, e := New(server.URL, m.ApplicationID, strings.Repeat("s", 40))
	if e != nil {
		t.Fatal(e)
	}
	defer sdk.CloseIdleConnections()
	var dst bytes.Buffer
	if _, e = sdk.CopySelectedSourceOriginal(context.Background(), "original-user-session", m.AssetID, strings.Repeat("0", 64), m.ByteSize, 1<<20, &dst); e == nil || content.Load() != 0 {
		t.Fatal("wrong selection streamed", e)
	}
	metadata.Store(0)
	got, e := sdk.CopySelectedSourceOriginal(context.Background(), "original-user-session", m.AssetID, m.SHA256, m.ByteSize, 1<<20, &dst)
	if e != nil || got != m || !bytes.Equal(dst.Bytes(), body) || metadata.Load() != 2 || content.Load() != 1 {
		t.Fatal("exact selected transfer", got, e, metadata.Load(), content.Load())
	}
}
