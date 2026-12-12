package projectcertification

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	client "github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type testAuthority struct{ role, kind, audience string }

func (*testAuthority) ApplicationID() string { return "dsh-visual-workshop" }
func (*testAuthority) Exchange(context.Context, string) (client.Credentials, error) {
	return client.Credentials{}, nil
}
func (*testAuthority) Revoke(context.Context, string) error { return nil }
func (a *testAuthority) Introspect(context.Context, string) (client.Session, error) {
	return client.Session{ID: "synthetic-session-digest", Kind: a.kind, Audience: a.audience, Expires: time.Now().Add(time.Hour).Unix(), Account: protocol.Account{ID: "owner", Role: a.role, Active: true}}, nil
}

func TestHandlerUsesBrowserAuthorityAndStrictProviderContract(t *testing.T) {
	a := &testAuthority{role: "admin", kind: "browser", audience: "dsh-visual-workshop"}
	calls := 0
	var received Command
	var applyErr error
	mux := http.NewServeMux()
	Handler{Kind: "visual", Apply: func(ctx context.Context, c Command) (Result, error) {
		calls++
		received = c
		return Result{ID: c.ProjectID, IsOfficial: c.IsOfficial, Revision: c.ExpectedRevision + 1}, applyErr
	}}.Install(mux)
	secret := strings.Repeat("s", 32)
	host, err := apphost.New(apphost.Config{Origin: "http://127.0.0.1:9360", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(secret)})
	if err != nil {
		t.Fatal(err)
	}
	handler := host.Handler(mux)
	call := func(path, body string, logged, csrf bool, operation string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("PATCH", "http://127.0.0.1:9360"+path, strings.NewReader(body))
		r.Header.Set("Origin", "http://127.0.0.1:9360")
		r.Header.Set("Content-Type", "application/json")
		if logged {
			r.AddCookie(&http.Cookie{Name: "dsh_visual_workshop_session", Value: "synthetic-token"})
		}
		if csrf {
			m := hmac.New(sha256.New, []byte(secret))
			m.Write([]byte("synthetic-session-digest"))
			r.Header.Set("X-CSRF-Token", hex.EncodeToString(m.Sum(nil)))
		}
		if operation != "" {
			r.Header.Set("X-FPL-Operation-ID", operation)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	const path = "/v1/account/project-certification/visual/project"
	const valid = `{"is_official":false,"expected_revision":0}`
	if w := call(path, valid, false, false, ""); w.Code != 401 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call(path, valid, true, false, ""); w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
	a.role = "user"
	if w := call(path, valid, true, true, ""); w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
	a.role = "admin"
	for _, kind := range []string{"plugin", "unclassified", ""} {
		a.kind = kind
		if w := call(path, valid, true, true, ""); w.Code == 200 {
			t.Fatal("non-browser authorized", kind)
		}
	}
	a.kind = "browser"
	a.audience = "dsh-other-workshop"
	if w := call(path, valid, true, true, ""); w.Code == 200 {
		t.Fatal("foreign audience authorized")
	}
	a.audience = a.ApplicationID()
	if w := call("/v1/account/project-certification/galgame/project", valid, true, true, ""); w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, body := range []string{`{}`, `null`, `{"is_official":null,"expected_revision":0}`, `{"is_official":false}`, `{"is_official":"false","expected_revision":0}`, `{"is_official":true,"expected_revision":-1}`, `{"is_official":true,"expected_revision":1.2}`, `{"is_official":true,"expected_revision":9223372036854775807}`, `{"is_official":true,"expected_revision":0,"owner":"other"}`, valid + `{}`, strings.Repeat(" ", 33<<10) + valid} {
		if w := call(path, body, true, true, ""); w.Code != 422 && w.Code != 413 {
			t.Fatal("invalid body", w.Code, w.Body.String())
		}
	}
	if w := call(path, valid, true, true, "bad.operation"); w.Code != 422 {
		t.Fatal(w.Code)
	}
	if calls != 0 {
		t.Fatal("invalid requests reached apply", calls)
	}
	w := call(path, valid, true, true, "stable-operation")
	if w.Code != 200 || received.IsOfficial || received.ExpectedRevision != 0 || received.ActorID != "owner" || received.RequestID != "stable-operation" || w.Header().Get("X-FPL-Operation-ID") != "stable-operation" {
		t.Fatal(w.Code, w.Body.String(), received)
	}
	if err := received.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	a.kind = "plugin"
	if err := received.Refresh(context.Background()); err == nil {
		t.Fatal("write callback lost original provenance")
	}
	a.kind = "browser"
	applyErr = &sqlite.CommitError{Cause: errors.New("synthetic acknowledgement loss")}
	w = call(path, valid, true, true, "stable-operation")
	if w.Code != 503 || !strings.Contains(w.Body.String(), "project_certification_commit_unknown") || w.Header().Get("X-FPL-Operation-ID") != "stable-operation" {
		t.Fatal(w.Code, w.Body.String())
	}
	applyErr = nil
	if w = call(path, valid, true, true, ""); w.Code != 200 || w.Header().Get("X-FPL-Operation-ID") == "" {
		t.Fatal(w.Code, w.Body.String())
	}
}
