package apphost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type passwordTestAuthority struct {
	testAuthority
	calls      int
	lateRevoke bool
}

func (a *passwordTestAuthority) ReauthenticateApplication(_ context.Context, session, password string) error {
	if session != "synthetic-token" || password != "synthetic-password" {
		panic("wrong application password scope")
	}
	a.calls++
	if a.lateRevoke {
		a.revoked = true
	}
	return nil
}
func TestApplicationReauthenticationUsesOwnCookieAndCSRF(t *testing.T) {
	a := &passwordTestAuthority{}
	h, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := a.Introspect(context.Background(), "synthetic-token")
	handler := h.Handler(http.NotFoundHandler())
	call := func(path string, csrf bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", h.cfg.Origin+path, strings.NewReader(`{"password":"synthetic-password"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", h.cfg.Origin)
		r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
		r.AddCookie(&http.Cookie{Name: "core_session", Value: "must-not-borrow-this-cookie"})
		if csrf {
			r.Header.Set("X-CSRF-Token", h.csrf(s.ID))
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("/v1/core/auth/reauth", false); w.Code != 403 || a.calls != 0 {
		t.Fatal(w.Code)
	}
	for _, path := range []string{"/v1/auth/reauth", "/v1/core/auth/reauth"} {
		if w := call(path, true); w.Code != 204 || w.Body.Len() != 0 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	a.lateRevoke = true
	if w := call("/v1/core/auth/reauth", true); w.Code != 401 {
		t.Fatal("late revocation ignored", w.Code)
	}
}
