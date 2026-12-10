package apphost

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type uploadTestAuthority struct {
	testAuthority
	calls int
	data  []byte
	name  string
}

func (a *uploadTestAuthority) BeginUpload(_ context.Context, token, name, mime string, size int64) (protocol.UploadProgress, error) {
	if token != "synthetic-token" || mime != "text/plain" || size != 3 {
		panic("wrong upload scope")
	}
	a.calls++
	a.name = name
	return protocol.UploadProgress{ID: "owned"}, nil
}
func (a *uploadTestAuthority) AppendUpload(_ context.Context, token, id string, offset int64, data []byte) (protocol.UploadProgress, error) {
	if token != "synthetic-token" || id != "owned" || offset != int64(len(a.data)) {
		panic("wrong upload scope")
	}
	a.calls++
	a.data = append(a.data, data...)
	return protocol.UploadProgress{ID: id, Offset: int64(len(a.data))}, nil
}
func (a *uploadTestAuthority) UploadStatus(_ context.Context, token, id string) (protocol.UploadProgress, error) {
	if token != "synthetic-token" || id != "owned" {
		panic("wrong upload scope")
	}
	a.calls++
	return protocol.UploadProgress{ID: id, Offset: int64(len(a.data))}, nil
}
func (a *uploadTestAuthority) FinishUpload(_ context.Context, token, id string) (protocol.Resource, error) {
	if token != "synthetic-token" || id != "owned" {
		panic("wrong upload scope")
	}
	a.calls++
	return protocol.Resource{ID: "original", Name: a.name, ByteSize: int64(len(a.data))}, nil
}
func (a *uploadTestAuthority) AbortUpload(_ context.Context, token, id string) (bool, error) {
	if token != "synthetic-token" || id != "owned" {
		panic("wrong upload scope")
	}
	a.calls++
	return true, nil
}
func TestFileUploadGatewayIsFiniteStrictAndAudienceScoped(t *testing.T) {
	a := &uploadTestAuthority{}
	h, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.Introspect(context.Background(), "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	handler := h.Handler(http.NotFoundHandler())
	call := func(method, params string, csrf bool) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]any{"method": method, "params": json.RawMessage(params)})
		r := httptest.NewRequest("POST", h.cfg.Origin+"/v1/core/rpc", strings.NewReader(string(raw)))
		r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
		if csrf {
			r.Header.Set("Origin", h.cfg.Origin)
			r.Header.Set("X-CSRF-Token", h.csrf(session.ID))
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	begin := `{"name":"proof.txt","mime_type":"text/plain","byte_size":3}`
	if w := call("resource.upload.begin", begin, false); w.Code != 403 || a.calls != 0 {
		t.Fatal(w.Code)
	}
	if w := call("model.connection", `{}`, true); w.Code != 403 || a.calls != 0 {
		t.Fatal(w.Code)
	}
	for _, params := range []string{`{"name":"proof.txt","mime_type":"text/plain","byte_size":3,"application_id":"foreign"}`, `{"name":"proof.txt","mime_type":"text/plain","byte_size":3.5}`} {
		if w := call("resource.upload.begin", params, true); w.Code != 422 || a.calls != 0 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if w := call("resource.upload.begin", begin, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("resource.upload.append", `{"id":"owned","offset":0,"data_base64":"invalid~"}`, true); w.Code != 422 || a.calls != 1 {
		t.Fatal(w.Code)
	}
	if w := call("resource.upload.append", `{"id":"owned","offset":0,"data_base64":"YWJj"}`, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("resource.upload.status", `{"id":"owned"}`, true); w.Code != 200 || !strings.Contains(w.Body.String(), `"offset":3`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("resource.upload.finish", `{"id":"owned"}`, true); w.Code != 200 || !strings.Contains(w.Body.String(), "proof.txt") || string(a.data) != "abc" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("resource.upload.abort", `{"id":"owned"}`, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}
