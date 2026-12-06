package apphost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/client"
)

func TestDesktopLocalEntryUsesOriginalIdentityAndRejectsInventedState(t *testing.T) {
	a := &testAuthority{}
	calls := 0
	h, err := New(Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("x", 43)), Desktop: &DesktopLogin{AccountID: "canonical-id", Title: "视觉创作工坊", Issue: func(ctx context.Context) (client.Credentials, error) {
		calls++
		return a.Exchange(ctx, "local-desktop")
	}}})
	if err != nil {
		t.Fatal(err)
	}
	handler := h.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, e := Current(r.Context())
		if e != nil {
			t.Error(e)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"owner": p.OwnerID})
	}))
	call := func(method, path, body, origin string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, h.cfg.Origin+path, strings.NewReader(body))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	w := call("POST", "/v1/app/login", "{}", h.cfg.Origin, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	entry := call("GET", "/__desktop/entry", "", "", nil)
	if entry.Code != http.StatusSeeOther || !strings.HasPrefix(entry.Header().Get("Location"), "/__desktop/login?state=") || calls != 0 {
		t.Fatal("direct entry issued a session or required Core authorization", entry.Code)
	}
	var login struct {
		URL string `json:"url"`
	}
	json.Unmarshal(w.Body.Bytes(), &login)
	u, e := url.Parse(login.URL)
	if e != nil || u.Host != "127.0.0.1:9363" || u.Path != "/__desktop/login" {
		t.Fatal("desktop jumped to installation/SSO", login)
	}
	state := u.Query().Get("state")
	cookies := w.Result().Cookies()
	if w = call("GET", u.RequestURI(), "", "", cookies); w.Code != 200 || !strings.Contains(w.Body.String(), "本地进入") || strings.Contains(w.Body.String(), "安装授权") {
		t.Fatal("local entry document", w.Code)
	}
	for _, q := range []struct {
		state, origin string
		cookies       []*http.Cookie
	}{{state, "http://evil.invalid", cookies}, {"invented-state", h.cfg.Origin, []*http.Cookie{{Name: h.prefix + "_login_state", Value: "invented-state"}}}, {state, h.cfg.Origin, nil}} {
		w = call("POST", "/v1/app/local-session", `{"state":"`+q.state+`"}`, q.origin, q.cookies)
		if w.Code != 403 {
			t.Fatal("invalid login state accepted", w.Code)
		}
	}
	if calls != 0 {
		t.Fatal("invalid request issued local session")
	}
	w = call("POST", "/v1/app/local-session", `{"state":"`+state+`"}`, h.cfg.Origin, cookies)
	if w.Code != 200 || calls != 1 {
		t.Fatal("local login", w.Code, w.Body.String())
	}
	sessionCookies := w.Result().Cookies()
	for _, c := range sessionCookies {
		if strings.HasSuffix(c.Name, "_session") && (!c.HttpOnly || c.MaxAge != 30*24*60*60) {
			t.Fatal("local session scope/lifetime")
		}
	}
	w = call("GET", "/v1/owned", "", "", sessionCookies)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "canonical-id") {
		t.Fatal("original workspace identity", w.Code, w.Body.String())
	}
	a.revoked = true
	w = call("GET", "/v1/owned", "", "", sessionCookies)
	if w.Code != 401 {
		t.Fatal("revoked original session remained usable", w.Code)
	}
}

func TestOrdinaryBrowserHasNoLocalDesktopEntry(t *testing.T) {
	h, e := New(Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: &testAuthority{}, SessionSecret: []byte(strings.Repeat("x", 43))})
	if e != nil {
		t.Fatal(e)
	}
	mux := h.Handler(http.NotFoundHandler())
	r := httptest.NewRequest("POST", h.cfg.Origin+"/v1/app/local-session", strings.NewReader(`{}`))
	r.Header.Set("Origin", h.cfg.Origin)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatal("ordinary browser gained local entry", w.Code)
	}
}

func TestDesktopPresentationReturnsApplicationHomeAndRejectsExternalTargets(t *testing.T) {
	for application, title := range map[string]string{"dsh-visual-workshop": "视觉创作工坊", "dsh-video-editor": "剪辑工坊", "dsh-presentation-workshop": "演示工坊", "dsh-thought-workshop": "思绪工坊"} {
		got, home := (Definition{ApplicationID: application}).desktopPresentation()
		if got != title || home != "/apps/"+strings.TrimPrefix(application, "dsh-") {
			t.Fatal(application, got, home)
		}
	}
	for _, home := range []string{"https://evil.invalid/", "//evil.invalid/", "/\\evil.invalid/", "/apps/visual-workshop?redirect=evil"} {
		_, err := New(Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: &testAuthority{}, SessionSecret: []byte(strings.Repeat("x", 43)), Desktop: &DesktopLogin{AccountID: "canonical-id", Title: "工坊", HomePath: home, Issue: func(context.Context) (client.Credentials, error) { return client.Credentials{}, nil }}})
		if err == nil {
			t.Fatal("external desktop home accepted", home)
		}
	}
	var page strings.Builder
	if err := desktopPage.Execute(&page, map[string]string{"Title": "思绪工坊", "HomePath": "/apps/thought-workshop"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page.String(), `location.replace("/apps/thought-workshop")`) {
		t.Fatal("local login still goes to root")
	}
}

type alternateDesktopAuthority struct{ testAuthority }

func (a *alternateDesktopAuthority) Introspect(ctx context.Context, token string) (client.Session, error) {
	if token != "another-browser" {
		return a.testAuthority.Introspect(ctx, token)
	}
	s, e := a.testAuthority.Introspect(ctx, "synthetic-token")
	s.Account.ID = "another-account"
	s.ID = "another-session"
	return s, e
}
func TestDesktopLocalEntryPreservesAnotherAuthenticatedAccount(t *testing.T) {
	authority := &alternateDesktopAuthority{}
	issued := 0
	h, err := New(Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: authority, SessionSecret: []byte(strings.Repeat("x", 43)), Desktop: &DesktopLogin{AccountID: "canonical-id", Title: "视觉创作工坊", Issue: func(context.Context) (client.Credentials, error) { issued++; return client.Credentials{}, nil }}})
	if err != nil {
		t.Fatal(err)
	}
	state := h.desktopState()
	handler := h.Handler(http.NotFoundHandler())
	call := func(csrf string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", h.cfg.Origin+"/v1/app/local-session", strings.NewReader(`{"state":"`+state+`"}`))
		r.Header.Set("Origin", h.cfg.Origin)
		r.Header.Set("X-CSRF-Token", csrf)
		r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "another-browser"})
		r.AddCookie(&http.Cookie{Name: h.prefix + "_login_state", Value: state})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call(""); w.Code != 403 || issued != 0 {
		t.Fatal("invalid existing session CSRF switched account", w.Code)
	}
	if w := call(h.csrf("another-session")); w.Code != 200 || issued != 0 || len(w.Result().Cookies()) != 0 {
		t.Fatal("another authenticated account replaced", w.Code)
	}
	authority.unavailable = true
	if w := call(h.csrf("another-session")); w.Code != 503 || issued != 0 {
		t.Fatal("Core outage silently switched account", w.Code)
	}
}
