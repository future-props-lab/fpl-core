package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/assistantaction"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func (b Business) assistantStreamScope(r *http.Request) (assistantaction.Scope, error) {
	var session identity.Session
	var err error
	if app := r.PathValue("application"); app != "" {
		if err = b.Identity.applicationCredential(r, app); err != nil {
			return assistantaction.Scope{}, err
		}
		tokens := r.Header.Values("X-FPL-User-Session")
		if len(tokens) != 1 || len(tokens[0]) > 256 || strings.ContainsAny(tokens[0], "\r\n") {
			return assistantaction.Scope{}, fault.New(401, "unauthorized", "需要原应用浏览器会话")
		}
		session, err = b.Identity.Store.Session(r.Context(), tokens[0], app)
	} else {
		session, err = b.Identity.Current(r, false)
	}
	if err != nil {
		return assistantaction.Scope{}, err
	}
	account, err := b.Identity.Store.Account(r.Context(), session.AccountID)
	if err != nil {
		return assistantaction.Scope{}, err
	}
	tenant, err := b.Tenants.Open(r.Context(), account)
	if err != nil {
		return assistantaction.Scope{}, err
	}
	_, authorize, err := b.assistantBrowser(r.Context(), tenant, session)
	if err != nil {
		return assistantaction.Scope{}, err
	}
	return b.assistantActionScope(tenant, r.PathValue("conversation_id"), session, authorize)
}

func (b Business) installAssistantActionStreams(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1/amadeus/conversations/{conversation_id}", "/v1/applications/{application}/assistant/conversations/{conversation_id}"} {
		mux.HandleFunc("POST "+prefix+"/actions/{action_id}/execute/stream", func(w http.ResponseWriter, r *http.Request) {
			scope, err := b.assistantStreamScope(r)
			if err != nil {
				fault.Write(w, err)
				return
			}
			started := false
			frame := func(value any) error {
				if err := scope.Authorize(r.Context()); err != nil {
					return err
				}
				if !started {
					w.Header().Set("Content-Type", "application/x-ndjson")
					w.Header().Set("Cache-Control", "no-store")
					w.Header().Set("X-Content-Type-Options", "nosniff")
					w.WriteHeader(200)
					started = true
				}
				if err := json.NewEncoder(w).Encode(value); err != nil {
					return err
				}
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				return nil
			}
			action, err := b.Actions.Stream(r.Context(), scope, r.PathValue("action_id"), func(text string) error { return frame(map[string]any{"type": "output", "text": text}) })
			if err == nil {
				err = frame(map[string]any{"type": "end", "action": action})
			}
			if err == nil || r.Context().Err() != nil {
				return
			}
			if !started {
				fault.Write(w, err)
				return
			}
			// Once output began, errors remain framed. Never append a second HTTP
			// problem document or leak an internal exception into the output stream.
			message := "执行结果未确认；请读取原操作记录核对"
			var problem *fault.Error
			if errors.As(err, &problem) {
				message = problem.Detail
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "message": message})
		})
	}
}
