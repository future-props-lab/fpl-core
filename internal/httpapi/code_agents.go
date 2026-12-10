package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func (b Business) agentCatalog(ctx context.Context, s identity.Session, harness string, detect bool) (protocol.CodeAgentCatalog, error) {
	canEnable, err := b.canManageAgents(ctx, s)
	if err != nil {
		return protocol.CodeAgentCatalog{}, err
	}
	if b.Agents == nil {
		return codeagents.Unavailable(), nil
	}
	out, err := b.Agents.Catalog(ctx, harness, canEnable, detect)
	if err != nil {
		return out, err
	}
	// Recheck after the external adapter. A temporary failure is not a role
	// downgrade, and a revoked session must never receive a cached catalog.
	current, err := b.canManageAgents(ctx, s)
	if err != nil {
		return protocol.CodeAgentCatalog{}, err
	}
	if !current {
		out.CanEnable = false
		for i := range out.Items {
			out.Items[i].Executable = ""
		}
	}
	return out, nil
}
func (b Business) canManageAgents(ctx context.Context, s identity.Session) (bool, error) {
	err := b.Identity.Store.RequireLocalAdministrator(ctx, s, false)
	if err == nil {
		return true, nil
	}
	var public *fault.Error
	if errors.As(err, &public) && public.Code == "platform_admin_required" {
		return false, nil
	}
	return false, err
}
func (b Business) enableAgent(ctx context.Context, s identity.Session, id string) error {
	if b.Agents == nil {
		return fault.New(503, "agent_runtime_unavailable", "本机 CLI 执行器未连接")
	}
	return b.Agents.Enable(ctx, id, func(ctx context.Context) error { return b.Identity.Store.RequireLocalAdministrator(ctx, s, true) })
}
func (b Business) installCodeAgents(mux *http.ServeMux) {
	for _, method := range []string{"GET", "POST"} {
		path := "/v1/code-agents"
		if method == "POST" {
			path += "/detect"
		}
		mux.HandleFunc(method+" "+path, handle(func(w http.ResponseWriter, r *http.Request) error {
			s, err := b.Identity.Current(r, false)
			if err != nil {
				return err
			}
			out, err := b.agentCatalog(r.Context(), s, r.URL.Query().Get("harness_model"), method == "POST")
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
	}
	mux.HandleFunc("POST /v1/code-agents/{agent}/enable", handle(func(w http.ResponseWriter, r *http.Request) error {
		s, err := b.Identity.Current(r, true)
		if err != nil {
			return err
		}
		if err = b.enableAgent(r.Context(), s, r.PathValue("agent")); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	}))
}
func (b Business) codeAgentsRPC(ctx context.Context, request rpcRequest, s identity.Session) (any, bool, error) {
	if !strings.HasPrefix(request.Method, "code-agents.") {
		return nil, false, nil
	}
	if s.Audience != "core" {
		if err := b.Identity.Store.RequireApplicationBrowser(ctx, s); err != nil {
			return nil, true, err
		}
	}
	switch request.Method {
	case "code-agents.catalog", "code-agents.detect":
		q, err := rpcParams[protocol.CodeAgentQuery](request.Params)
		if err != nil {
			return nil, true, err
		}
		out, err := b.agentCatalog(ctx, s, q.HarnessModel, request.Method == "code-agents.detect")
		return out, true, err
	case "code-agents.enable":
		q, err := rpcParams[protocol.CodeAgentEnable](request.Params)
		if err != nil {
			return nil, true, err
		}
		if err = b.enableAgent(ctx, s, q.ID); err != nil {
			return nil, true, err
		}
		return map[string]bool{"enabled": true}, true, nil
	default:
		return nil, true, fault.New(404, "not_found", "未知 CLI 连接操作")
	}
}
