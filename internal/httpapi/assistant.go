package httpapi

import (
	"context"
	"net/http"

	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/jsonio"
)

func assistantRecords(t *tenants.Tenant) (assistant.Records, error) {
	if t.Assistant == nil {
		return assistant.Records{}, fault.New(503, "assistant_storage_unavailable", "助手存储未迁入，请先显式升级")
	}
	return t.Assistant.Records(t.AccountID, t.AccountID)
}
func (b Business) installAssistant(mux *http.ServeMux) {
	for _, route := range protocol.AssistantRoutes() {
		mux.HandleFunc(route.Pattern, handle(func(w http.ResponseWriter, r *http.Request) error {
			t, err := b.tenant(r)
			if err != nil {
				return err
			}
			q := protocol.AssistantRequest{ConversationID: r.PathValue("conversation_id"), RunID: r.PathValue("run_id"), MessageID: r.PathValue("message_id"), ActionID: r.PathValue("action_id"), QuestionID: r.PathValue("question_id")}
			if route.Body {
				q.Input, err = jsonio.Decode[json.RawMessage](w, r, 9<<20)
				if err != nil {
					return err
				}
			}
			records, err := assistantRecords(t)
			if err != nil {
				return err
			}
			out, err := records.Invoke(r.Context(), route.Method, q)
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
	}
}
func assistantRPC(ctx context.Context, t *tenants.Tenant, r rpcRequest) (any, error) {
	q, err := rpcParams[protocol.AssistantRequest](r.Params)
	if err != nil {
		return nil, err
	}
	records, err := assistantRecords(t)
	if err != nil {
		return nil, err
	}
	return records.Invoke(ctx, r.Method, q)
}
