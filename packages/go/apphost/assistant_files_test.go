package apphost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type assistantFileTestAuthority struct {
	testAuthority
	mode   string
	closed bool
}
type trackedAssistantBody struct {
	io.Reader
	close func()
}

func (b trackedAssistantBody) Close() error { b.close(); return nil }
func (a *assistantFileTestAuthority) AssistantFileContent(_ context.Context, token, id, kind, name string) (*http.Response, error) {
	if token != "synthetic-token" || id != "conversation" || kind != "imports" || name != "file.bin" {
		panic("wrong file scope")
	}
	digest := sha256.Sum256([]byte("private-binary-content"))
	data := []byte("private-binary-content")
	if a.mode == "bad-hash" {
		data = []byte("changed-binary-content")
	}
	header := make(http.Header)
	header.Set("X-FPL-File-SHA256", hex.EncodeToString(digest[:]))
	return &http.Response{StatusCode: 200, ContentLength: int64(len(data)), Header: header, Body: trackedAssistantBody{bytes.NewReader(data), func() { a.closed = true }}}, nil
}
func (a *assistantFileTestAuthority) ImportAssistantFile(context.Context, string, string, string, io.Reader) (protocol.AssistantWorkFile, error) {
	panic("unexpected upload")
}
func (a *assistantFileTestAuthority) Assistant(_ context.Context, token, method string, q protocol.AssistantRequest) (json.RawMessage, error) {
	if token != "synthetic-token" || method != "assistant.file-stat" || q.ConversationID != "conversation" || q.FileKind != "imports" || q.FileName != "file.bin" {
		panic("file stat escaped scope")
	}
	digest := sha256.Sum256([]byte("private-binary-content"))
	info := protocol.AssistantWorkFile{Kind: "imports", Name: "file.bin", Bytes: int64(len("private-binary-content")), SHA256: hex.EncodeToString(digest[:])}
	if a.mode == "changed" {
		info.Bytes++
	}
	if a.mode == "revoked" {
		a.revoked = true
	}
	return json.Marshal(info)
}
func TestAssistantHostDoesNotPublishChangedOrRevokedFile(t *testing.T) {
	for _, mode := range []string{"valid", "bad-hash", "changed", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			a := &assistantFileTestAuthority{mode: mode}
			h, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("GET", h.cfg.Origin+"/v1/amadeus/conversations/conversation/files/imports/file.bin", nil)
			r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
			w := httptest.NewRecorder()
			h.Handler(http.NotFoundHandler()).ServeHTTP(w, r)
			expected := 200
			if mode == "bad-hash" || mode == "changed" {
				expected = 409
			}
			if mode == "revoked" {
				expected = 401
			}
			if w.Code != expected || !a.closed {
				t.Fatal(w.Code, w.Body.String(), a.closed)
			}
			if mode == "valid" {
				if w.Body.String() != "private-binary-content" {
					t.Fatal("download changed")
				}
			} else if strings.Contains(w.Body.String(), "binary-content") {
				t.Fatal("rejected bytes published")
			}
		})
	}
}
