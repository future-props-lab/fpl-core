package apphost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type assistantTestAuthority struct {
	testAuthority
	calls      int
	lateRevoke bool
	method     string
	q          protocol.AssistantRequest
}

func (a *assistantTestAuthority) Assistant(_ context.Context, session, method string, q protocol.AssistantRequest) (json.RawMessage, error) {
	if session != "synthetic-token" {
		panic("wrong assistant audience")
	}
	a.calls++
	a.method = method
	a.q = q
	if a.lateRevoke {
		a.revoked = true
	}
	return json.RawMessage(`{"id":"account-owned-conversation"}`), nil
}
func TestAssistantHostUsesAudienceCSRFAndFreshAuthorization(t *testing.T) {
	a := &assistantTestAuthority{}
	h, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
	if err != nil {
		t.Fatal(err)
	}
	handler := h.Handler(http.NotFoundHandler())
	session, err := a.Introspect(context.Background(), "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, signed, csrf bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, h.cfg.Origin+path, strings.NewReader(body))
		if signed {
			r.AddCookie(&http.Cookie{Name: h.prefix + "_session", Value: "synthetic-token"})
		}
		if csrf {
			r.Header.Set("Origin", h.cfg.Origin)
			r.Header.Set("X-CSRF-Token", h.csrf(session.ID))
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	path := "/v1/amadeus/conversations"
	if w := call("GET", path, "", false, false); w.Code != 401 || a.calls != 0 {
		t.Fatal(w.Code)
	}
	if w := call("POST", path, "", true, false); w.Code != 403 || a.calls != 0 {
		t.Fatal(w.Code)
	}
	if w := call("POST", path, "", true, true); w.Code != 200 || a.method != "assistant.create" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("PATCH", path+"/conversation", `{"expected_revision":0,"title":"Saved"}`, true, true); w.Code != 200 || a.method != "assistant.patch" || a.q.ConversationID != "conversation" || !strings.Contains(string(a.q.Input), "Saved") {
		t.Fatal(w.Code)
	}
	for _, query := range []string{"", "?expected_revision=-1", "?expected_revision=0&expected_revision=1", "?expected_revision=bad"} {
		if w := call("DELETE", path+"/conversation"+query, "", true, true); w.Code != 422 {
			t.Fatal("invalid deletion query", query, w.Code)
		}
	}
	if w := call("DELETE", path+"/conversation?expected_revision=1", "", true, false); w.Code != 403 {
		t.Fatal("delete bypassed browser CSRF", w.Code)
	}
	if w := call("DELETE", path+"/conversation?expected_revision=1", "", true, true); w.Code != 200 || a.method != "assistant.delete" || a.q.ExpectedRevision == nil || *a.q.ExpectedRevision != 1 {
		t.Fatal("delete revision not forwarded", w.Code)
	}
	if w := call("POST", path+"/conversation/messages/message/fork", `{"request_id":"f761c03b-f9ce-4544-9948-9ccfa969a707"}`, true, true); w.Code != 200 || a.method != "assistant.fork" || a.q.ConversationID != "conversation" || a.q.MessageID != "message" {
		t.Fatal("fork identity not forwarded", w.Code, w.Body.String())
	}
	if w := call("POST", path+"/conversation/skills/chosen/load", "", true, false); w.Code != 403 {
		t.Fatal("pin load bypassed CSRF", w.Code)
	}
	if w := call("POST", path+"/conversation/skills/chosen/load", "", true, true); w.Code != 200 || a.method != "assistant.skill-load" || a.q.SkillID != "chosen" {
		t.Fatal("pin identity not forwarded", w.Code)
	}
	if w := call("GET", path+"/conversation/skills/chosen/v1/files/docs/中文.txt", "", true, false); w.Code != 200 || a.method != "assistant.skill-file" || a.q.SkillVersion != "v1" || a.q.RelativePath != "docs/中文.txt" {
		t.Fatal("pin file route not forwarded", w.Code)
	}
	a.lateRevoke = true
	if w := call("GET", path, "", true, false); w.Code != 401 || strings.Contains(w.Body.String(), "account-owned-conversation") {
		t.Fatal("late revoked read", w.Code, w.Body.String())
	}
}
