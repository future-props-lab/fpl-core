package apphost

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
	"strconv"
)

type integrationConfigurationAuthority interface {
	MutateIntegration(context.Context, string, protocol.IntegrationMutation) (json.RawMessage, error)
	IntegrationRecord(context.Context, string, string, string) (json.RawMessage, error)
}
type integrationToolsAuthority interface {
	IntegrationTools(context.Context, string, string) (json.RawMessage, error)
}

func (h *Host) installIntegrationConfiguration(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1/integrations", "/v1/core/integrations"} {
		mux.HandleFunc("GET "+prefix+"/mcp/{id}/tools", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			if p.plugin != nil || p.peer != nil {
				return fault.New(403, "browser_session_required", "集成读取需要原应用浏览器")
			}
			core, ok := h.cfg.Core.(integrationToolsAuthority)
			if !ok {
				return fault.New(503, "core_integrations_unavailable", "Core 工具清单端口未连接")
			}
			out, err := core.IntegrationTools(r.Context(), p.Token, r.PathValue("id"))
			if err != nil {
				return err
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
		for _, kind := range []string{"tool-apis", "mcp", "skills"} {
			for _, route := range []struct{ method, action, suffix string }{{"POST", "create", ""}, {"PATCH", "update", "/{id}"}, {"DELETE", "delete", "/{id}"}} {
				if kind == "skills" && route.action == "create" {
					continue
				}
				mux.HandleFunc(route.method+" "+prefix+"/"+kind+route.suffix, endpoint(func(w http.ResponseWriter, r *http.Request) error {
					p, err := h.authenticate(r)
					if err != nil {
						return err
					}
					if p.plugin != nil || p.peer != nil {
						return fault.New(403, "browser_session_required", "配置管理需要原应用浏览器")
					}
					core, ok := h.cfg.Core.(integrationConfigurationAuthority)
					if !ok {
						return fault.New(503, "core_integrations_unavailable", "Core 集成写入端口未连接")
					}
					var raw json.RawMessage
					if route.method == "DELETE" {
						expected, err := strconv.ParseInt(r.URL.Query().Get("expected_revision"), 10, 64)
						if err != nil || expected < 0 {
							return fault.New(422, "invalid_integration", "集成修订无效")
						}
						raw, _ = json.Marshal(map[string]int64{"expected_revision": expected})
					} else {
						raw, err = jsonio.Decode[json.RawMessage](w, r, 2<<20)
						if err != nil {
							return err
						}
					}
					out, err := core.MutateIntegration(r.Context(), p.Token, protocol.IntegrationMutation{Kind: kind, Action: route.action, ID: r.PathValue("id"), Input: raw})
					if err != nil {
						return err
					}
					if err = p.Refresh(r.Context()); err != nil {
						return err
					}
					status := 200
					if route.action == "create" {
						status = 201
					}
					jsonio.Write(w, status, out)
					return nil
				}))
			}
		}
		for _, kind := range []string{"tool-apis", "mcp", "skills"} {
			mux.HandleFunc("GET "+prefix+"/"+kind+"/{id}", endpoint(func(w http.ResponseWriter, r *http.Request) error {
				p, err := h.authenticate(r)
				if err != nil {
					return err
				}
				if p.plugin != nil || p.peer != nil {
					return fault.New(403, "browser_session_required", "配置读取需要原应用浏览器")
				}
				core, ok := h.cfg.Core.(integrationConfigurationAuthority)
				if !ok {
					return fault.New(503, "core_integrations_unavailable", "Core 集成详情端口未连接")
				}
				out, err := core.IntegrationRecord(r.Context(), p.Token, kind, r.PathValue("id"))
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
}
