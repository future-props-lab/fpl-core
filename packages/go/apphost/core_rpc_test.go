package apphost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	client "github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type generationOptionsAuthorityStub struct {
	backgroundDriftAuthority
	reads  int
	expire bool
}

func (a *generationOptionsAuthorityStub) GenerationOptions(_ context.Context, token string) (protocol.GenerationOptions, error) {
	if token != "synthetic-token" {
		panic("foreign session")
	}
	a.reads++
	if a.expire {
		a.change = func(s *client.Session) { s.Account.Active = false }
	}
	return protocol.GenerationOptions{Models: []protocol.GenerationOption{{ID: "image"}}, ParameterModels: []protocol.GenerationOption{{ID: "speech"}}}, nil
}

func TestCoreRPCGenerationOptions(t *testing.T) {
	const method = "model.generation-options"
	call := func(t *testing.T, authority Authority, op, params string, signed, csrf bool) *httptest.ResponseRecorder {
		t.Helper()
		host, err := New(Config{Origin: "http://127.0.0.1:9364", CoreOrigin: "http://127.0.0.1:19310", Core: authority, SessionSecret: []byte(strings.Repeat("s", 32))})
		if err != nil {
			t.Fatal(err)
		}
		body := map[string]any{"method": op}
		if params != "" {
			body["params"] = json.RawMessage(params)
		}
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", host.cfg.Origin+"/v1/core/rpc", strings.NewReader(string(raw)))
		if signed {
			r.AddCookie(&http.Cookie{Name: host.prefix + "_session", Value: "synthetic-token"})
		}
		r.Header.Set("Origin", host.cfg.Origin)
		if csrf {
			s, _ := (&testAuthority{}).Introspect(t.Context(), "synthetic-token")
			r.Header.Set("X-CSRF-Token", host.csrf(s.ID))
		}
		w := httptest.NewRecorder()
		host.Handler(http.NotFoundHandler()).ServeHTTP(w, r)
		return w
	}
	t.Run("typed read works without upload authority", func(t *testing.T) {
		a := &generationOptionsAuthorityStub{}
		w := call(t, a, method, "{}", true, true)
		var got protocol.GenerationOptions
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Models) != 1 || got.Models[0].ID != "image" || len(got.ParameterModels) != 1 || got.ParameterModels[0].ID != "speech" || a.reads != 1 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code, w.Body.String())
		}
	})
	t.Run("finite operation and no caller input", func(t *testing.T) {
		a := &generationOptionsAuthorityStub{}
		for _, params := range []string{"", "null", "[]", "true", `{"session":"foreign"}`, `{"application":"other"}`, `{"model_id":"other"}`} {
			if w := call(t, a, method, params, true, true); w.Code != 422 {
				t.Errorf("params %q: %d", params, w.Code)
			}
		}
		for _, op := range []string{"model.generation-selection", "model.options", method + " ", "task.submit", "resource.upload.unknown"} {
			if w := call(t, a, op, "{}", true, true); w.Code != 403 {
				t.Errorf("operation %s: %d", op, w.Code)
			}
		}
		if a.reads != 0 {
			t.Fatal("unexpected operation")
		}
	})
	t.Run("requires active browser both before and after read", func(t *testing.T) {
		a := &generationOptionsAuthorityStub{}
		if w := call(t, a, method, "{}", false, true); w.Code != 401 {
			t.Fatal(w.Code)
		}
		if w := call(t, a, method, "{}", true, false); w.Code != 403 {
			t.Fatal(w.Code)
		}
		for _, change := range []func(*client.Session){
			func(s *client.Session) { s.Account.Role = "guest" },
			func(s *client.Session) { s.Kind = "plugin" },
			func(s *client.Session) { s.Audience = "another-workshop" },
			func(s *client.Session) { s.Account.MustChangePassword = true },
		} {
			a.change = change
			if w := call(t, a, method, "{}", true, true); w.Code != 401 && w.Code != 403 {
				t.Fatal(w.Code)
			}
		}
		if a.reads != 0 {
			t.Fatal("unauthorized read")
		}
		a.change = nil
		a.expire = true
		w := call(t, a, method, "{}", true, true)
		if w.Code != 401 || a.reads != 1 || strings.Contains(w.Body.String(), "speech") {
			t.Fatal(w.Code, w.Body.String())
		}
	})
	t.Run("model permission is checked even before reading the catalog", func(t *testing.T) {
		p := Principal{Account: protocol.Account{Role: "guest"}}
		r := httptest.NewRequest(http.MethodPost, "/v1/core/rpc", nil)
		err := (&Host{}).generationOptions(httptest.NewRecorder(), r, p, json.RawMessage(`{}`))
		var problem *fault.Error
		if !errors.As(err, &problem) || problem.Status != 403 || problem.Code != "insufficient_permission" {
			t.Fatal(err)
		}
	})
	t.Run("no fabricated result when capability missing", func(t *testing.T) {
		w := call(t, &backgroundTestAuthority{}, method, "{}", true, true)
		if w.Code != 503 || !strings.Contains(w.Body.String(), "core_generation_options_unavailable") {
			t.Fatal(w.Code, w.Body.String())
		}
	})
}
