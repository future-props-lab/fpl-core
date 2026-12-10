package apphost

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/future-props-lab/fpl-core/internal/integrationshttp"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type skillUploadAuthority interface {
	UploadSkill(context.Context, string, string, string, io.Reader) (json.RawMessage, error)
}

func (h *Host) installSkillUploads(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1/integrations/skills", "/v1/core/integrations/skills"} {
		for _, suffix := range []string{"", "/{id}/versions"} {
			mux.HandleFunc("POST "+prefix+suffix, endpoint(func(w http.ResponseWriter, r *http.Request) error {
				p, err := h.authenticate(r)
				if err != nil {
					return err
				}
				if p.plugin != nil || p.peer != nil {
					return fault.New(403, "browser_session_required", "Skill 上传需要原应用浏览器")
				}
				core, ok := h.cfg.Core.(skillUploadAuthority)
				if !ok {
					return fault.New(503, "core_integrations_unavailable", "Core Skill 上传端口未连接")
				}
				r.Body = http.MaxBytesReader(w, r.Body, integrationshttp.SkillRequestLimit)
				if err = p.Refresh(r.Context()); err != nil {
					return err
				}
				out, err := core.UploadSkill(r.Context(), p.Token, r.PathValue("id"), r.Header.Get("Content-Type"), r.Body)
				if err != nil {
					return err
				}
				if err = p.Refresh(r.Context()); err != nil {
					return err
				}
				status := 200
				if r.PathValue("id") == "" {
					status = 201
				}
				jsonio.Write(w, status, out)
				return nil
			}))
		}
	}
}
