package httpapi

import (
	"context"
	"net/http"

	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func assistantRecords(t *tenants.Tenant) (assistant.Records, error) {
	if t.Assistant == nil {
		return assistant.Records{}, fault.New(503, "assistant_storage_unavailable", "助手存储未迁入，请先显式升级")
	}
	return t.Assistant.Records(t.AccountID, t.AccountID)
}
func (b Business) installAssistant(mux *http.ServeMux) {
	b.installAssistantFiles(mux)
	b.installAssistantActionStreams(mux)
	for _, route := range protocol.AssistantRoutes() {
		mux.HandleFunc(route.Pattern, handle(func(w http.ResponseWriter, r *http.Request) error {
			t, err := b.tenant(r)
			if err != nil {
				return err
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
			if assistantTurnMethod(route.Method) {
				s, err := b.Identity.Current(r, false)
				if err != nil {
					return err
				}
				out, err := b.assistantTurn(r.Context(), t, s, route.Method, q)
				if err != nil {
					return err
				}
				jsonio.Write(w, 200, out)
				return nil
			}
			records, err := assistantRecords(t)
			if err != nil {
				return err
			}
			records = records.WithAuthorization(b.assistantHTTPAuthorizer(r, t))
			if route.Method == "assistant.fork" || route.Method == "assistant.instruction" {
				s, err := b.Identity.Current(r, false)
				if err != nil {
					return err
				}
				records = records.WithProjectReader(b.assistantProjectReader(s))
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
	if check, ok := ctx.Value(assistantAuthorizationKey{}).(func(context.Context) error); ok {
		records = records.WithAuthorization(check)
	} else if !protocol.AssistantRead(r.Method) {
		return nil, fault.New(503, "assistant_authorization_unavailable", "助手写入身份端口未连接")
	}
	if read, ok := ctx.Value(assistantProjectReaderKey{}).(func(context.Context, string, string) (bool, error)); ok {
		records = records.WithProjectReader(read)
	}
	return records.Invoke(ctx, r.Method, q)
}

type assistantAuthorizationKey struct{}
type assistantProjectReaderKey struct{}

func (b Business) assistantProjectReader(s identity.Session) func(context.Context, string, string) (bool, error) {
	return func(ctx context.Context, resource, id string) (bool, error) {
		if b.Identity.Peers == nil {
			return false, fault.New(503, "project_reader_unavailable", "项目引用核验端口未连接")
		}
		return b.Identity.Peers.ReadAssistantProject(ctx, s, resource, id)
	}
}

func withAssistantAuthorization(ctx context.Context, check func(context.Context) error) context.Context {
	return context.WithValue(ctx, assistantAuthorizationKey{}, check)
}
func (b Business) assistantHTTPAuthorizer(r *http.Request, t *tenants.Tenant) func(context.Context) error {
	return func(ctx context.Context) error {
		a, err := b.accountAccess(r.WithContext(ctx), true)
		if err != nil {
			return err
		}
		if a.ID != t.AccountID {
			return fault.New(403, "forbidden", "助手账号已改变")
		}
		return nil
	}
}
