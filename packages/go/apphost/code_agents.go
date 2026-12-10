package apphost

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
)

type codeAgentAuthority interface {
	CodeAgents(context.Context, string, string, bool) (protocol.CodeAgentCatalog, error)
	EnableCodeAgent(context.Context, string, string) error
}

func (h *Host) installCodeAgents(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1/code-agents", "/v1/core/code-agents"} {
		for _, method := range []string{"GET", "POST"} {
			path := prefix
			if method == "POST" {
				path += "/detect"
			}
			mux.HandleFunc(method+" "+path, endpoint(func(w http.ResponseWriter, r *http.Request) error {
				p, err := h.authenticate(r)
				if err != nil {
					return err
				}
				if p.plugin != nil || p.peer != nil {
					return fault.New(403, "browser_session_required", "CLI 连接需要原浏览器会话")
				}
				core, ok := h.cfg.Core.(codeAgentAuthority)
				if !ok {
					return fault.New(503, "core_agent_runtime_unavailable", "Core CLI 连接目录未连接")
				}
				out, err := core.CodeAgents(r.Context(), p.Token, r.URL.Query().Get("harness_model"), method == "POST")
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
		mux.HandleFunc("POST "+prefix+"/{agent}/enable", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			if p.plugin != nil || p.peer != nil {
				return fault.New(403, "browser_session_required", "CLI 连接需要原浏览器会话")
			}
			core, ok := h.cfg.Core.(codeAgentAuthority)
			if !ok {
				return fault.New(503, "core_agent_runtime_unavailable", "Core CLI 连接设置未连接")
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			if err = core.EnableCodeAgent(r.Context(), p.Token, r.PathValue("agent")); err != nil {
				return err
			}
			w.WriteHeader(204)
			return nil
		}))
	}
}
