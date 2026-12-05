package apphost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type actionStreamTestAuthority struct {
	testAuthority
	mode   string
	calls  int
	closed bool
}

func (a *actionStreamTestAuthority) AssistantActionStream(_ context.Context, token, conversation, action string) (*http.Response, error) {
	if token != "synthetic-token" || conversation != "conversation" || action != "action" {
		panic("escaped stream scope")
	}
	a.calls++
	body := `{"type":"output","text":"actual-progress"}` + "\n" + `{"type":"end","action":{"id":"action","status":"completed","result":{"exit_code":0,"output":"actual-progress","truncated":false}}}` + "\n"
	media := "application/x-ndjson"
	status := 200
	switch a.mode {
	case "bad-media":
		media = "application/json"
	case "wrong-action":
		body = `{"type":"end","action":{"id":"other-action","status":"completed","result":{"hidden":"private-result"}}}` + "\n"
	case "extra-field":
		body = `{"type":"output","text":"private-progress","token":"never-forward"}` + "\n"
	case "missing-end":
		body = `{"type":"output","text":"actual-progress"}` + "\n"
	case "revoked":
		a.revoked = true
	case "bad-status":
		status = 500
	}
	headers := make(http.Header)
	headers.Set("Content-Type", media)
	headers.Set("Set-Cookie", "must-not-forward=true")
	return &http.Response{StatusCode: status, Header: headers, Body: trackedAssistantBody{Reader: strings.NewReader(body), close: func() { a.closed = true }}}, nil
}
func TestAssistantAppStreamValidatesScopeFramesAndLateRevocation(t *testing.T) {
	for _, mode := range []string{"valid", "bad-media", "wrong-action", "extra-field", "missing-end", "revoked", "bad-status"} {
		t.Run(mode, func(t *testing.T) {
			a := &actionStreamTestAuthority{mode: mode}
			h, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
			if err != nil {
				t.Fatal(err)
			}
			session, err := a.Introspect(context.Background(), "synthetic-token")
			if err != nil {
				t.Fatal(err)
			}
			call := func(csrf bool) *httptest.ResponseRecorder {
				r := httptest.NewRequest("POST", h.cfg.Origin+"/v1/amadeus/conversations/conversation/actions/action/execute/stream", nil)
				r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
				if csrf {
					r.Header.Set("Origin", h.cfg.Origin)
					r.Header.Set("X-CSRF-Token", h.csrf(session.ID))
				}
				w := httptest.NewRecorder()
				h.Handler(http.NotFoundHandler()).ServeHTTP(w, r)
				return w
			}
			if w := call(false); w.Code != 403 || a.calls != 0 {
				t.Fatal("stream bypassed CSRF", w.Code, a.calls)
			}
			w := call(true)
			if !a.closed || a.calls != 1 || w.Header().Get("Set-Cookie") != "" {
				t.Fatal("stream transport ownership", a.closed, a.calls, w.Header())
			}
			switch mode {
			case "valid":
				if w.Code != 200 || !strings.Contains(w.Body.String(), `"type":"end"`) || !strings.Contains(w.Body.String(), "actual-progress") {
					t.Fatal(w.Code, w.Body.String())
				}
			case "missing-end":
				if w.Code != 200 || !strings.Contains(w.Body.String(), `"type":"error"`) || strings.Contains(w.Body.String(), `"type":"end"`) {
					t.Fatal("unconfirmed stream accepted", w.Code, w.Body.String())
				}
			case "revoked":
				if w.Code != 401 || strings.Contains(w.Body.String(), "actual-progress") {
					t.Fatal("revoked output forwarded", w.Code, w.Body.String())
				}
			default:
				if w.Code != 503 || strings.Contains(w.Body.String(), "private-") || strings.Contains(w.Body.String(), "never-forward") || strings.Contains(w.Body.String(), "other-action") {
					t.Fatal("invalid stream forwarded", w.Code, w.Body.String())
				}
			}
		})
	}
}
