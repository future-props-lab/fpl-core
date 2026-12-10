package apphost

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type assistantAuthority interface {
	Assistant(context.Context, string, string, protocol.AssistantRequest) (json.RawMessage, error)
}

func (h *Host) installAssistant(mux *http.ServeMux) {
	h.installAssistantFiles(mux)
	h.installAssistantActionStreams(mux)
	for _, route := range protocol.AssistantRoutes() {
		mux.HandleFunc(route.Pattern, endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			core, ok := h.cfg.Core.(assistantAuthority)
			if !ok {
				return fault.New(503, "core_assistant_unavailable", "Core 助手记录接口未连接")
			}
			q := protocol.AssistantRequest{SkillID: r.PathValue("skill_id"), SkillVersion: r.PathValue("version"), RelativePath: r.PathValue("relative_path"), FileKind: r.PathValue("kind"), FileName: r.PathValue("name"), ConversationID: r.PathValue("conversation_id"), RunID: r.PathValue("run_id"), MessageID: r.PathValue("message_id"), ActionID: r.PathValue("action_id"), QuestionID: r.PathValue("question_id")}
			if route.Method == "assistant.delete" {
				q.ExpectedRevision, err = protocol.ParseAssistantRevision(r.URL.Query()["expected_revision"])
				if err != nil {
					return err
				}
			}
			if route.Body {
				q.Input, err = jsonio.Decode[json.RawMessage](w, r, 9<<20)
				if err != nil {
					return err
				}
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			out, err := core.Assistant(r.Context(), p.Token, route.Method, q)
			if err != nil {
				return err
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
	}
}
