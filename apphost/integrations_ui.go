package apphost

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
	"strconv"
)

type integrationsUIAuthority interface {
	IntegrationCatalog(context.Context, string, string) (json.RawMessage, error)
	IntegrationValidationAttempts(context.Context, string, int) (json.RawMessage, error)
}

func (h *Host) installIntegrationsUI(mux *http.ServeMux) {
	h.installIntegrationConfiguration(mux)
	h.installIntegrationExecution(mux)
	h.installSkillReads(mux)
	for _, prefix := range []string{"/v1/core/integrations/", "/v1/integrations/"} {
		for _, kind := range []string{"tool-apis", "mcp", "skills"} {
			mux.HandleFunc("GET "+prefix+kind, endpoint(func(w http.ResponseWriter, r *http.Request) error {
				p, err := h.authenticate(r)
				if err != nil {
					return err
				}
				core, ok := h.cfg.Core.(integrationsUIAuthority)
				if !ok {
					return fault.New(503, "core_integrations_unavailable", "Core 集成目录接口未连接")
				}
				out, err := core.IntegrationCatalog(r.Context(), p.Token, kind)
				if err != nil {
					return err
				}
				if err := p.Refresh(r.Context()); err != nil {
					return err
				}
				jsonio.Write(w, 200, out)
				return nil
			}))
		}
		mux.HandleFunc("GET "+prefix+"validation-attempts", endpoint(func(w http.ResponseWriter, r *http.Request) error {
			p, err := h.authenticate(r)
			if err != nil {
				return err
			}
			offset := 0
			if r.URL.Query().Has("offset") {
				offset, err = strconv.Atoi(r.URL.Query().Get("offset"))
				if err != nil || offset < 0 {
					return fault.New(422, "validation", "检查记录分页无效")
				}
			}
			core, ok := h.cfg.Core.(integrationsUIAuthority)
			if !ok {
				return fault.New(503, "core_integrations_unavailable", "Core 集成目录接口未连接")
			}
			out, err := core.IntegrationValidationAttempts(r.Context(), p.Token, offset)
			if err != nil {
				return err
			}
			if err := p.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}))
	}
}
