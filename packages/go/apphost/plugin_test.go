package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
)

type pluginTestAuthority struct {
	testAuthority
	delegated   bool
	sequence    int
	revocations map[string]bool
}

func (a *pluginTestAuthority) DelegatePlugin(ctx context.Context, session string) (client.Credentials, error) {
	if session != "synthetic-token" {
		panic("wrong approval session")
	}
	a.delegated = true
	a.sequence++
	return client.Credentials{Token: fmt.Sprintf("independent-plugin-core-session-%d", a.sequence), Account: mustPluginSession(a, ctx).Account}, nil
}
func mustPluginSession(a *pluginTestAuthority, ctx context.Context) client.Session {
	s, _ := a.testAuthority.Introspect(ctx, "synthetic-token")
	return s
}
func (a *pluginTestAuthority) Introspect(ctx context.Context, token string) (client.Session, error) {
	if strings.HasPrefix(token, "independent-plugin-core-session-") {
		if !a.delegated || a.revocations[token] {
			return client.Session{}, &client.Error{Status: 401}
		}
		s, err := a.testAuthority.Introspect(ctx, "synthetic-token")
		s.ID = "plugin-session"
		s.Expires = time.Now().Add(30 * 24 * time.Hour).Unix()
		return s, err
	}
	return a.testAuthority.Introspect(ctx, token)
}
func (a *pluginTestAuthority) Revoke(ctx context.Context, token string) error {
	if strings.HasPrefix(token, "independent-plugin-core-session-") {
		if a.revocations == nil {
			a.revocations = map[string]bool{}
		}
		a.revocations[token] = true
		return nil
	}
	return a.testAuthority.Revoke(ctx, token)
}

func TestPluginApprovalScopesRotationAndFreshRevocation(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	a := &pluginTestAuthority{}
	access, err := NewPluginAccess(root, a.ApplicationID(), "http://127.0.0.1:9363")
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{Origin: access.origin, CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32)), Plugin: access})
	if err != nil {
		t.Fatal(err)
	}
	var captured Principal
	business := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { captured, _ = Current(r.Context()); w.WriteHeader(200) })
	handler := h.Handler(business)
	sum := sha256.Sum256([]byte("synthetic-token"))
	csrf := h.csrf(hex.EncodeToString(sum[:]))
	call := func(method, path, body, token string, browser, validCSRF bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, access.origin+path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if browser {
			r.Header.Set("Origin", access.origin)
			r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
		}
		if validCSRF {
			r.Header.Set("X-CSRF-Token", csrf)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("POST", "/v1/app/plugin", `{}`, "", true, false); w.Code != 403 || a.delegated {
		t.Fatal("pairing without browser CSRF", w.Code)
	}
	w := call("POST", "/v1/app/plugin", `{"read_only":true}`, "", true, true)
	if w.Code != 200 || strings.Contains(w.Body.String(), "independent-plugin") {
		t.Fatal("pairing or private session leaked", w.Code)
	}
	readToken := func() string {
		raw, err := os.ReadFile(filepath.Join(root, "plugin.json"))
		if err != nil {
			t.Fatal(err)
		}
		var config map[string]string
		if json.Unmarshal(raw, &config) != nil || config["endpoint"] != access.origin {
			t.Fatal("plugin file invalid")
		}
		info, _ := os.Stat(filepath.Join(root, "plugin.json"))
		if info.Mode().Perm() != 0600 {
			t.Fatal("credential permissions")
		}
		return config["token"]
	}
	token := readToken()
	if w := call("GET", "/v1/app/plugin", "", "", true, false); w.Code != 200 || !strings.Contains(w.Body.String(), `"connected":true`) || strings.Contains(w.Body.String(), token) || strings.Contains(w.Body.String(), "independent-plugin-core-session") {
		t.Fatal("pairing status leaked credentials", w.Code)
	}
	for _, path := range []string{"/v1/core/model-providers", "/v1/app/plugin", "/v1/auth/logout", "/v1/visual-workshop/projects"} {
		if w := call("GET", path, "", token, false, false); w.Code != 403 {
			t.Fatal("foreign or administrative plugin scope", path, w.Code)
		}
	}
	path := "/v1/thought-workshop/notes"
	if w := call("GET", path, "", token, false, false); w.Code != 200 || captured.Actor.Local || captured.Actor.AuthKind != "management_api_key" || captured.OwnerID != "canonical-id" || captured.Token == token {
		t.Fatal("plugin identity", w.Code)
	}
	if w := call("POST", path, `{}`, token, false, false); w.Code != 403 {
		t.Fatal("read-only plugin wrote", w.Code)
	}
	if w := call("GET", path, "", token, true, false); w.Code != 403 {
		t.Fatal("browser used plugin token", w.Code)
	}
	if w := call("POST", "/v1/app/plugin", `{}`, "", true, true); w.Code != 200 {
		t.Fatal("rotation", w.Code)
	}
	if w := call("GET", path, "", token, false, false); w.Code != 401 {
		t.Fatal("old plugin token survived rotation", w.Code)
	}
	token = readToken()
	if w := call("POST", path, `{}`, token, false, false); w.Code != 200 {
		t.Fatal("approved plugin write", w.Code)
	}
	if err := captured.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if w := call("DELETE", "/v1/app/plugin", "", "", true, true); w.Code != 200 {
		t.Fatal("revoke", w.Code)
	}
	if err := captured.Refresh(context.Background()); err == nil {
		t.Fatal("inflight write ignored local revocation")
	}
	if w := call("GET", "/v1/app/plugin", "", "", true, false); w.Code != 200 || !strings.Contains(w.Body.String(), `"connected":false`) {
		t.Fatal("revoked pairing status differs", w.Code)
	}
	if w := call("GET", path, "", token, false, false); w.Code != 401 {
		t.Fatal("revoked plugin token", w.Code)
	}
}
