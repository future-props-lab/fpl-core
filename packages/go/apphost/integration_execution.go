package apphost

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type integrationExecutionAuthority interface {
	ValidateIntegration(context.Context, string, string, string, json.RawMessage) (json.RawMessage, error)
	CallIntegration(context.Context, string, string, string, json.RawMessage) (protocol.Task, error)
	ReconcileIntegrationValidation(context.Context, string, string) (protocol.ValidationReconcile, error)
	IntegrationTask(context.Context, string, string) (protocol.Task, error)
	IntegrationTaskEvents(context.Context, string, string, int64) ([]protocol.TaskEvent, error)
	CancelIntegrationTask(context.Context, string, string) (protocol.Task, error)
}

func (h *Host) integrationExecution(r *http.Request) (Principal, integrationExecutionAuthority, error) {
	p, err := h.authenticate(r)
	if err != nil {
		return p, nil, err
	}
	if p.plugin != nil || p.peer != nil {
		return p, nil, fault.New(403, "browser_session_required", "集成执行需要原应用浏览器会话")
	}
	core, ok := h.cfg.Core.(integrationExecutionAuthority)
	if !ok {
		return p, nil, fault.New(503, "core_integrations_unavailable", "Core 集成执行端口未连接")
	}
	return p, core, nil
}

func (h *Host) installIntegrationExecution(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1/integrations", "/v1/core/integrations"} {
		for _, kind := range []string{"tool-apis", "mcp"} {
			for _, operation := range []string{"validate", "call"} {
				mux.HandleFunc("POST "+prefix+"/"+kind+"/{id}/"+operation, endpoint(func(w http.ResponseWriter, r *http.Request) error {
					p, core, err := h.integrationExecution(r)
					if err != nil {
						return err
					}
					raw := json.RawMessage(`{}`)
					if operation == "validate" && kind == "mcp" {
						if _, err = io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, 2<<20)); err != nil {
							return fault.New(413, "request_too_large", "请求超过限制")
						}
					} else {
						raw, err = jsonio.Decode[json.RawMessage](w, r, 2<<20)
						if err != nil {
							return err
						}
					}
					var out any
					if operation == "validate" {
						out, err = core.ValidateIntegration(r.Context(), p.Token, kind, r.PathValue("id"), raw)
					} else {
						out, err = core.CallIntegration(r.Context(), p.Token, kind, r.PathValue("id"), raw)
					}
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
		mux.HandleFunc("POST "+prefix+"/validation-attempts/{id}/reconcile", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, core, err := h.integrationExecution(r)
			if err != nil {
				return err
			}
			out, err := core.ReconcileIntegrationValidation(r.Context(), p.Token, r.PathValue("id"))
			if err != nil {
				return err
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
		mux.HandleFunc("GET "+prefix+"/tasks/{id}", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, core, err := h.integrationExecution(r)
			if err != nil {
				return err
			}
			out, err := core.IntegrationTask(r.Context(), p.Token, r.PathValue("id"))
			if err != nil {
				return err
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
		mux.HandleFunc("GET "+prefix+"/tasks/{id}/events", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, core, err := h.integrationExecution(r)
			if err != nil {
				return err
			}
			after := int64(0)
			if raw := r.URL.Query().Get("after"); raw != "" {
				after, err = strconv.ParseInt(raw, 10, 64)
				if err != nil || after < 0 {
					return fault.New(422, "validation", "事件位置无效")
				}
			}
			out, err := core.IntegrationTaskEvents(r.Context(), p.Token, r.PathValue("id"), after)
			if err != nil {
				return err
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, map[string]any{"events": out})
			return nil
		}))
		mux.HandleFunc("POST "+prefix+"/tasks/{id}/cancel", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, core, err := h.integrationExecution(r)
			if err != nil {
				return err
			}
			out, err := core.CancelIntegrationTask(r.Context(), p.Token, r.PathValue("id"))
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
