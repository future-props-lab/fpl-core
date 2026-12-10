package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type testAuthority struct {
	revoked              bool
	unavailable          bool
	exchanges            int
	profiles             map[string]client.DirectoryAccount
	directoryUnavailable bool
}

func TestExplicitOwnerAliasesRejectAccountMergingAndChains(t *testing.T) {
	for _, aliases := range []map[string]string{{"first": "same", "second": "same"}, {"first": "second", "second": "third"}, {"first": "second", "second": "first"}} {
		if _, err := New(Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: &testAuthority{}, SessionSecret: []byte(strings.Repeat("s", 32)), OwnerAliases: aliases}); err == nil {
			t.Fatal("ambiguous account mapping accepted", aliases)
		}
	}
}

func (*testAuthority) ApplicationID() string { return "dsh-thought-workshop" }
func (a *testAuthority) Exchange(context.Context, string) (client.Credentials, error) {
	a.exchanges++
	return client.Credentials{Token: "synthetic-token", Account: protocol.Account{ID: "canonical-id", Active: true, Role: "user"}}, nil
}
func (a *testAuthority) Introspect(ctx context.Context, token string) (client.Session, error) {
	if a.unavailable {
		return client.Session{}, context.DeadlineExceeded
	}
	if a.revoked || token != "synthetic-token" {
		return client.Session{}, &client.Error{Status: 401, Code: "unauthorized", Detail: "sensitive-upstream-detail"}
	}
	h := sha256.Sum256([]byte(token))
	return client.Session{Account: protocol.Account{ID: "canonical-id", Username: "tester", DisplayName: "Tester", Role: "user", Active: true, Revision: 1}, ID: hex.EncodeToString(h[:]), Expires: time.Now().Add(time.Hour).Unix()}, nil
}
func (a *testAuthority) Revoke(context.Context, string) error { a.revoked = true; return nil }
func (a *testAuthority) Directory(ctx context.Context, canonical string, ids, names []string) (client.Directory, error) {
	if a.directoryUnavailable {
		return client.Directory{}, context.DeadlineExceeded
	}
	result := client.Directory{Caller: client.DirectoryCaller{DirectoryAccount: client.DirectoryAccount{ID: canonical, Active: true}, PlatformRole: "user"}, Profiles: []client.DirectoryAccount{}}
	for _, id := range ids {
		if row, ok := a.profiles[id]; ok {
			result.Profiles = append(result.Profiles, row)
		}
	}
	return result, nil
}
func TestCoreIdentityBoundaryAndExplicitLegacyOwnerMapping(t *testing.T) {
	a := &testAuthority{}
	h, err := New(Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32)), OwnerAliases: map[string]string{"canonical-id": "legacy-owned-data-id"}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/content", func(w http.ResponseWriter, r *http.Request) {
		p, err := Current(r.Context())
		if err != nil {
			t.Fatal(err)
		}
		json.NewEncoder(w).Encode(map[string]string{"owner": p.OwnerID, "canonical": p.Actor.UserID})
	})
	handler := h.Handler(mux)
	call := func(method, path, body string, cookies []*http.Cookie, csrf string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:9363"+path, strings.NewReader(body))
		r.Header.Set("Origin", "http://127.0.0.1:9363")
		r.Header.Set("X-CSRF-Token", csrf)
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "/v1/content", "", nil, ""); w.Code != 401 {
		t.Fatal("anonymous access", w.Code)
	}
	login := call("POST", "/v1/app/login", "{}", nil, "")
	if login.Code != 200 {
		t.Fatal(login.Code)
	}
	stateCookie := login.Result().Cookies()[0]
	if w := call("POST", "/v1/app/session", `{"ticket":"code","state":"wrong-state-123456"}`, []*http.Cookie{stateCookie}, ""); w.Code != 403 || a.exchanges != 0 {
		t.Fatal("login state not checked before code consumption")
	}
	w := call("POST", "/v1/app/session", `{"ticket":"code","state":"`+stateCookie.Value+`"}`, []*http.Cookie{stateCookie}, "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var cookies []*http.Cookie
	csrf := ""
	for _, cookie := range w.Result().Cookies() {
		if cookie.MaxAge >= 0 {
			cookies = append(cookies, cookie)
		}
		if strings.HasSuffix(cookie.Name, "_csrf") {
			csrf = cookie.Value
		}
		if strings.HasSuffix(cookie.Name, "_session") && !cookie.HttpOnly {
			t.Fatal("session exposed to browser JS")
		}
	}
	w = call("GET", "/v1/content", "", cookies, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "legacy-owned-data-id") || !strings.Contains(w.Body.String(), "canonical-id") {
		t.Fatal("explicit owner mapping failed", w.Code, w.Body.String())
	}
	if w := call("POST", "/v1/content", "{}", cookies, "wrong"); w.Code != 403 {
		t.Fatal("CSRF bypass", w.Code)
	}
	if w := call("POST", "/v1/content", "{}", cookies, csrf); w.Code != 200 {
		t.Fatal("valid app write rejected", w.Code)
	}
	a.unavailable = true
	if w := call("GET", "/v1/content", "", cookies, ""); w.Code != 503 {
		t.Fatal("Core unavailable used stale authorization", w.Code)
	}
	a.unavailable = false
	if w := call("POST", "/v1/auth/logout", "{}", cookies, csrf); w.Code != 200 {
		t.Fatal("logout", w.Code)
	}
	w = call("GET", "/v1/content", "", cookies, "")
	if w.Code != 401 || strings.Contains(w.Body.String(), "sensitive-upstream") {
		t.Fatal("revoked session accepted or upstream leaked", w.Code)
	}
}
