package apphost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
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
	if !strings.Contains(page.String(), `home="/apps/thought-workshop"`) || !strings.Contains(page.String(), `navigate(home,true)`) {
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

func TestDesktopChallengeRefreshIsSameOriginBoundAndIssuesNoSession(t *testing.T) {
	authority := &testAuthority{}
	issued := 0
	h, err := New(Config{Origin: "http://127.0.0.1:19871", CoreOrigin: "http://127.0.0.1:19310", Core: authority, SessionSecret: []byte(strings.Repeat("x", 43)), Desktop: &DesktopLogin{AccountID: "canonical-id", Title: "视觉创作工坊", HomePath: "/apps/visual-workshop", Issue: func(ctx context.Context) (client.Credentials, error) {
		issued++
		return authority.Exchange(ctx, "local")
	}}})
	if err != nil {
		t.Fatal(err)
	}
	handler := h.Handler(http.NotFoundHandler())
	challenge := func(header, origin, authorization string) *httptest.ResponseRecorder {
		request := httptest.NewRequest("GET", h.cfg.Origin+"/__desktop/challenge", nil)
		request.Header.Set("X-FPL-Desktop-Entry", header)
		request.Header.Set("Origin", origin)
		request.Header.Set("Authorization", authorization)
		request.AddCookie(&http.Cookie{Name: h.prefix + "_login_state", Value: "expired-original-challenge"})
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, request)
		return out
	}
	for _, x := range [][3]string{{"", "", ""}, {"1", "https://foreign.invalid", ""}, {"1", "", "Bearer invented"}} {
		out := challenge(x[0], x[1], x[2])
		if out.Code != 403 || len(out.Result().Cookies()) != 0 || issued != 0 {
			t.Fatal("foreign challenge request was accepted", out.Code)
		}
	}
	fresh := challenge("1", h.cfg.Origin, "")
	var value struct {
		State string `json:"state"`
	}
	if fresh.Code != 200 || json.Unmarshal(fresh.Body.Bytes(), &value) != nil || !h.validDesktopState(value.State) || issued != 0 {
		t.Fatal("refresh issued a session or failed to replace expired state", fresh.Code)
	}
	if fresh.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("login challenge became cacheable")
	}
	cookies := fresh.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != h.prefix+"_login_state" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].MaxAge != 120 || cookies[0].Value != value.State {
		t.Fatal("fresh browser state boundary changed")
	}
	request := httptest.NewRequest("POST", h.cfg.Origin+"/v1/app/local-session", strings.NewReader(`{"state":"`+value.State+`"}`))
	request.Header.Set("Origin", h.cfg.Origin)
	request.AddCookie(cookies[0])
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, request)
	if out.Code != 200 || issued != 1 {
		t.Fatal("explicit local enter after expired page failed", out.Code)
	}
}

func TestEmbeddedDesktopPasswordFormKeepsProxyOrigin(t *testing.T) {
	for _, embedded := range []bool{true, false} {
		origin := "http://127.0.0.1:9363"
		coreOrigin := origin
		if !embedded {
			coreOrigin = "http://127.0.0.1:19310"
		}
		h, err := New(Config{Origin: origin, CoreOrigin: coreOrigin, Core: &testAuthority{}, SessionSecret: []byte(strings.Repeat("s", 43)), Desktop: &DesktopLogin{AccountID: "canonical-id", Title: "工坊", Issue: func(context.Context) (client.Credentials, error) { return client.Credentials{}, nil }}})
		if err != nil {
			t.Fatal(err)
		}
		handler := h.Handler(http.NotFoundHandler())
		loginRequest := httptest.NewRequest("POST", origin+"/v1/app/login", strings.NewReader("{}"))
		loginRequest.Header.Set("Origin", origin)
		login := httptest.NewRecorder()
		handler.ServeHTTP(login, loginRequest)
		var result struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(login.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		parsed, err := url.Parse(result.URL)
		if err != nil || parsed.Path != "/__desktop/login" || (embedded && parsed.IsAbs()) || (!embedded && parsed.Host != "127.0.0.1:9363") {
			t.Fatal("re-login escapes the application origin", result.URL)
		}
		entry := httptest.NewRecorder()
		handler.ServeHTTP(entry, httptest.NewRequest("GET", origin+"/__desktop/entry", nil))
		r := httptest.NewRequest("GET", origin+entry.Header().Get("Location"), nil)
		for _, cookie := range entry.Result().Cookies() {
			r.AddCookie(cookie)
		}
		page := httptest.NewRecorder()
		handler.ServeHTTP(page, r)
		if page.Code != 200 {
			t.Fatal(page.Code, page.Body.String())
		}
		if embedded {
			if !strings.Contains(page.Body.String(), `id="credentials" hidden`) || !strings.Contains(page.Body.String(), `id="password" href="/v1/identity/authorize?`) {
				t.Fatal("embedded password entry escapes the browser origin or has no form")
			}
		} else if strings.Contains(page.Body.String(), `id="credentials" hidden`) || !strings.Contains(page.Body.String(), `id="password" href="http://127.0.0.1:19310/v1/identity/authorize?`) {
			t.Fatal("separate authority was replaced by local credentials")
		}
	}
}
