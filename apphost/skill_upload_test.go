package apphost

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type skillUploadTestAuthority struct {
	testAuthority
	calls      int
	id         string
	lateRevoke bool
}

func (a *skillUploadTestAuthority) UploadSkill(_ context.Context, token, id, media string, input io.Reader) (json.RawMessage, error) {
	if token != "synthetic-token" || media != "multipart/form-data; boundary=synthetic-boundary" {
		panic("wrong audience or framing")
	}
	raw, err := io.ReadAll(input)
	if err != nil {
		return nil, err
	}
	if string(raw) != "synthetic multipart stream" {
		panic("raw input changed")
	}
	a.calls++
	a.id = id
	if a.lateRevoke {
		a.revoked = true
	}
	return json.RawMessage(`{"id":"owned-skill"}`), nil
}
func TestSkillUploadGatewayRequiresCSRFAndRefreshesAfterRawTransfer(t *testing.T) {
	a := &skillUploadTestAuthority{}
	h, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.Introspect(context.Background(), "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	call := func(path string, csrf bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", h.cfg.Origin+path, strings.NewReader("synthetic multipart stream"))
		r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
		r.Header.Set("Content-Type", "multipart/form-data; boundary=synthetic-boundary")
		if csrf {
			r.Header.Set("Origin", h.cfg.Origin)
			r.Header.Set("X-CSRF-Token", h.csrf(session.ID))
		}
		w := httptest.NewRecorder()
		h.Handler(http.NotFoundHandler()).ServeHTTP(w, r)
		return w
	}
	if w := call("/v1/core/integrations/skills", false); w.Code != 403 || a.calls != 0 {
		t.Fatal("missing CSRF reached Core", w.Code)
	}
	for _, prefix := range []string{"/v1/core/integrations/skills", "/v1/integrations/skills"} {
		if w := call(prefix, true); w.Code != 201 || a.id != "" {
			t.Fatal(w.Code, w.Body.String())
		}
		if w := call(prefix+"/owned/versions", true); w.Code != 200 || a.id != "owned" {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	a.lateRevoke = true
	if w := call("/v1/core/integrations/skills", true); w.Code == 201 || strings.Contains(w.Body.String(), "owned-skill") {
		t.Fatal("late revoked upload acknowledged", w.Code)
	}
}
